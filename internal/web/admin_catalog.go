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

	"gopkg.in/yaml.v3"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/config"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/i18n"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/store"
)

// The catalogue pages: what can be booked, and under which rules. What used to
// be an edit to config.yaml and a restart is a form now, and every save is
// checked by the same validation the file went through before it is kept.

// idPattern is what an id may look like. It is in every address and in the
// database, so it is plain and it never changes once made.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// catalogGroup is one category on the catalogue page, with everything in it,
// the disabled things included.
type catalogGroup struct {
	Category  config.Category
	CanEdit   bool
	Resources []config.Resource
	Loose     bool
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request, v *view) {
	cfg := s.conf()
	var groups []catalogGroup
	for _, cat := range cfg.Categories {
		if !v.Admin.Can(cat.ID) {
			continue
		}
		g := catalogGroup{Category: cat, CanEdit: true}
		for _, res := range cfg.Resources {
			if res.Category == cat.ID {
				g.Resources = append(g.Resources, res)
			}
		}
		groups = append(groups, g)
	}
	if v.Admin.Super {
		g := catalogGroup{Loose: true}
		for _, res := range cfg.Resources {
			if res.Category == "" {
				g.Resources = append(g.Resources, res)
			}
		}
		if len(g.Resources) > 0 {
			groups = append(groups, g)
		}
	}
	q := r.URL.Query()
	switch {
	case q.Get("sparat") != "":
		v.Flash, v.FlashKind = i18n.T(v.Lang, "adminres.saved", q.Get("sparat")), "ok"
	case q.Get("oforandrad") != "":
		v.Flash, v.FlashKind = i18n.T(v.Lang, "adminres.unchanged", q.Get("oforandrad")), "ok"
	case q.Get("borttagen") != "":
		v.Flash, v.FlashKind = i18n.T(v.Lang, "adminres.deleted", q.Get("borttagen")), "ok"
	case q.Get("dold") != "":
		v.Flash, v.FlashKind = i18n.T(v.Lang, "admin.hidden.flash", q.Get("dold")), "ok"
	case q.Get("visad") != "":
		v.Flash, v.FlashKind = i18n.T(v.Lang, "admin.shown.flash", q.Get("visad")), "ok"
	}
	v.Title = i18n.T(v.Lang, "adminres.title")
	data := map[string]any{"Groups": groups, "Now": s.now()}
	if v.Admin.Super {
		data["Categories"] = s.categoryRows(r.Context())
	}
	v.Data = data
	s.render(w, r, http.StatusOK, "admin_catalog.html", v)
}

// handleCatalogExport hands out the catalogue as config.yaml, site settings
// included: a backup that can be read, diffed and put back in a repository.
func (s *Server) handleCatalogExport(w http.ResponseWriter, r *http.Request, v *view) {
	cfg := s.conf()
	out := struct {
		Site       config.Site       `yaml:"site"`
		Categories []config.Category `yaml:"categories"`
		Resources  []config.Resource `yaml:"resources"`
	}{cfg.Site, cfg.Categories, cfg.Resources}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="config.yaml"`)
	fmt.Fprintf(w, "# Exported from %s on %s by %s.\n", s.rt.BaseURL,
		s.now().In(cfg.Location()).Format("2006-01-02 15:04"), v.Admin.Actor())
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		s.log.Error("export catalogue", "err", err)
	}
	enc.Close()
}

// --- resources -----------------------------------------------------------------

// resourceForm is the resource form as typed, so a refused save comes back
// with every field as it was rather than as it was stored.
type resourceForm struct {
	ID, Category                          string
	Name, NameEN, Emoji                   string
	Description, DescriptionEN            string
	Location, LocationEN                  string
	Instructions, InstructionsEN, InfoURL string
	Enabled                               bool
	Opens                                 string

	Mode                                   string
	Durations                              string
	CustomDuration                         bool
	MinDurationMinutes, MaxDurationMinutes string
	SlotStepMinutes, OpenFrom, OpenTo      string
	MinDays, MaxDays, CheckIn, CheckOut    string
	BufferMinutes, MaxAdvanceDays          string
	MinNoticeMinutes, MaxActivePerUser     string
	MaxHoursPerWeekPerUser, Caretakers     string
	NotifyCaretakers                       bool
	GuideSV, GuideEN                       string
}

func formFromResource(res config.Resource) resourceForm {
	ru := res.Rules
	num := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	var durs []string
	for _, d := range ru.Durations {
		durs = append(durs, strconv.FormatFloat(d, 'f', -1, 64))
	}
	hoursWeek := ""
	if ru.MaxHoursPerWeekPerUser != 0 {
		hoursWeek = strconv.FormatFloat(ru.MaxHoursPerWeekPerUser, 'f', -1, 64)
	}
	return resourceForm{
		ID: res.ID, Category: res.Category,
		Name: res.Name, NameEN: res.NameEN, Emoji: res.Emoji,
		Description: res.Description, DescriptionEN: res.DescriptionEN,
		Location: res.Location, LocationEN: res.LocationEN,
		Instructions: res.Instructions, InstructionsEN: res.InstructionsEN,
		InfoURL: res.InfoURL, Enabled: res.On(), Opens: res.Opens,
		Mode: string(ru.Mode), Durations: strings.Join(durs, " "), CustomDuration: ru.CustomDuration,
		MinDurationMinutes: num(ru.MinDurationMinutes), MaxDurationMinutes: num(ru.MaxDurationMinutes),
		SlotStepMinutes: num(ru.SlotStepMinutes), OpenFrom: ru.OpenFrom, OpenTo: ru.OpenTo,
		MinDays: num(ru.MinDays), MaxDays: num(ru.MaxDays), CheckIn: ru.CheckIn, CheckOut: ru.CheckOut,
		BufferMinutes: num(ru.BufferMinutes), MaxAdvanceDays: num(ru.MaxAdvanceDays),
		MinNoticeMinutes: num(ru.MinNoticeMinutes), MaxActivePerUser: num(ru.MaxActivePerUser),
		MaxHoursPerWeekPerUser: hoursWeek, Caretakers: strings.Join(ru.Caretakers, ", "),
		NotifyCaretakers: ru.NotifyCaretakers,
		GuideSV:          res.Guide.Markdown("sv"), GuideEN: res.Guide.Markdown("en"),
	}
}

func readResourceForm(r *http.Request) resourceForm {
	t := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	return resourceForm{
		ID: strings.ToLower(t("id")), Category: t("category"),
		Name: t("name"), NameEN: t("name_en"), Emoji: t("emoji"),
		Description: t("description"), DescriptionEN: t("description_en"),
		Location: t("location"), LocationEN: t("location_en"),
		Instructions: t("instructions"), InstructionsEN: t("instructions_en"),
		InfoURL: t("info_url"), Enabled: r.FormValue("enabled") != "", Opens: t("opens"),
		Mode: t("mode"), Durations: t("durations"), CustomDuration: r.FormValue("custom_duration") != "",
		MinDurationMinutes: t("min_duration_minutes"), MaxDurationMinutes: t("max_duration_minutes"),
		SlotStepMinutes: t("slot_step_minutes"), OpenFrom: t("open_from"), OpenTo: t("open_to"),
		MinDays: t("min_days"), MaxDays: t("max_days"), CheckIn: t("check_in"), CheckOut: t("check_out"),
		BufferMinutes: t("buffer_minutes"), MaxAdvanceDays: t("max_advance_days"),
		MinNoticeMinutes: t("min_notice_minutes"), MaxActivePerUser: t("max_active_per_user"),
		MaxHoursPerWeekPerUser: t("max_hours_per_week_per_user"), Caretakers: t("caretakers"),
		NotifyCaretakers: r.FormValue("notify_caretakers") != "",
		GuideSV:          strings.TrimSpace(strings.ReplaceAll(r.FormValue("guide"), "\r\n", "\n")),
		GuideEN:          strings.TrimSpace(strings.ReplaceAll(r.FormValue("guide_en"), "\r\n", "\n")),
	}
}

// apply writes the form over a resource. Fields the form does not show are
// kept as they were.
func (f resourceForm) apply(lang i18n.Lang, base config.Resource) (config.Resource, []string) {
	var errs []string
	integer := func(label, s string) int {
		if s == "" {
			return 0
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			errs = append(errs, i18n.T(lang, "adminres.badnumber", i18n.T(lang, label), s))
			return 0
		}
		return n
	}
	decimal := func(label, s string) float64 {
		if s == "" {
			return 0
		}
		n, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
		if err != nil || n < 0 {
			errs = append(errs, i18n.T(lang, "adminres.badnumber", i18n.T(lang, label), s))
			return 0
		}
		return n
	}

	res := base
	res.ID, res.Category = f.ID, f.Category
	res.Name, res.NameEN, res.Emoji = f.Name, f.NameEN, f.Emoji
	res.Description, res.DescriptionEN = f.Description, f.DescriptionEN
	res.Location, res.LocationEN = f.Location, f.LocationEN
	res.Instructions, res.InstructionsEN = f.Instructions, f.InstructionsEN
	res.InfoURL, res.Opens = f.InfoURL, f.Opens
	if f.Enabled {
		res.Enabled = nil
	} else {
		off := false
		res.Enabled = &off
	}
	if res.Name == "" {
		errs = append(errs, i18n.T(lang, "adminres.noname"))
	}

	ru := config.Rules{
		Mode:             config.Mode(f.Mode),
		BufferMinutes:    integer("adminres.buffer", f.BufferMinutes),
		MaxAdvanceDays:   integer("adminres.advance", f.MaxAdvanceDays),
		MinNoticeMinutes: integer("adminres.notice", f.MinNoticeMinutes),
		MaxActivePerUser: integer("adminres.maxactive", f.MaxActivePerUser),
		NotifyCaretakers: f.NotifyCaretakers,
		RequireApproval:  base.Rules.RequireApproval,
	}
	for _, u := range splitList(f.Caretakers) {
		ru.Caretakers = append(ru.Caretakers, store.Member(u))
	}
	switch ru.Mode {
	case config.ModeHours:
		for _, d := range splitNumbers(f.Durations) {
			ru.Durations = append(ru.Durations, decimal("adminres.durations", d))
		}
		ru.CustomDuration = f.CustomDuration
		ru.MinDurationMinutes = integer("adminres.mindur", f.MinDurationMinutes)
		ru.MaxDurationMinutes = integer("adminres.maxdur", f.MaxDurationMinutes)
		ru.SlotStepMinutes = integer("adminres.step", f.SlotStepMinutes)
		ru.OpenFrom, ru.OpenTo = f.OpenFrom, f.OpenTo
		ru.MaxHoursPerWeekPerUser = decimal("adminres.hoursweek", f.MaxHoursPerWeekPerUser)
	case config.ModeDays:
		ru.MinDays = integer("adminres.mindays", f.MinDays)
		ru.MaxDays = integer("adminres.maxdays", f.MaxDays)
		ru.CheckIn, ru.CheckOut = f.CheckIn, f.CheckOut
	default:
		errs = append(errs, i18n.T(lang, "adminres.nomode"))
	}
	res.Rules = ru

	guide, err := config.GuideFromMarkdown(f.GuideSV, f.GuideEN)
	if err != nil {
		errs = append(errs, i18n.T(lang, "adminres.badguide", err.Error()))
	}
	res.Guide = guide
	return res, errs
}

// splitList reads "simm, gabor" or "simm gabor".
func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
}

// splitNumbers reads "0.5 1 2", "0,5; 1; 2" and "0.5, 1, 2". A comma is a
// decimal comma when it sits inside a number, as Swedish writes it.
func splitNumbers(s string) []string {
	s = strings.ReplaceAll(s, ", ", " ")
	var out []string
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ';' }) {
		if strings.Count(tok, ",") > 1 || (strings.Contains(tok, ",") && strings.Contains(tok, ".")) {
			out = append(out, strings.Split(tok, ",")...)
			continue
		}
		out = append(out, tok)
	}
	return out
}

func (s *Server) renderResourceForm(w http.ResponseWriter, r *http.Request, v *view, status int, f resourceForm, isNew bool, errs []string) {
	cfg := s.conf()
	var cats []config.Category
	for _, c := range cfg.Categories {
		if v.Admin.Can(c.ID) {
			cats = append(cats, c)
		}
	}
	if isNew {
		v.Title = i18n.T(v.Lang, "adminres.new")
	} else {
		v.Title = f.Name
	}
	var images []string
	for name := range s.assets {
		if strings.HasPrefix(name, "guides/") {
			images = append(images, name)
		}
	}
	sort.Strings(images)
	data := map[string]any{
		"Form":       f,
		"New":        isNew,
		"Errors":     errs,
		"Summary":    s.formSummary(v.Lang, f),
		// A new thing is filled in from the top; an existing one is opened
		// where it is to be changed. A refused save opens everything, so no
		// complaint hides in a closed section.
		"Open": isNew || len(errs) > 0,
		"Categories": cats,
		"CanLoose":   v.Admin.Super,
		"Images":     images,
	}
	if !isNew {
		data["History"] = s.recentAudit(r.Context(), "resource.", f.ID)
	}
	v.Data = data
	s.render(w, r, status, "admin_resource.html", v)
}

func (s *Server) handleResourceNew(w http.ResponseWriter, r *http.Request, v *view) {
	cat := r.URL.Query().Get("kategori")
	if !v.Admin.Can(cat) {
		cat = ""
		for _, c := range s.conf().Categories {
			if v.Admin.Can(c.ID) {
				cat = c.ID
				break
			}
		}
	}
	mode := config.ModeHours
	if r.URL.Query().Get("lage") == string(config.ModeDays) {
		mode = config.ModeDays
	}
	// A new thing starts from the defaults the validation would fill in, so
	// the form shows the rules it will really get.
	seed := config.Resource{ID: "ny", Name: "-", Category: cat, Rules: config.Rules{Mode: mode}}
	if probe, err := config.Assemble(s.site, nil, []string{mustMarshal(config.Resource{ID: "ny", Name: "-", Rules: seed.Rules})}); err == nil {
		seed.Rules = probe.Resources[0].Rules
	}
	f := formFromResource(seed)
	f.ID, f.Name, f.Category = "", "", cat
	// A new thing is hidden until somebody turns it on: it can be filled
	// in over a few sittings without the house booking half of it.
	f.Enabled = false
	s.renderResourceForm(w, r, v, http.StatusOK, f, true, nil)
}

func mustMarshal(res config.Resource) string {
	doc, err := config.MarshalResource(res)
	if err != nil {
		panic(err)
	}
	return doc
}

func (s *Server) handleResourceCreate(w http.ResponseWriter, r *http.Request, v *view) {
	s.saveResource(w, r, v, "")
}

func (s *Server) handleResourceEdit(w http.ResponseWriter, r *http.Request, v *view) {
	res, ok := s.conf().Resource(r.PathValue("id"))
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "error.noresource", "error.noresource.how")
		return
	}
	if !v.Admin.CanResource(res) {
		s.errorPage(w, r, http.StatusForbidden, "error.notyours", "error.notyours.how")
		return
	}
	s.renderResourceForm(w, r, v, http.StatusOK, formFromResource(res), false, nil)
}

func (s *Server) handleResourceSave(w http.ResponseWriter, r *http.Request, v *view) {
	s.saveResource(w, r, v, r.PathValue("id"))
}

// saveResource creates (id == "") or changes a resource.
func (s *Server) saveResource(w http.ResponseWriter, r *http.Request, v *view, id string) {
	if err := r.ParseForm(); err != nil {
		s.errorPage(w, r, http.StatusBadRequest, "error.form", "error.form.detail")
		return
	}
	ctx := r.Context()
	s.editMu.Lock()
	defer s.editMu.Unlock()

	cats, entries, err := s.store.Catalog(ctx)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	isNew := id == ""
	f := readResourceForm(r)
	var base config.Resource
	var before string
	at := -1
	if !isNew {
		for i, e := range entries {
			if e.ID == id {
				at, before = i, e.Doc
			}
		}
		if at < 0 {
			s.errorPage(w, r, http.StatusNotFound, "error.noresource", "error.noresource.how")
			return
		}
		if base, err = config.ParseResource(before); err != nil {
			s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
			return
		}
		if !v.Admin.CanResource(base) {
			s.errorPage(w, r, http.StatusForbidden, "error.notyours", "error.notyours.how")
			return
		}
		f.ID = id
	}

	res, errs := f.apply(v.Lang, base)
	if isNew {
		switch {
		case !idPattern.MatchString(res.ID):
			errs = append(errs, i18n.T(v.Lang, "adminres.badid"))
		case s.hasEntry(entries, res.ID):
			errs = append(errs, i18n.T(v.Lang, "adminres.idtaken", res.ID))
		}
	}
	if !v.Admin.Can(res.Category) && !(res.Category == "" && v.Admin.Super) {
		errs = append(errs, i18n.T(v.Lang, "adminres.nocategory"))
	}
	for _, e := range s.missingImages(ctx, res) {
		errs = append(errs, i18n.T(v.Lang, "adminres.noimage", e))
	}
	var after string
	if len(errs) == 0 {
		if after, err = config.MarshalResource(res); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) == 0 {
		// Try the whole catalogue with the change in it, exactly as it would
		// be loaded, before anything is written.
		trial := docs(entries)
		if isNew {
			trial = append(trial, after)
		} else {
			trial[at] = after
		}
		if _, err := config.Assemble(s.site, docs(cats), trial); err != nil {
			errs = append(errs, i18n.T(v.Lang, "adminres.invalid", strings.TrimPrefix(err.Error(), fmt.Sprintf("resource %q: ", res.ID))))
		}
	}
	if len(errs) > 0 {
		s.renderResourceForm(w, r, v, http.StatusUnprocessableEntity, f, isNew, errs)
		return
	}
	if after == before {
		http.Redirect(w, r, "/admin/resurser?oforandrad="+url.QueryEscape(res.NameFor(string(v.Lang))), http.StatusSeeOther)
		return
	}

	action := "resource.update"
	if isNew {
		action = "resource.create"
	}
	entry := s.audit(r, v, action, res.ID, res.Category, base.Category)
	entry.Before, entry.After = before, after
	change := store.CatalogChange{Kind: store.KindResource, ID: res.ID, Doc: after}
	if err := s.store.ApplyCatalog(ctx, []store.CatalogChange{change}, entry); err != nil {
		s.log.Error("save resource", "id", res.ID, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	if err := s.reload(ctx); err != nil {
		s.log.Error("reload catalogue", "err", err)
	}
	s.log.Info("resource saved", "id", res.ID, "admin", v.Admin.Actor(), "action", action)
	http.Redirect(w, r, "/admin/resurser?sparat="+url.QueryEscape(res.NameFor(string(v.Lang)))+"#"+res.ID, http.StatusSeeOther)
}

func (s *Server) hasEntry(entries []store.CatalogEntry, id string) bool {
	for _, e := range entries {
		if e.ID == id {
			return true
		}
	}
	return false
}

// missingImages lists guide pictures that are not in the binary. They are
// built in, so a typo would otherwise be a broken picture for the house.
func (s *Server) missingImages(ctx context.Context, res config.Resource) []string {
	if res.Guide == nil {
		return nil
	}
	var out []string
	for _, st := range res.Guide.Steps {
		for _, im := range st.Images {
			if !s.imageExists(ctx, im.File) {
				out = append(out, im.File)
			}
		}
	}
	return out
}

func (s *Server) handleResourceDelete(w http.ResponseWriter, r *http.Request, v *view) {
	ctx := r.Context()
	id := r.PathValue("id")
	s.editMu.Lock()
	defer s.editMu.Unlock()
	res, ok := s.conf().Resource(id)
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "error.noresource", "error.noresource.how")
		return
	}
	if !v.Admin.CanResource(res) {
		s.errorPage(w, r, http.StatusForbidden, "error.notyours", "error.notyours.how")
		return
	}
	n, err := s.store.CountForResource(ctx, id)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	if n > 0 {
		// The bookings would point at nothing. Turning it off keeps the
		// history and takes it off the site just the same.
		s.renderError(w, r, http.StatusConflict, i18n.T(v.Lang, "adminres.inuse"),
			i18n.T(v.Lang, "adminres.inuse.how", i18n.Count(v.Lang, "booking", n)))
		return
	}
	before, _ := config.MarshalResource(res)
	entry := s.audit(r, v, "resource.delete", id, res.Category)
	entry.Before = before
	change := store.CatalogChange{Kind: store.KindResource, ID: id, Delete: true}
	if err := s.store.ApplyCatalog(ctx, []store.CatalogChange{change}, entry); err != nil {
		s.log.Error("delete resource", "id", id, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	if err := s.reload(ctx); err != nil {
		s.log.Error("reload catalogue", "err", err)
	}
	http.Redirect(w, r, "/admin/resurser?borttagen="+url.QueryEscape(res.NameFor(string(v.Lang))), http.StatusSeeOther)
}

// handleResourceMove moves a resource one step up or down among the others in
// its category: the order the start page shows them in.
// handleResourceVisibility turns one thing off or on from the list, the same
// as the tick box on its form: off, it leaves the site and cannot be booked.
func (s *Server) handleResourceVisibility(w http.ResponseWriter, r *http.Request, v *view) {
	ctx := r.Context()
	id := r.PathValue("id")
	hide := r.FormValue("synlighet") == "dolj"
	s.editMu.Lock()
	defer s.editMu.Unlock()
	cats, entries, err := s.store.Catalog(ctx)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	at := -1
	for i, e := range entries {
		if e.ID == id {
			at = i
		}
	}
	if at < 0 {
		s.errorPage(w, r, http.StatusNotFound, "error.noresource", "error.noresource.how")
		return
	}
	before := entries[at].Doc
	res, err := config.ParseResource(before)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	if !v.Admin.CanResource(res) {
		s.errorPage(w, r, http.StatusForbidden, "error.notyours", "error.notyours.how")
		return
	}
	flash := "visad"
	if hide {
		flash = "dold"
	}
	back := "/admin/resurser?" + flash + "=" + url.QueryEscape(res.Name) + "#" + id
	if res.On() == !hide {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if hide {
		off := false
		res.Enabled = &off
	} else {
		res.Enabled = nil
	}
	after, err := config.MarshalResource(res)
	if err == nil {
		trial := docs(entries)
		trial[at] = after
		_, err = config.Assemble(s.site, docs(cats), trial)
	}
	if err != nil {
		s.renderError(w, r, http.StatusUnprocessableEntity, i18n.T(v.Lang, "adminres.invalid", err.Error()), "")
		return
	}
	action := "resource.show"
	if hide {
		action = "resource.hide"
	}
	entry := s.audit(r, v, action, id, res.Category)
	entry.Before, entry.After = before, after
	change := store.CatalogChange{Kind: store.KindResource, ID: id, Doc: after}
	if err := s.store.ApplyCatalog(ctx, []store.CatalogChange{change}, entry); err != nil {
		s.log.Error("resource visibility", "id", id, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	if err := s.reload(ctx); err != nil {
		s.log.Error("reload catalogue", "err", err)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) handleResourceMove(w http.ResponseWriter, r *http.Request, v *view) {
	ctx := r.Context()
	id := r.PathValue("id")
	s.editMu.Lock()
	defer s.editMu.Unlock()
	res, ok := s.conf().Resource(id)
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "error.noresource", "error.noresource.how")
		return
	}
	if !v.Admin.CanResource(res) {
		s.errorPage(w, r, http.StatusForbidden, "error.notyours", "error.notyours.how")
		return
	}
	_, entries, err := s.store.Catalog(ctx)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	// The siblings, in order.
	var sib []store.CatalogEntry
	cfg := s.conf()
	for _, e := range entries {
		if other, ok := cfg.Resource(e.ID); ok && other.Category == res.Category {
			sib = append(sib, e)
		}
	}
	s.swap(w, r, v, store.KindResource, sib, id, r.FormValue("riktning"), res.Category, "resource.move")
}

// swap trades places between an entry and its neighbour and logs the new
// order. It is shared by resources and categories.
func (s *Server) swap(w http.ResponseWriter, r *http.Request, v *view, kind string, sib []store.CatalogEntry, id, dir, scope, action string) {
	i := -1
	for n, e := range sib {
		if e.ID == id {
			i = n
		}
	}
	j := i - 1
	if dir == "ner" {
		j = i + 1
	}
	if i < 0 || j < 0 || j >= len(sib) {
		http.Redirect(w, r, "/admin/resurser", http.StatusSeeOther)
		return
	}
	order := func(list []store.CatalogEntry) string {
		var b strings.Builder
		for _, e := range list {
			b.WriteString("- " + e.ID + "\n")
		}
		return b.String()
	}
	entry := s.audit(r, v, action, id, scope)
	entry.Before = order(sib)
	a, b := sib[i], sib[j]
	sib[i], sib[j] = sib[j], sib[i]
	entry.After = order(sib)
	changes := []store.CatalogChange{
		{Kind: kind, ID: a.ID, Doc: a.Doc, Position: b.Position},
		{Kind: kind, ID: b.ID, Doc: b.Doc, Position: a.Position},
	}
	if a.Position == b.Position {
		changes[0].Position = b.Position + 1
	}
	if err := s.store.ApplyCatalog(r.Context(), changes, entry); err != nil {
		s.log.Error("move", "kind", kind, "id", id, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	if err := s.reload(r.Context()); err != nil {
		s.log.Error("reload catalogue", "err", err)
	}
	http.Redirect(w, r, "/admin/resurser#"+id, http.StatusSeeOther)
}

// --- categories ------------------------------------------------------------------

type categoryForm struct {
	ID, Name, NameEN, Emoji    string
	Description, DescriptionEN string
	Link, LinkText, LinkTextEN string
	Collapse                   bool
}

func formFromCategory(c config.Category) categoryForm {
	return categoryForm{ID: c.ID, Name: c.Name, NameEN: c.NameEN, Emoji: c.Emoji,
		Description: c.Description, DescriptionEN: c.DescriptionEN,
		Link: c.Link, LinkText: c.LinkText, LinkTextEN: c.LinkTextEN, Collapse: c.Collapse}
}

func readCategoryForm(r *http.Request) categoryForm {
	t := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	return categoryForm{ID: strings.ToLower(t("id")), Name: t("name"), NameEN: t("name_en"), Emoji: t("emoji"),
		Description: t("description"), DescriptionEN: t("description_en"),
		Link: t("link"), LinkText: t("link_text"), LinkTextEN: t("link_text_en"),
		Collapse: r.FormValue("collapse") != ""}
}

func (f categoryForm) category() config.Category {
	return config.Category{ID: f.ID, Name: f.Name, NameEN: f.NameEN, Emoji: f.Emoji,
		Description: f.Description, DescriptionEN: f.DescriptionEN,
		Link: f.Link, LinkText: f.LinkText, LinkTextEN: f.LinkTextEN, Collapse: f.Collapse}
}

func (s *Server) renderCategoryForm(w http.ResponseWriter, r *http.Request, v *view, status int, f categoryForm, isNew bool, errs []string) {
	if isNew {
		v.Title = i18n.T(v.Lang, "admincat.new")
	} else {
		v.Title = f.Name
	}
	data := map[string]any{"Form": f, "New": isNew, "Errors": errs}
	if !isNew {
		data["History"] = s.recentAudit(r.Context(), "category.", f.ID)
	}
	v.Data = data
	s.render(w, r, status, "admin_category.html", v)
}

func (s *Server) handleCategoryNew(w http.ResponseWriter, r *http.Request, v *view) {
	s.renderCategoryForm(w, r, v, http.StatusOK, categoryForm{}, true, nil)
}

func (s *Server) handleCategoryCreate(w http.ResponseWriter, r *http.Request, v *view) {
	s.saveCategory(w, r, v, "")
}

func (s *Server) handleCategoryEdit(w http.ResponseWriter, r *http.Request, v *view) {
	cat, ok := s.conf().Category(r.PathValue("id"))
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "error.nocategory", "")
		return
	}
	if !v.Admin.Can(cat.ID) {
		s.errorPage(w, r, http.StatusForbidden, "error.notyours", "error.notyours.how")
		return
	}
	s.renderCategoryForm(w, r, v, http.StatusOK, formFromCategory(cat), false, nil)
}

func (s *Server) handleCategorySave(w http.ResponseWriter, r *http.Request, v *view) {
	s.saveCategory(w, r, v, r.PathValue("id"))
}

func (s *Server) saveCategory(w http.ResponseWriter, r *http.Request, v *view, id string) {
	if err := r.ParseForm(); err != nil {
		s.errorPage(w, r, http.StatusBadRequest, "error.form", "error.form.detail")
		return
	}
	ctx := r.Context()
	s.editMu.Lock()
	defer s.editMu.Unlock()
	cats, entries, err := s.store.Catalog(ctx)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	isNew := id == ""
	f := readCategoryForm(r)
	var before string
	at := -1
	var errs []string
	if isNew {
		if !v.Admin.Super {
			s.errorPage(w, r, http.StatusForbidden, "error.superonly", "error.superonly.how")
			return
		}
		switch {
		case !idPattern.MatchString(f.ID):
			errs = append(errs, i18n.T(v.Lang, "adminres.badid"))
		case s.hasEntry(cats, f.ID):
			errs = append(errs, i18n.T(v.Lang, "adminres.idtaken", f.ID))
		}
	} else {
		for i, e := range cats {
			if e.ID == id {
				at, before = i, e.Doc
			}
		}
		if at < 0 {
			s.errorPage(w, r, http.StatusNotFound, "error.nocategory", "")
			return
		}
		if !v.Admin.Can(id) {
			s.errorPage(w, r, http.StatusForbidden, "error.notyours", "error.notyours.how")
			return
		}
		f.ID = id
	}
	if f.Name == "" {
		errs = append(errs, i18n.T(v.Lang, "adminres.noname"))
	}
	cat := f.category()
	if !isNew {
		// Hiding and showing has its own button; the form keeps what is set.
		if prev, err := config.ParseCategory(before); err == nil {
			cat.Hidden = prev.Hidden
		}
	}
	after, err := config.MarshalCategory(cat)
	if err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) == 0 {
		trial := docs(cats)
		if isNew {
			trial = append(trial, after)
		} else {
			trial[at] = after
		}
		if _, err := config.Assemble(s.site, trial, docs(entries)); err != nil {
			errs = append(errs, i18n.T(v.Lang, "adminres.invalid", err.Error()))
		}
	}
	if len(errs) > 0 {
		s.renderCategoryForm(w, r, v, http.StatusUnprocessableEntity, f, isNew, errs)
		return
	}
	if after == before {
		http.Redirect(w, r, "/admin/resurser?oforandrad="+url.QueryEscape(f.Name), http.StatusSeeOther)
		return
	}
	action := "category.update"
	if isNew {
		action = "category.create"
	}
	entry := s.audit(r, v, action, f.ID, f.ID)
	entry.Before, entry.After = before, after
	change := store.CatalogChange{Kind: store.KindCategory, ID: f.ID, Doc: after}
	if err := s.store.ApplyCatalog(ctx, []store.CatalogChange{change}, entry); err != nil {
		s.log.Error("save category", "id", f.ID, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	if err := s.reload(ctx); err != nil {
		s.log.Error("reload catalogue", "err", err)
	}
	http.Redirect(w, r, "/admin/resurser?sparat="+url.QueryEscape(f.Name)+"#kat-"+f.ID, http.StatusSeeOther)
}

func (s *Server) handleCategoryDelete(w http.ResponseWriter, r *http.Request, v *view) {
	ctx := r.Context()
	id := r.PathValue("id")
	s.editMu.Lock()
	defer s.editMu.Unlock()
	cfg := s.conf()
	cat, ok := cfg.Category(id)
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "error.nocategory", "")
		return
	}
	for _, res := range cfg.Resources {
		if res.Category == id {
			s.renderError(w, r, http.StatusConflict, i18n.T(v.Lang, "admincat.notempty"),
				i18n.T(v.Lang, "admincat.notempty.how"))
			return
		}
	}
	before, _ := config.MarshalCategory(cat)
	entry := s.audit(r, v, "category.delete", id, id)
	entry.Before = before
	change := store.CatalogChange{Kind: store.KindCategory, ID: id, Delete: true}
	if err := s.store.ApplyCatalog(ctx, []store.CatalogChange{change}, entry); err != nil {
		s.log.Error("delete category", "id", id, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	if err := s.reload(ctx); err != nil {
		s.log.Error("reload catalogue", "err", err)
	}
	http.Redirect(w, r, "/admin/resurser?borttagen="+url.QueryEscape(cat.Name), http.StatusSeeOther)
}

// handleCategoryVisibility hides a category, and everything in it, from the
// site, or shows it again. What is in it keeps its own on/off setting.
func (s *Server) handleCategoryVisibility(w http.ResponseWriter, r *http.Request, v *view) {
	ctx := r.Context()
	id := r.PathValue("id")
	hide := r.FormValue("synlighet") == "dolj"
	s.editMu.Lock()
	defer s.editMu.Unlock()
	cats, entries, err := s.store.Catalog(ctx)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	at := -1
	for i, e := range cats {
		if e.ID == id {
			at = i
		}
	}
	if at < 0 {
		s.errorPage(w, r, http.StatusNotFound, "error.nocategory", "")
		return
	}
	before := cats[at].Doc
	cat, err := config.ParseCategory(before)
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	flash := "visad"
	if hide {
		flash = "dold"
	}
	if cat.Hidden == hide {
		http.Redirect(w, r, "/admin/resurser?"+flash+"="+url.QueryEscape(cat.Name)+"#kategorier", http.StatusSeeOther)
		return
	}
	cat.Hidden = hide
	after, err := config.MarshalCategory(cat)
	if err == nil {
		trial := docs(cats)
		trial[at] = after
		_, err = config.Assemble(s.site, trial, docs(entries))
	}
	if err != nil {
		s.renderError(w, r, http.StatusUnprocessableEntity, i18n.T(v.Lang, "adminres.invalid", err.Error()), "")
		return
	}
	action := "category.show"
	if hide {
		action = "category.hide"
	}
	entry := s.audit(r, v, action, id, id)
	entry.Before, entry.After = before, after
	change := store.CatalogChange{Kind: store.KindCategory, ID: id, Doc: after}
	if err := s.store.ApplyCatalog(ctx, []store.CatalogChange{change}, entry); err != nil {
		s.log.Error("category visibility", "id", id, "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.wentwrong", "error.wentwrong.how")
		return
	}
	if err := s.reload(ctx); err != nil {
		s.log.Error("reload catalogue", "err", err)
	}
	http.Redirect(w, r, "/admin/resurser?"+flash+"="+url.QueryEscape(cat.Name)+"#kategorier", http.StatusSeeOther)
}

func (s *Server) handleCategoryMove(w http.ResponseWriter, r *http.Request, v *view) {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	cats, _, err := s.store.Catalog(r.Context())
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.form.detail")
		return
	}
	id := r.PathValue("id")
	s.swap(w, r, v, store.KindCategory, cats, id, r.FormValue("riktning"), id, "category.move")
}

// recentAudit is the last few changes to one thing, for the foot of its form.
func (s *Server) recentAudit(ctx context.Context, actionPrefix, target string) []store.AuditEntry {
	list, err := s.store.AuditLog(ctx, store.AuditFilter{All: true, Action: actionPrefix, Target: target, Limit: 8})
	if err != nil {
		s.log.Error("read audit log", "err", err)
	}
	return list
}

// formSummary is what each closed section of the resource form says about
// itself, so the form reads as an overview before anything is opened.
func (s *Server) formSummary(lang i18n.Lang, f resourceForm) map[string]string {
	l := string(lang)
	out := map[string]string{}

	cat := f.Category
	if c, ok := s.conf().Category(f.Category); ok {
		cat = strings.TrimSpace(c.Emoji + " " + c.NameFor(l))
	} else if cat == "" {
		cat = i18n.T(lang, "index.other")
	}
	state := i18n.T(lang, "adminres.on")
	switch {
	case !f.Enabled:
		state = i18n.T(lang, "adminres.off")
	case f.Opens != "":
		state = i18n.T(lang, "adminres.opens", f.Opens)
	}
	out["basics"] = cat + " · " + state

	out["texts"] = f.Name
	if f.NameEN != "" {
		out["texts"] += " / " + f.NameEN
	}

	if f.Mode == string(config.ModeDays) {
		out["rules"] = i18n.T(lang, "adminres.sum.days", f.MinDays, f.MaxDays, f.CheckIn, f.CheckOut)
	} else {
		out["rules"] = i18n.T(lang, "adminres.sum.hours", f.OpenFrom, f.OpenTo, f.Durations)
	}

	var who []string
	for _, u := range splitList(f.Caretakers) {
		who = append(who, "@"+u)
	}
	if len(who) == 0 {
		out["caretakers"] = i18n.T(lang, "adminres.sum.nobody")
	} else {
		out["caretakers"] = strings.Join(who, ", ")
		if f.NotifyCaretakers {
			out["caretakers"] += " · " + i18n.T(lang, "adminres.sum.notified")
		}
	}

	out["guide"] = i18n.T(lang, "adminres.sum.noguide")
	if g, err := config.GuideFromMarkdown(f.GuideSV, f.GuideEN); err == nil && g != nil {
		pics := 0
		for _, st := range g.Steps {
			pics += len(st.Images)
		}
		out["guide"] = i18n.T(lang, "adminres.sum.guide", i18n.Count(lang, "step", len(g.Steps)), i18n.Count(lang, "picture", pics))
	}
	return out
}

// categoryRow is one category on the superadmin's list of them: how much is
// in it, and who looks after it.
type categoryRow struct {
	Category  config.Category
	Resources int
	Admins    []string
}

func (s *Server) categoryRows(ctx context.Context) []categoryRow {
	cfg := s.conf()
	admins := map[string][]string{}
	if grants, err := s.store.Grants(ctx); err == nil {
		for _, g := range grants {
			admins[g.Scope] = append(admins[g.Scope], g.Username)
		}
	}
	var out []categoryRow
	for _, cat := range cfg.Categories {
		row := categoryRow{Category: cat, Admins: admins[cat.ID]}
		for _, res := range cfg.Resources {
			if res.Category == cat.ID {
				row.Resources++
			}
		}
		out = append(out, row)
	}
	return out
}
