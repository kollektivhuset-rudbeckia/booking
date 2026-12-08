package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// What used to be config.yaml — the categories and the things that can be
// booked — lives here now, so the people who look after them can change them
// from the admin view. Next to it: who may change what, the one-time links
// admins log in with, and the audit log that says who changed what and when.
//
// Every change to the catalogue and to the grants is written in the same
// transaction as its audit entry. A change without its entry, or an entry for
// a change that never happened, cannot exist.

const adminSchema = `
CREATE TABLE IF NOT EXISTS catalog (
	kind       TEXT NOT NULL,
	id         TEXT NOT NULL,
	position   INTEGER NOT NULL,
	doc        TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	updated_by TEXT NOT NULL,
	PRIMARY KEY (kind, id)
);
CREATE TABLE IF NOT EXISTS admin_grants (
	username   TEXT NOT NULL,
	scope      TEXT NOT NULL,
	granted_by TEXT NOT NULL,
	granted_at TEXT NOT NULL,
	PRIMARY KEY (username, scope)
);
CREATE TABLE IF NOT EXISTS admin_logins (
	token_hash TEXT PRIMARY KEY,
	username   TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	used_at    TEXT
);
CREATE TABLE IF NOT EXISTS audit_log (
	id     INTEGER PRIMARY KEY AUTOINCREMENT,
	at     TEXT NOT NULL,
	actor  TEXT NOT NULL,
	action TEXT NOT NULL,
	scopes TEXT NOT NULL DEFAULT '',
	target TEXT NOT NULL DEFAULT '',
	before TEXT NOT NULL DEFAULT '',
	after  TEXT NOT NULL DEFAULT '',
	ip     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_log (at);
CREATE TABLE IF NOT EXISTS images (
	name         TEXT PRIMARY KEY,
	content_type TEXT NOT NULL,
	data         BLOB NOT NULL,
	original     TEXT NOT NULL DEFAULT '',
	uploaded_by  TEXT NOT NULL,
	uploaded_at  TEXT NOT NULL
);
`

// Catalogue kinds.
const (
	KindCategory = "category"
	KindResource = "resource"
)

// ScopeAll is the grant that makes a superadmin: every category, and the
// grants themselves.
const ScopeAll = "*"

// CatalogEntry is one stored category or resource.
type CatalogEntry struct {
	Kind      string
	ID        string
	Position  int
	Doc       string
	UpdatedAt time.Time
	UpdatedBy string
}

// CatalogChange writes or removes one entry. A new entry goes last unless
// Position says otherwise; an existing one keeps its place unless it does.
type CatalogChange struct {
	Kind     string
	ID       string
	Doc      string
	Delete   bool
	Position int
}

// AuditEntry is one line of the audit log.
type AuditEntry struct {
	ID     int64
	At     time.Time
	Actor  string
	Action string
	// Scopes are the categories the change belongs to. A category admin sees
	// the entries for their own categories; a resource moved from one to
	// another belongs to both.
	Scopes []string
	Target string
	// Before and After are the thing as it was and as it became, as YAML, so
	// the log can show what changed and not only that something did.
	Before string
	After  string
	IP     string
}

// Catalog returns the stored categories and resources, each in order.
func (s *Store) Catalog(ctx context.Context) (categories, resources []CatalogEntry, err error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT kind, id, position, doc, updated_at, updated_by FROM catalog ORDER BY position, id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e CatalogEntry
		var at string
		if err := rows.Scan(&e.Kind, &e.ID, &e.Position, &e.Doc, &at, &e.UpdatedBy); err != nil {
			return nil, nil, err
		}
		e.UpdatedAt, _ = time.Parse(time.RFC3339, at)
		switch e.Kind {
		case KindCategory:
			categories = append(categories, e)
		case KindResource:
			resources = append(resources, e)
		}
	}
	return categories, resources, rows.Err()
}

// CatalogEmpty reports whether nothing has been stored yet, which is when the
// catalogue is imported from config.yaml.
func (s *Store) CatalogEmpty(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM catalog`).Scan(&n); err != nil {
		return false, err
	}
	return n == 0, nil
}

// ApplyCatalog writes the changes and their audit entry in one transaction.
func (s *Store) ApplyCatalog(ctx context.Context, changes []CatalogChange, entry AuditEntry) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	at := utc(entry.At)
	for _, c := range changes {
		if c.Delete {
			if _, err := tx.ExecContext(ctx, `DELETE FROM catalog WHERE kind = ? AND id = ?`, c.Kind, c.ID); err != nil {
				return fmt.Errorf("delete %s %s: %w", c.Kind, c.ID, err)
			}
			continue
		}
		pos := c.Position
		if pos == 0 {
			err := tx.QueryRowContext(ctx, `SELECT position FROM catalog WHERE kind = ? AND id = ?`, c.Kind, c.ID).Scan(&pos)
			if errors.Is(err, sql.ErrNoRows) {
				err = tx.QueryRowContext(ctx,
					`SELECT COALESCE(MAX(position), 0) + 10 FROM catalog WHERE kind = ?`, c.Kind).Scan(&pos)
			}
			if err != nil {
				return fmt.Errorf("place %s %s: %w", c.Kind, c.ID, err)
			}
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO catalog (kind, id, position, doc, updated_at, updated_by)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (kind, id) DO UPDATE SET
				position = excluded.position, doc = excluded.doc,
				updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
			c.Kind, c.ID, pos, c.Doc, at, entry.Actor)
		if err != nil {
			return fmt.Errorf("write %s %s: %w", c.Kind, c.ID, err)
		}
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit()
}

// Grant is one thing one admin may do: look after a category, or everything.
type Grant struct {
	Username  string
	Scope     string
	GrantedBy string
	GrantedAt time.Time
}

// Grants lists every grant, by username and then scope.
func (s *Store) Grants(ctx context.Context) ([]Grant, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT username, scope, granted_by, granted_at FROM admin_grants ORDER BY username, scope`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Grant
	for rows.Next() {
		var g Grant
		var at string
		if err := rows.Scan(&g.Username, &g.Scope, &g.GrantedBy, &at); err != nil {
			return nil, err
		}
		g.GrantedAt, _ = time.Parse(time.RFC3339, at)
		out = append(out, g)
	}
	return out, rows.Err()
}

// ScopesFor lists what one admin may look after. Read on every request, so
// taking a grant away takes effect at once rather than when a cookie expires.
func (s *Store) ScopesFor(ctx context.Context, username string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT scope FROM admin_grants WHERE username = ? ORDER BY scope`, Member(username))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return nil, err
		}
		out = append(out, scope)
	}
	return out, rows.Err()
}

// SetScopes replaces what one admin may look after, and logs it. No scopes at
// all removes the admin.
func (s *Store) SetScopes(ctx context.Context, username string, scopes []string, entry AuditEntry) error {
	username = Member(username)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Grants that stay keep who gave them and when.
	keep := map[string]bool{}
	for _, sc := range scopes {
		keep[sc] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT scope FROM admin_grants WHERE username = ?`, username)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var sc string
		if err := rows.Scan(&sc); err != nil {
			rows.Close()
			return err
		}
		have[sc] = true
	}
	rows.Close()
	for sc := range have {
		if !keep[sc] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM admin_grants WHERE username = ? AND scope = ?`, username, sc); err != nil {
				return err
			}
		}
	}
	for _, sc := range scopes {
		if have[sc] {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO admin_grants (username, scope, granted_by, granted_at) VALUES (?, ?, ?, ?)`,
			username, sc, entry.Actor, utc(entry.At)); err != nil {
			return err
		}
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrLoginLink is returned for a login link that is unknown, used or expired.
// Which of the three is not said: the answer is the same to whoever asks.
var ErrLoginLink = errors.New("the login link is not valid")

// CreateLoginLink stores a one-time login for an admin. Only the hash of the
// token is kept, so the database cannot be read for a working link.
func (s *Store) CreateLoginLink(ctx context.Context, tokenHash, username string, expires time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_logins (token_hash, username, expires_at) VALUES (?, ?, ?)`,
		tokenHash, Member(username), utc(expires))
	return err
}

// PeekLoginLink says whom a link would log in, without using it up.
func (s *Store) PeekLoginLink(ctx context.Context, tokenHash string, now time.Time) (string, error) {
	var username, expires string
	err := s.db.QueryRowContext(ctx,
		`SELECT username, expires_at FROM admin_logins WHERE token_hash = ? AND used_at IS NULL`,
		tokenHash).Scan(&username, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrLoginLink
	}
	if err != nil {
		return "", err
	}
	if exp, err := time.Parse(time.RFC3339, expires); err != nil || !now.Before(exp) {
		return "", ErrLoginLink
	}
	return username, nil
}

// UseLoginLink spends a one-time login and returns whom it logs in. Two clicks
// on the same link cannot both succeed.
func (s *Store) UseLoginLink(ctx context.Context, tokenHash string, now time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var username string
	err = tx.QueryRowContext(ctx, `
		UPDATE admin_logins SET used_at = ?
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?
		RETURNING username`, utc(now), tokenHash, utc(now)).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrLoginLink
	}
	if err != nil {
		return "", err
	}
	// Links nobody will use again are only clutter.
	if _, err := tx.ExecContext(ctx, `DELETE FROM admin_logins WHERE expires_at < ?`,
		utc(now.Add(-24*time.Hour))); err != nil {
		return "", err
	}
	return username, tx.Commit()
}

// Audit writes one audit entry on its own, for what is not a catalogue or
// grant change: a login, a booking cancelled on someone's behalf.
func (s *Store) Audit(ctx context.Context, entry AuditEntry) error {
	return insertAudit(ctx, s.db, entry)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertAudit(ctx context.Context, db execer, e AuditEntry) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO audit_log (at, actor, action, scopes, target, before, after, ip)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		utc(e.At), e.Actor, e.Action, joinScopes(e.Scopes), e.Target, e.Before, e.After, e.IP)
	if err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}
	return nil
}

// joinScopes stores the scopes as ",a,b," so one can be matched with LIKE
// without matching a longer id that happens to contain it.
func joinScopes(scopes []string) string {
	seen := map[string]bool{}
	var out []string
	for _, s := range scopes {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return ""
	}
	sort.Strings(out)
	return "," + strings.Join(out, ",") + ","
}

func splitScopes(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// AuditFilter narrows the audit log.
type AuditFilter struct {
	// Scopes limits the log to these categories. Nil means everything, which
	// only a superadmin is shown.
	Scopes []string
	// All is set for a superadmin: no scope limit at all.
	All    bool
	Actor  string
	Action string
	Target string
	Limit  int
}

// AuditLog returns the newest entries first.
func (s *Store) AuditLog(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	q := `SELECT id, at, actor, action, scopes, target, before, after, ip FROM audit_log WHERE 1=1`
	var args []any
	if !f.All {
		if len(f.Scopes) == 0 {
			return nil, nil
		}
		var ors []string
		for _, sc := range f.Scopes {
			ors = append(ors, `scopes LIKE ?`)
			args = append(args, "%,"+sc+",%")
		}
		q += ` AND (` + strings.Join(ors, " OR ") + `)`
	}
	if f.Actor != "" {
		q += ` AND actor = ?`
		args = append(args, f.Actor)
	}
	if f.Action != "" {
		q += ` AND action LIKE ?`
		args = append(args, f.Action+"%")
	}
	if f.Target != "" {
		q += ` AND target = ?`
		args = append(args, f.Target)
	}
	q += ` ORDER BY id DESC`
	if f.Limit > 0 {
		q += fmt.Sprintf(` LIMIT %d`, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		e, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditActors lists everyone who appears in the log, for the filter.
func (s *Store) AuditActors(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT actor FROM audit_log ORDER BY actor`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AuditByID returns one entry.
func (s *Store) AuditByID(ctx context.Context, id int64) (AuditEntry, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, at, actor, action, scopes, target, before, after, ip FROM audit_log WHERE id = ?`, id)
	e, err := scanAudit(row)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

func scanAudit(row interface{ Scan(...any) error }) (AuditEntry, error) {
	var e AuditEntry
	var at, scopes string
	if err := row.Scan(&e.ID, &at, &e.Actor, &e.Action, &scopes, &e.Target, &e.Before, &e.After, &e.IP); err != nil {
		return e, err
	}
	e.At, _ = time.Parse(time.RFC3339, at)
	e.Scopes = splitScopes(scopes)
	return e, nil
}

// CancelAudited cancels a booking on someone's behalf and logs who did, in
// one transaction.
func (s *Store) CancelAudited(ctx context.Context, id string, at time.Time, entry AuditEntry) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE bookings SET status = ?, cancelled_at = ? WHERE id = ? AND status = ?`,
		StatusCancelled, utc(at), id, StatusConfirmed)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit()
}

// CountForResource counts every booking, past or cancelled included, that
// refers to a resource. A resource with history is disabled, not deleted, so
// the history still has something to point at.
func (s *Store) CountForResource(ctx context.Context, resourceID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bookings WHERE resource_id = ?`, resourceID).Scan(&n)
	return n, err
}

// Image is a picture an admin uploaded for a guide. It is named by its
// content, so the same picture uploaded twice is stored once, and a name
// always means the same bytes: browsers may keep it for good.
type Image struct {
	Name        string
	ContentType string
	Data        []byte
	Original    string
}

// SaveImage stores an uploaded picture, and logs the upload, unless the same
// picture is already there.
func (s *Store) SaveImage(ctx context.Context, img Image, entry AuditEntry) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
		INSERT INTO images (name, content_type, data, original, uploaded_by, uploaded_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (name) DO NOTHING`,
		img.Name, img.ContentType, img.Data, img.Original, entry.Actor, utc(entry.At))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if err := insertAudit(ctx, tx, entry); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetImage returns one uploaded picture.
func (s *Store) GetImage(ctx context.Context, name string) (Image, error) {
	img := Image{Name: name}
	err := s.db.QueryRowContext(ctx, `SELECT content_type, data, original FROM images WHERE name = ?`, name).
		Scan(&img.ContentType, &img.Data, &img.Original)
	if errors.Is(err, sql.ErrNoRows) {
		return img, ErrNotFound
	}
	return img, err
}

// HasImage reports whether a picture has been uploaded.
func (s *Store) HasImage(ctx context.Context, name string) bool {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM images WHERE name = ?`, name).Scan(&n)
	return err == nil && n > 0
}
