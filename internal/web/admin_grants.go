package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/config"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/i18n"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/store"
)

// usernamePattern is what Mattermost allows in a username.
var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// adminRow is one admin on the grants page.
type adminRow struct {
	Username  string
	Super     bool
	FromEnv   bool
	Cats      map[string]bool
	GrantedBy string
	GrantedAt time.Time
	Self      bool
}

func (s *Server) adminRows(ctx context.Context, self string) ([]adminRow, error) {
	grants, err := s.store.Grants(ctx)
	if err != nil {
		return nil, err
	}
	index := map[string]int{}
	var rows []adminRow
	row := func(u string) *adminRow {
		i, ok := index[u]
		if !ok {
			i = len(rows)
			index[u] = i
			rows = append(rows, adminRow{Username: u, Cats: map[string]bool{}, Self: u == self})
		}
		return &rows[i]
	}
	for _, su := range s.rt.Superadmins {
		r := row(su)
		r.Super, r.FromEnv = true, true
	}
	for _, g := range grants {
		r := row(g.Username)
		if g.Scope == store.ScopeAll {
			r.Super = true
		} else {
			r.Cats[g.Scope] = true
		}
		if g.GrantedAt.After(r.GrantedAt) {
			r.GrantedAt, r.GrantedBy = g.GrantedAt, g.GrantedBy
		}
	}
	sort.SliceStable(rows, func(a, b int) bool {
		if rows[a].Super != rows[b].Super {
			return rows[a].Super
		}
		return rows[a].Username < rows[b].Username
	})
	return rows, nil
}

func (s *Server) handleGrants(w http.ResponseWriter, r *http.Request, v *view) {
	s.renderGrants(w, r, v, http.StatusOK, "", nil, nil)
}

func (s *Server) renderGrants(w http.ResponseWriter, r *http.Request, v *view, status int, newUser string, newScopes map[string]bool, errs []string) {
	rows, err := s.adminRows(r.Context(), v.Admin.Username)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	if saved := r.URL.Query().Get("sparat"); saved != "" && errs == nil {
		v.Flash, v.FlashKind = i18n.T(v.Lang, "grants.saved", saved), "ok"
	}
	if newScopes == nil {
		newScopes = map[string]bool{}
	}
	v.Title = i18n.T(v.Lang, "grants.title")
	v.Data = map[string]any{
		"Rows":       rows,
		"Categories": s.conf().Categories,
		"NewUser":    newUser,
		"NewScopes":  newScopes,
		"Errors":     errs,
		"BotOn":      s.mm.Enabled(),
	}
	s.render(w, r, status, "admin_grants.html", v)
}

func (s *Server) handleGrantsSave(w http.ResponseWriter, r *http.Request, v *view) {
	if err := r.ParseForm(); err != nil {
		s.errorPage(w, r, http.StatusBadRequest, "error.form", "error.form.detail")
		return
	}
	ctx := r.Context()
	username := store.Member(r.FormValue("username"))
	isNew := r.FormValue("ny") != ""
	cfg := s.conf()

	current, err := s.store.ScopesFor(ctx, username)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	had := map[string]bool{}
	for _, sc := range current {
		had[sc] = true
	}
	var scopes []string
	chosen := map[string]bool{}
	var errs []string
	for _, sc := range r.Form["scope"] {
		if chosen[sc] {
			continue
		}
		if _, ok := cfg.Category(sc); !ok && sc != store.ScopeAll {
			continue
		}
		chosen[sc] = true
		scopes = append(scopes, sc)
	}
	// A superadmin named in SUPERADMINS is one whatever the form says; the
	// box is only shown, never sent, so leave the stored grant as it was.
	if s.envSuper(username) && had[store.ScopeAll] != chosen[store.ScopeAll] {
		if had[store.ScopeAll] {
			scopes = append(scopes, store.ScopeAll)
		} else {
			scopes = removeScope(scopes, store.ScopeAll)
		}
	}
	sort.Strings(scopes)

	if !usernamePattern.MatchString(username) {
		errs = append(errs, i18n.T(v.Lang, "grants.badname"))
	}
	// Nobody takes their own superadmin away: another superadmin has to.
	// That way the last one cannot lock the house out by a slip of the mouse.
	if username == v.Admin.Username && had[store.ScopeAll] && !chosen[store.ScopeAll] {
		errs = append(errs, i18n.T(v.Lang, "grants.selfsuper"))
	}
	if isNew && len(scopes) == 0 {
		errs = append(errs, i18n.T(v.Lang, "grants.noscope"))
	}
	if isNew && len(errs) == 0 && s.mm.Enabled() {
		// Check the account exists, so a typo does not become an admin
		// nobody can log in as.
		if _, err := s.mm.ByUsername(ctx, username); err != nil {
			errs = append(errs, i18n.T(v.Lang, "grants.nouser", username))
		}
	}
	if len(errs) > 0 {
		if isNew {
			s.renderGrants(w, r, v, http.StatusUnprocessableEntity, username, chosen, errs)
		} else {
			s.renderGrants(w, r, v, http.StatusUnprocessableEntity, "", nil, errs)
		}
		return
	}
	if sameScopes(current, scopes) {
		http.Redirect(w, r, "/admin/behorigheter", http.StatusSeeOther)
		return
	}

	// The entry belongs to every category the change touches, so a category's
	// admins can see who else was given it, or had it taken away.
	var touched []string
	for _, sc := range append(append([]string{}, current...), scopes...) {
		if sc != store.ScopeAll {
			touched = append(touched, sc)
		}
	}
	action := "grants.update"
	switch {
	case len(current) == 0:
		action = "grants.create"
	case len(scopes) == 0:
		action = "grants.delete"
	}
	entry := s.audit(r, v, action, username, touched...)
	entry.Before, entry.After = grantsDoc(username, current), grantsDoc(username, scopes)
	if len(current) == 0 {
		entry.Before = ""
	}
	if len(scopes) == 0 {
		entry.After = ""
	}
	if err := s.store.SetScopes(ctx, username, scopes, entry); err != nil {
		s.log.Error("save grants", "user", username, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	s.log.Info("admin grants changed", "user", username, "scopes", strings.Join(scopes, ","), "by", v.Admin.Actor())
	http.Redirect(w, r, "/admin/behorigheter?sparat="+url.QueryEscape("@"+username), http.StatusSeeOther)
}

func (s *Server) envSuper(username string) bool {
	for _, su := range s.rt.Superadmins {
		if su == username {
			return true
		}
	}
	return false
}

func removeScope(list []string, scope string) []string {
	out := list[:0]
	for _, sc := range list {
		if sc != scope {
			out = append(out, sc)
		}
	}
	return out
}

func sameScopes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	a = append([]string{}, a...)
	sort.Strings(a)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// grantsDoc is an admin's grants as the audit log shows them.
func grantsDoc(username string, scopes []string) string {
	var b strings.Builder
	b.WriteString("username: " + username + "\nscopes:\n")
	for _, sc := range scopes {
		if sc == store.ScopeAll {
			b.WriteString("  - \"*\"  # superadmin\n")
			continue
		}
		b.WriteString("  - " + sc + "\n")
	}
	return b.String()
}

// --- the audit log -----------------------------------------------------------

// auditActions are the kinds of entry the log holds, for the filter and for
// the words each is shown with.
var auditActions = []string{
	"resource.create", "resource.update", "resource.move", "resource.hide", "resource.show", "resource.delete",
	"category.create", "category.update", "category.move", "category.hide", "category.show", "category.delete",
	"grants.create", "grants.update", "grants.delete",
	"booking.cancel", "admin.login", "catalog.import",
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request, v *view) {
	q := r.URL.Query()
	f := store.AuditFilter{Actor: q.Get("vem"), Action: q.Get("vad"), Limit: 300}
	cat := q.Get("kategori")
	if v.Admin.Super {
		f.All = true
		if cat != "" {
			f.All, f.Scopes = false, []string{cat}
		}
	} else {
		f.Scopes = v.Admin.Scopes()
		if cat != "" && v.Admin.Can(cat) {
			f.Scopes = []string{cat}
		}
	}
	list, err := s.store.AuditLog(r.Context(), f)
	if err != nil {
		s.log.Error("read audit log", "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	actors, _ := s.store.AuditActors(r.Context())
	var cats []config.Category
	for _, c := range s.conf().Categories {
		if v.Admin.Can(c.ID) {
			cats = append(cats, c)
		}
	}
	v.Title = i18n.T(v.Lang, "audit.title")
	v.Data = map[string]any{
		"Entries":    list,
		"Actors":     actors,
		"Actions":    []string{"resource.", "category.", "grants.", "booking.", "admin.login"},
		"Categories": cats,
		"Who":        f.Actor,
		"What":       f.Action,
		"Category":   cat,
	}
	s.render(w, r, http.StatusOK, "admin_audit.html", v)
}

// mayRead reports whether an admin may read an entry: a superadmin reads
// everything, a category admin what belongs to their categories.
func (a *adminUser) mayRead(e store.AuditEntry) bool {
	if a.Super {
		return true
	}
	for _, sc := range e.Scopes {
		if a.Cats[sc] {
			return true
		}
	}
	return false
}

func (s *Server) handleAuditEntry(w http.ResponseWriter, r *http.Request, v *view) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.errorPage(w, r, http.StatusNotFound, "audit.noentry", "")
		return
	}
	e, err := s.store.AuditByID(r.Context(), id)
	if err != nil || !v.Admin.mayRead(e) {
		// One the admin may not read is reported like one that is not there.
		s.errorPage(w, r, http.StatusNotFound, "audit.noentry", "")
		return
	}
	v.Title = i18n.T(v.Lang, "audit.entry", strconv.FormatInt(e.ID, 10))
	v.Data = map[string]any{"Entry": e, "Diff": folded(lineDiff(e.Before, e.After), 3)}
	s.render(w, r, http.StatusOK, "admin_audit_entry.html", v)
}

// diffLine is one line of a change: kept, added or removed.
type diffLine struct {
	Kind string // "same", "add" or "del"
	Text string
}

// lineDiff compares two documents line by line, by longest common
// subsequence. The documents are a page of YAML at most, so the plain
// quadratic table is plenty.
func lineDiff(before, after string) []diffLine {
	split := func(s string) []string {
		s = strings.TrimRight(s, "\n")
		if s == "" {
			return nil
		}
		return strings.Split(s, "\n")
	}
	a, b := split(before), split(after)
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var out []diffLine
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			out = append(out, diffLine{"same", a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, diffLine{"del", a[i]})
			i++
		default:
			out = append(out, diffLine{"add", b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, diffLine{"del", a[i]})
	}
	for ; j < m; j++ {
		out = append(out, diffLine{"add", b[j]})
	}
	return out
}

// folded keeps the changed lines and a few around each, and stands a single
// "⋯ n lines" in for every longer stretch nothing happened in.
func folded(diff []diffLine, context int) []diffLine {
	keep := make([]bool, len(diff))
	for i, d := range diff {
		if d.Kind == "same" {
			continue
		}
		for j := max(0, i-context); j <= min(len(diff)-1, i+context); j++ {
			keep[j] = true
		}
	}
	var out []diffLine
	for i := 0; i < len(diff); {
		if keep[i] {
			out = append(out, diff[i])
			i++
			continue
		}
		j := i
		for j < len(diff) && !keep[j] {
			j++
		}
		out = append(out, diffLine{"gap", fmt.Sprintf("⋯ %d", j-i)})
		i = j
	}
	return out
}
