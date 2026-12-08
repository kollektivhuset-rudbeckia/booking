package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/auth"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/config"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/i18n"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/store"
)

// Who may change what.
//
// An admin is a Mattermost username with one or more grants. A grant is a
// category — the bikes, the tools, the guest rooms — or "*", which makes a
// superadmin. A category admin may change the category's own words, add,
// change, reorder, disable and remove the things in it, and see and cancel
// their bookings, and reads the audit log for it. A superadmin may do all of
// that everywhere, create and remove categories, and decide who else is an
// admin.
//
// Superadmins named in SUPERADMINS are superadmins whatever the database says,
// and logging in with ADMIN_PASSWORD still works too: it is a superadmin that
// the audit log calls by that name. It is there for the day Mattermost is down.

// adminUser is the admin making this request.
type adminUser struct {
	Username string
	// ViaPassword is a session opened with ADMIN_PASSWORD rather than a
	// person's own login link.
	ViaPassword bool
	Super       bool
	// FromEnv is a superadmin named in SUPERADMINS.
	FromEnv bool
	Cats    map[string]bool
}

// passwordActor is what the audit log calls a change made after logging in
// with ADMIN_PASSWORD.
const passwordActor = "ADMIN_PASSWORD"

// Actor is the name the audit log keeps for this admin.
func (a *adminUser) Actor() string {
	if a.ViaPassword {
		return passwordActor
	}
	return a.Username
}

// Can reports whether the admin looks after a category.
func (a *adminUser) Can(category string) bool {
	if a == nil {
		return false
	}
	return a.Super || (category != "" && a.Cats[category])
}

// CanResource reports whether the admin looks after a resource. One without a
// category is a superadmin's.
func (a *adminUser) CanResource(res config.Resource) bool { return a.Can(res.Category) }

// Scopes lists the categories the admin looks after, for the audit filter.
func (a *adminUser) Scopes() []string {
	var out []string
	for c := range a.Cats {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// adminFor works out who the admin on a request is, if anyone. The grants are
// read every time, so one taken away is gone on the next click.
func (s *Server) adminFor(r *http.Request, role auth.Role) *adminUser {
	if role.Admin() {
		return &adminUser{ViaPassword: true, Super: true}
	}
	username := s.guard.AdminUser(r)
	if username == "" {
		return nil
	}
	return s.adminNamed(r.Context(), username)
}

// adminNamed looks up what a username may do; nil if nothing.
func (s *Server) adminNamed(ctx context.Context, username string) *adminUser {
	username = store.Member(username)
	if username == "" {
		return nil
	}
	a := &adminUser{Username: username, Cats: map[string]bool{}}
	for _, su := range s.rt.Superadmins {
		if su == username {
			a.Super, a.FromEnv = true, true
		}
	}
	scopes, err := s.store.ScopesFor(ctx, username)
	if err != nil {
		s.log.Error("read admin grants", "user", username, "err", err)
	}
	for _, sc := range scopes {
		if sc == store.ScopeAll {
			a.Super = true
			continue
		}
		a.Cats[sc] = true
	}
	if !a.Super && len(a.Cats) == 0 {
		return nil
	}
	return a
}

// requireAdmin wraps an admin page: the house password first, then a
// personal admin login.
func (s *Server) requireAdmin(h func(http.ResponseWriter, *http.Request, *view)) http.Handler {
	return s.member(func(w http.ResponseWriter, r *http.Request, v *view) {
		if v.Admin == nil {
			http.Redirect(w, r, "/admin/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		h(w, r, v)
	})
}

// requireSuper wraps a page only a superadmin may see.
func (s *Server) requireSuper(h func(http.ResponseWriter, *http.Request, *view)) http.Handler {
	return s.requireAdmin(func(w http.ResponseWriter, r *http.Request, v *view) {
		if !v.Admin.Super {
			s.errorPage(w, r, http.StatusForbidden, "error.superonly", "error.superonly.how")
			return
		}
		h(w, r, v)
	})
}

// audit fills in who, when and from where.
func (s *Server) audit(r *http.Request, v *view, action, target string, scopes ...string) store.AuditEntry {
	actor := "system"
	if v != nil && v.Admin != nil {
		actor = v.Admin.Actor()
	}
	return store.AuditEntry{
		At:     s.now(),
		Actor:  actor,
		Action: action,
		Target: target,
		Scopes: scopes,
		IP:     s.clientIP(r),
	}
}

// --- the catalogue -----------------------------------------------------------

// loadCatalog reads the catalogue from the database. The first time, when the
// database has none, it is imported from config.yaml: that is how an existing
// house moves over without retyping anything.
func (s *Server) loadCatalog(ctx context.Context, seed *config.Config) error {
	empty, err := s.store.CatalogEmpty(ctx)
	if err != nil {
		return fmt.Errorf("read catalogue: %w", err)
	}
	if empty {
		var changes []store.CatalogChange
		var summary strings.Builder
		for i, cat := range seed.Categories {
			doc, err := config.MarshalCategory(cat)
			if err != nil {
				return err
			}
			changes = append(changes, store.CatalogChange{Kind: store.KindCategory, ID: cat.ID, Doc: doc, Position: (i + 1) * 10})
			fmt.Fprintf(&summary, "category: %s\n", cat.ID)
		}
		for i, res := range seed.Resources {
			doc, err := config.MarshalResource(res)
			if err != nil {
				return err
			}
			changes = append(changes, store.CatalogChange{Kind: store.KindResource, ID: res.ID, Doc: doc, Position: (i + 1) * 10})
			fmt.Fprintf(&summary, "resource: %s (%s)\n", res.ID, res.Category)
		}
		if len(changes) > 0 {
			entry := store.AuditEntry{At: s.now(), Actor: "system", Action: "catalog.import",
				Target: "config.yaml", After: summary.String(), Scopes: seed.CategoryIDs()}
			if err := s.store.ApplyCatalog(ctx, changes, entry); err != nil {
				return fmt.Errorf("import catalogue from config.yaml: %w", err)
			}
			s.log.Info("catalogue imported from config.yaml into the database",
				"categories", len(seed.Categories), "resources", len(seed.Resources))
		}
	}
	return s.reload(ctx)
}

// reload rebuilds the configuration from the database and swaps it in.
func (s *Server) reload(ctx context.Context) error {
	cats, res, err := s.store.Catalog(ctx)
	if err != nil {
		return fmt.Errorf("read catalogue: %w", err)
	}
	cfg, err := config.Assemble(s.site, docs(cats), docs(res))
	if err != nil {
		return fmt.Errorf("the catalogue in the database is not valid: %w", err)
	}
	s.cfg.Store(cfg)
	return nil
}

func docs(entries []store.CatalogEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Doc
	}
	return out
}

// --- logging in --------------------------------------------------------------

// loginLinkLife is how long a login link works. Long enough to switch to the
// chat and back, short enough that an old message is no key.
const loginLinkLife = 15 * time.Minute

func (s *Server) handleAdminLoginForm(w http.ResponseWriter, r *http.Request, v *view) {
	next := safeAdminNext(r.URL.Query().Get("next"))
	if v.Admin != nil {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	s.renderAdminLogin(w, r, v, http.StatusOK, next, "", "")
}

func (s *Server) renderAdminLogin(w http.ResponseWriter, r *http.Request, v *view, status int, next, username, sent string) {
	v.Title = i18n.T(v.Lang, "adminlogin.title")
	data := map[string]any{"Next": next, "Username": username, "Sent": sent}
	if username == "" && v.Ident.MMUsername != "" {
		data["Username"] = v.Ident.MMUsername
	}
	if s.rt.Demo {
		data["DemoAdmins"] = s.demoAdmins(r.Context())
	}
	v.Data = data
	s.render(w, r, status, "admin_login.html", v)
}

// demoAccount is one admin the demo offers to log in as with one click.
type demoAccount struct {
	Username string
	Super    bool
	Cats     []config.Category
}

func (s *Server) demoAdmins(ctx context.Context) []demoAccount {
	grants, err := s.store.Grants(ctx)
	if err != nil {
		return nil
	}
	cfg := s.conf()
	var out []demoAccount
	index := map[string]int{}
	for _, g := range grants {
		i, ok := index[g.Username]
		if !ok {
			i = len(out)
			index[g.Username] = i
			out = append(out, demoAccount{Username: g.Username})
		}
		if g.Scope == store.ScopeAll {
			out[i].Super = true
		} else if cat, ok := cfg.Category(g.Scope); ok {
			out[i].Cats = append(out[i].Cats, cat)
		}
	}
	// The superadmins last: the narrow roles are the interesting ones to try.
	sort.SliceStable(out, func(a, b int) bool { return !out[a].Super && out[b].Super })
	return out
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request, v *view) {
	if err := r.ParseForm(); err != nil {
		s.errorPage(w, r, http.StatusBadRequest, "error.form", "error.form.detail")
		return
	}
	next := safeAdminNext(r.FormValue("next"))
	username := store.Member(r.FormValue("username"))
	ip := s.clientIP(r)
	now := s.now()
	if username == "" {
		s.renderAdminLogin(w, r, v, http.StatusBadRequest, next, "", "")
		return
	}
	if !throttle.allow(ip, now) {
		v.Flash, v.FlashKind = i18n.T(v.Lang, "login.throttled"), "error"
		s.renderAdminLogin(w, r, v, http.StatusTooManyRequests, next, username, "")
		return
	}
	// Every request counts against the throttle, so the form cannot be used
	// to fill someone's chat with links.
	throttle.fail(ip, now)

	// The answer is the same whether or not the name is an admin's, so the
	// form cannot be used to find out who is.
	if s.adminNamed(r.Context(), username) != nil {
		if err := s.sendLoginLink(r, v, username, next); err != nil {
			s.log.Error("send admin login link", "user", username, "err", err)
		}
	} else {
		s.log.Warn("admin login asked for by somebody who is not an admin", "user", username, "ip", ip)
	}
	s.renderAdminLogin(w, r, v, http.StatusOK, next, username, username)
}

func (s *Server) sendLoginLink(r *http.Request, v *view, username, next string) error {
	ctx := r.Context()
	token := auth.Token()
	if err := s.store.CreateLoginLink(ctx, auth.HashToken(token), username, s.now().Add(loginLinkLife)); err != nil {
		return err
	}
	link := s.rt.BaseURL + "/admin/inlogg/" + token
	if next != "/admin" {
		link += "?next=" + url.QueryEscape(next)
	}
	msg := i18n.T(v.Lang, "adminlogin.dm", link, int(loginLinkLife.Minutes()))
	if !s.mm.Enabled() {
		// Without a bot the link goes where every other message goes: the log.
		s.log.Info("admin login link (Mattermost is not configured)", "user", username, "link", link)
		return nil
	}
	user, err := s.mm.ByUsername(ctx, username)
	if err != nil {
		return fmt.Errorf("look up %s: %w", username, err)
	}
	return s.mm.DM(ctx, user.ID, msg)
}

// handleAdminLinkForm shows what a login link would do and asks for a click.
// Using the link up on GET would let a chat's link preview log in instead of
// the person, so only the button does.
func (s *Server) handleAdminLinkForm(w http.ResponseWriter, r *http.Request) {
	role := s.guard.Role(r)
	v := s.newView(r, role)
	token := r.PathValue("token")
	username, err := s.store.PeekLoginLink(r.Context(), auth.HashToken(token), s.now())
	if err != nil {
		s.errorPage(w, r, http.StatusNotFound, "adminlogin.badlink", "adminlogin.badlink.how")
		return
	}
	v.Title = i18n.T(v.Lang, "adminlogin.title")
	v.Data = map[string]any{"Username": username, "Token": token, "Next": safeAdminNext(r.URL.Query().Get("next"))}
	s.render(w, r, http.StatusOK, "admin_link.html", v)
}

func (s *Server) handleAdminLinkUse(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	username, err := s.store.UseLoginLink(r.Context(), auth.HashToken(token), s.now())
	if err != nil {
		if !errors.Is(err, store.ErrLoginLink) {
			s.log.Error("use admin login link", "err", err)
		}
		s.errorPage(w, r, http.StatusNotFound, "adminlogin.badlink", "adminlogin.badlink.how")
		return
	}
	s.startAdminSession(w, r, username, "link")
}

// handleAdminDemoLogin logs in as any admin with one click. Demo only: it is
// how somebody trying the site out sees what each role sees.
func (s *Server) handleAdminDemoLogin(w http.ResponseWriter, r *http.Request, v *view) {
	if !s.rt.Demo {
		http.NotFound(w, r)
		return
	}
	username := store.Member(r.FormValue("username"))
	if s.adminNamed(r.Context(), username) == nil {
		s.errorPage(w, r, http.StatusForbidden, "error.adminonly", "error.adminonly.how")
		return
	}
	s.startAdminSession(w, r, username, "demo")
}

func (s *Server) startAdminSession(w http.ResponseWriter, r *http.Request, username, how string) {
	admin := s.adminNamed(r.Context(), username)
	if admin == nil {
		// The grant went between the link and the click.
		s.errorPage(w, r, http.StatusForbidden, "error.adminonly", "error.adminonly.how")
		return
	}
	s.guard.IssueAdmin(w, username)
	// A login link is proof enough that the person lives here too.
	if !s.guard.Role(r).LoggedIn() {
		s.guard.Issue(w, auth.RoleMember)
	}
	entry := store.AuditEntry{At: s.now(), Actor: username, Action: "admin.login", Target: how, IP: s.clientIP(r)}
	if err := s.store.Audit(r.Context(), entry); err != nil {
		s.log.Error("audit admin login", "err", err)
	}
	s.log.Info("admin login", "user", username, "via", how)
	http.Redirect(w, r, safeAdminNext(r.FormValue("next")), http.StatusSeeOther)
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	s.guard.ClearAdmin(w)
	// An ADMIN_PASSWORD session is the house session itself; step it down
	// to an ordinary one rather than throwing the visitor out of the house.
	if s.guard.Role(r).Admin() {
		s.guard.Issue(w, auth.RoleMember)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// safeAdminNext keeps the after-login redirect inside the admin pages.
func safeAdminNext(next string) string {
	next = safeNext(next)
	if !strings.HasPrefix(next, "/admin") || strings.HasPrefix(next, "/admin/login") || strings.HasPrefix(next, "/admin/inlogg") {
		return "/admin"
	}
	return next
}
