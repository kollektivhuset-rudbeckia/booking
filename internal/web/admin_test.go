package web

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/i18n"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/store"
)

// The cast: Anna looks after the bikes, Bo the tools, Cecilia both, and Mikael
// everything — the same shape as the house, with the test directory's people.

func (h *harness) grant(username string, scopes ...string) {
	h.Helper()
	entry := store.AuditEntry{At: h.now, Actor: "test", Action: "grants.create", Target: username}
	if err := h.store.SetScopes(context.Background(), username, scopes, entry); err != nil {
		h.Fatalf("grant %s: %v", username, err)
	}
}

func adminHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.grant("anna.andersson", "cyklar")
	h.grant("bo.bengtsson", "verktyg")
	h.grant("cecilia.dahl", "cyklar", "verktyg")
	h.grant("mikael.ostberg", store.ScopeAll)
	return h
}

var linkPattern = regexp.MustCompile(`https://booking\.rudbeckia\.nu(/admin/inlogg/[A-Za-z0-9_-]+)`)

// adminLogin goes the whole way: the house password, the form, the link in
// Mattermost, the button. It returns the cookies of the admin session.
func (h *harness) adminLogin(username string) []*http.Cookie {
	h.Helper()
	member := h.login("husets-losenord")
	before := len(h.chat.messages())
	rec := h.do("POST", "/admin/login", url.Values{"username": {username}}, member)
	if rec.Code != http.StatusOK {
		h.Fatalf("ask for a login link: %d", rec.Code)
	}
	msgs := h.chat.messages()
	if len(msgs) != before+1 {
		h.Fatalf("no login link was sent to %s", username)
	}
	dm := msgs[len(msgs)-1]
	if dm.Username != username {
		h.Fatalf("the login link went to %s, not %s", dm.Username, username)
	}
	m := linkPattern.FindStringSubmatch(dm.Message)
	if m == nil {
		h.Fatalf("no link in the message: %q", dm.Message)
	}
	rec = h.do("POST", m[1], url.Values{}, nil)
	if rec.Code != http.StatusSeeOther {
		h.Fatalf("use the login link: %d", rec.Code)
	}
	return append(member, rec.Result().Cookies()...)
}

func TestTheCatalogueIsImportedFromConfigYAMLOnce(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	cats, res, err := h.store.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) == 0 || len(res) == 0 {
		t.Fatalf("nothing was imported: %d categories, %d resources", len(cats), len(res))
	}
	log, _ := h.store.AuditLog(ctx, store.AuditFilter{All: true, Action: "catalog.import"})
	if len(log) != 1 {
		t.Fatalf("the import should be in the log once, got %d", len(log))
	}
	// A second server on the same database does not import again.
	if err := h.server.loadCatalog(ctx, h.server.conf()); err != nil {
		t.Fatal(err)
	}
	log, _ = h.store.AuditLog(ctx, store.AuditFilter{All: true, Action: "catalog.import"})
	if len(log) != 1 {
		t.Errorf("imported again: %d import entries", len(log))
	}
}

func TestAnAdminLogsInWithALinkFromTheBot(t *testing.T) {
	h := adminHarness(t)
	member := h.login("husets-losenord")
	rec := h.do("POST", "/admin/login", url.Values{"username": {"@Anna.Andersson"}}, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask for a link: %d", rec.Code)
	}
	dm := h.chat.waitForDM(t, 1)
	m := linkPattern.FindStringSubmatch(dm.Message)
	if dm.Username != "anna.andersson" || m == nil {
		t.Fatalf("unexpected message to %s: %q", dm.Username, dm.Message)
	}

	// Opening the link — as a chat's link preview would — logs nobody in.
	for i := 0; i < 2; i++ {
		rec = h.do("GET", m[1], nil, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "@anna.andersson") {
			t.Fatalf("the link page: %d", rec.Code)
		}
	}
	rec = h.do("POST", m[1], url.Values{}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("use the link: %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	// The link opens the house too: only somebody in the chat could have it.
	if got := h.do("GET", "/admin/resurser", nil, cookies); got.Code != http.StatusOK {
		t.Errorf("the admin pages after the link: %d", got.Code)
	}
	// Once only.
	if again := h.do("POST", m[1], url.Values{}, nil); again.Code != http.StatusNotFound {
		t.Errorf("a used link worked again: %d", again.Code)
	}
	log, _ := h.store.AuditLog(context.Background(), store.AuditFilter{All: true, Action: "admin.login"})
	if len(log) != 1 || log[0].Actor != "anna.andersson" {
		t.Errorf("the login is not in the log: %+v", log)
	}
}

func TestSomebodyWhoIsNotAnAdminGetsTheSameAnswerAndNoMessage(t *testing.T) {
	h := adminHarness(t)
	member := h.login("husets-losenord")
	admin := h.do("POST", "/admin/login", url.Values{"username": {"anna.andersson"}}, member)
	other := h.do("POST", "/admin/login", url.Values{"username": {"bo.nobody"}}, member)
	if admin.Code != other.Code {
		t.Errorf("the answers differ: %d and %d", admin.Code, other.Code)
	}
	if n := len(h.chat.messages()); n != 1 {
		t.Errorf("%d messages sent, want only the admin's", n)
	}
}

func TestAnExpiredLinkDoesNotWork(t *testing.T) {
	h := adminHarness(t)
	member := h.login("husets-losenord")
	h.do("POST", "/admin/login", url.Values{"username": {"anna.andersson"}}, member)
	m := linkPattern.FindStringSubmatch(h.chat.waitForDM(t, 1).Message)
	later := h.now.Add(16 * time.Minute)
	h.server.now = func() time.Time { return later }
	if rec := h.do("POST", m[1], url.Values{}, nil); rec.Code != http.StatusNotFound {
		t.Errorf("a link 16 minutes old worked: %d", rec.Code)
	}
}

func TestEachAdminSeesOnlyWhatTheyLookAfter(t *testing.T) {
	h := adminHarness(t)
	cases := []struct {
		who       string
		see, hide []string
	}{
		{"anna.andersson", []string{"Ellastcykeln", "Elcykeln"}, []string{"Bultsaxen", "Gästrum 1", "/admin/behorigheter"}},
		{"bo.bengtsson", []string{"Bultsaxen", "Borrhammaren"}, []string{"Ellastcykeln", "Gästrum 1", "/admin/behorigheter"}},
		{"cecilia.dahl", []string{"Ellastcykeln", "Bultsaxen"}, []string{"Gästrum 1", "/admin/behorigheter"}},
		{"mikael.ostberg", []string{"Ellastcykeln", "Bultsaxen", "Gästrum 1", "/admin/behorigheter"}, nil},
	}
	for _, c := range cases {
		cookies := h.adminLogin(c.who)
		body := h.do("GET", "/admin/resurser", nil, cookies).Body.String()
		for _, want := range c.see {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not see %q", c.who, want)
			}
		}
		for _, not := range c.hide {
			if strings.Contains(body, not) {
				t.Errorf("%s sees %q", c.who, not)
			}
		}
	}
}

func TestACategoryAdminCannotTouchAnotherCategory(t *testing.T) {
	h := adminHarness(t)
	bikes := h.adminLogin("anna.andersson")
	for _, path := range []string{"/admin/resurs/bultsax", "/admin/kategori/verktyg"} {
		if rec := h.do("GET", path, nil, bikes); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s as the bike admin = %d, want 403", path, rec.Code)
		}
	}
	form := url.Values{"name": {"Kapad"}, "category": {"verktyg"}, "mode": {"hours"}}
	if rec := h.do("POST", "/admin/resurs/bultsax", form, bikes); rec.Code != http.StatusForbidden {
		t.Errorf("POST to a tool as the bike admin = %d", rec.Code)
	}
	// Nor move a bike into somebody else's category.
	form = editForm(h, "elcykel")
	form.Set("category", "verktyg")
	if rec := h.do("POST", "/admin/resurs/elcykel", form, bikes); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("moving a bike to the tools = %d", rec.Code)
	}
	for _, path := range []string{"/admin/behorigheter", "/admin/kategori/ny", "/admin/resurser/export.yaml"} {
		if rec := h.do("GET", path, nil, bikes); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s as the bike admin = %d, want 403", path, rec.Code)
		}
	}
	if rec := h.do("POST", "/admin/behorigheter", url.Values{"username": {"anna.andersson"}, "scope": {"*"}}, bikes); rec.Code != http.StatusForbidden {
		t.Errorf("the bike admin made themselves superadmin: %d", rec.Code)
	}
}

// editForm is the resource form as the page fills it in.
func editForm(h *harness, id string) url.Values {
	res, ok := h.server.conf().Resource(id)
	if !ok {
		h.Fatalf("no resource %s", id)
	}
	f := formFromResource(res)
	v := url.Values{
		"category": {f.Category}, "name": {f.Name}, "name_en": {f.NameEN}, "emoji": {f.Emoji},
		"description": {f.Description}, "description_en": {f.DescriptionEN},
		"location": {f.Location}, "location_en": {f.LocationEN},
		"instructions": {f.Instructions}, "instructions_en": {f.InstructionsEN},
		"info_url": {f.InfoURL}, "opens": {f.Opens}, "mode": {f.Mode}, "durations": {f.Durations},
		"min_duration_minutes": {f.MinDurationMinutes}, "max_duration_minutes": {f.MaxDurationMinutes},
		"slot_step_minutes": {f.SlotStepMinutes}, "open_from": {f.OpenFrom}, "open_to": {f.OpenTo},
		"min_days": {f.MinDays}, "max_days": {f.MaxDays}, "check_in": {f.CheckIn}, "check_out": {f.CheckOut},
		"buffer_minutes": {f.BufferMinutes}, "max_advance_days": {f.MaxAdvanceDays},
		"min_notice_minutes": {f.MinNoticeMinutes}, "max_active_per_user": {f.MaxActivePerUser},
		"max_hours_per_week_per_user": {f.MaxHoursPerWeekPerUser}, "caretakers": {f.Caretakers},
		"guide": {f.GuideSV}, "guide_en": {f.GuideEN},
	}
	if f.Enabled {
		v.Set("enabled", "1")
	}
	if f.CustomDuration {
		v.Set("custom_duration", "1")
	}
	if f.NotifyCaretakers {
		v.Set("notify_caretakers", "1")
	}
	return v
}

func TestSavingTheFormUnchangedChangesNothing(t *testing.T) {
	h := adminHarness(t)
	admin := h.adminLogin("mikael.ostberg")
	for _, res := range h.server.conf().Resources {
		rec := h.do("POST", "/admin/resurs/"+res.ID, editForm(h, res.ID), admin)
		if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "oforandrad") {
			t.Errorf("%s saved unchanged: %d %s %s", res.ID, rec.Code, rec.Header().Get("Location"), rec.Body.String())
		}
	}
	log, _ := h.store.AuditLog(context.Background(), store.AuditFilter{All: true, Action: "resource."})
	if len(log) != 0 {
		t.Errorf("an unchanged save wrote %d log entries", len(log))
	}
}

func TestAChangeIsLiveAtOnceAndLoggedWithWhatChanged(t *testing.T) {
	h := adminHarness(t)
	bikes := h.adminLogin("anna.andersson")
	form := editForm(h, "elcykel")
	form.Set("name", "Snabbcykeln")
	form.Set("open_to", "20:00")
	rec := h.do("POST", "/admin/resurs/elcykel", form, bikes)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}

	// The house sees it on the next page, without a restart.
	member := h.login("husets-losenord")
	if body := h.do("GET", "/", nil, member).Body.String(); !strings.Contains(body, "Snabbcykeln") {
		t.Error("the new name is not on the start page")
	}
	if res, _ := h.server.conf().Resource("elcykel"); res.Rules.OpenTo != "20:00" {
		t.Errorf("open_to = %s", res.Rules.OpenTo)
	}

	log, _ := h.store.AuditLog(context.Background(), store.AuditFilter{All: true, Action: "resource.update"})
	if len(log) != 1 {
		t.Fatalf("%d entries, want 1", len(log))
	}
	e := log[0]
	if e.Actor != "anna.andersson" || e.Target != "elcykel" || !strings.Contains(e.Before, "Elcykeln") || !strings.Contains(e.After, "Snabbcykeln") {
		t.Errorf("entry: %+v", e)
	}

	// The diff: the bike admin and the admin of both read it, the tool
	// admin is told there is no such entry.
	path := "/admin/logg/" + itoa(e.ID)
	for who, want := range map[string]int{"anna.andersson": 200, "cecilia.dahl": 200, "mikael.ostberg": 200, "bo.bengtsson": 404} {
		rec := h.do("GET", path, nil, h.adminLogin(who))
		if rec.Code != want {
			t.Errorf("%s reading the entry = %d, want %d", who, rec.Code, want)
		}
		if want == 200 && (!strings.Contains(rec.Body.String(), "+ name: Snabbcykeln") || !strings.Contains(rec.Body.String(), "- name: Elcykeln")) {
			t.Errorf("%s does not see the diff", who)
		}
	}
	// And the list: the tool admin does not see the bike change.
	if body := h.do("GET", "/admin/logg", nil, h.adminLogin("bo.bengtsson")).Body.String(); strings.Contains(body, "elcykel") {
		t.Error("the tool admin sees the bike change in the log")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestRulesThatDoNotAddUpAreRefusedAndNothingIsWritten(t *testing.T) {
	h := adminHarness(t)
	bikes := h.adminLogin("anna.andersson")
	form := editForm(h, "elcykel")
	form.Set("open_from", "22:00")
	form.Set("open_to", "06:00")
	form.Set("name", "Ska inte sparas")
	rec := h.do("POST", "/admin/resurs/elcykel", form, bikes)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("save = %d, want 422", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "open_to") {
		t.Error("the page does not say what is wrong")
	}
	// The form keeps what was typed.
	if !strings.Contains(rec.Body.String(), "Ska inte sparas") {
		t.Error("the form lost what was typed")
	}
	if res, _ := h.server.conf().Resource("elcykel"); res.Name != "Elcykeln" {
		t.Errorf("the refused change went live: %s", res.Name)
	}
	form = editForm(h, "elcykel")
	form.Set("max_active_per_user", "många")
	if rec := h.do("POST", "/admin/resurs/elcykel", form, bikes); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a word for a number = %d", rec.Code)
	}
	form = editForm(h, "borrhammare")
	form.Set("guide", "steps:\n  - title: X\n    images:\n      - {file: guides/finns-inte.jpg}\n")
	if rec := h.do("POST", "/admin/resurs/borrhammare", form, h.adminLogin("bo.bengtsson")); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a guide with a missing picture = %d", rec.Code)
	}
}

func TestANewResourceStartsHiddenAndCanBeTurnedOn(t *testing.T) {
	h := adminHarness(t)
	tools := h.adminLogin("bo.bengtsson")
	if rec := h.do("GET", "/admin/resurs/ny?kategori=verktyg", nil, tools); rec.Code != http.StatusOK {
		t.Fatalf("the new form: %d", rec.Code)
	}
	form := url.Values{"id": {"stege"}, "category": {"verktyg"}, "name": {"Stegen"}, "mode": {"hours"},
		"durations": {"1 2"}, "open_from": {"08:00"}, "open_to": {"20:00"}, "caretakers": {"bo.bengtsson"}}
	rec := h.do("POST", "/admin/resurs/ny", form, tools)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	member := h.login("husets-losenord")
	if rec := h.do("GET", "/resurs/stege", nil, member); rec.Code != http.StatusNotFound {
		t.Errorf("a new resource left unticked is bookable: %d", rec.Code)
	}
	form.Set("enabled", "1")
	form.Del("id")
	if rec := h.do("POST", "/admin/resurs/stege", form, tools); rec.Code != http.StatusSeeOther {
		t.Fatalf("turn on: %d", rec.Code)
	}
	if rec := h.do("GET", "/resurs/stege", nil, member); rec.Code != http.StatusOK {
		t.Errorf("the ladder is not bookable once on: %d", rec.Code)
	}
	// The same id twice is refused.
	form.Set("id", "stege")
	if rec := h.do("POST", "/admin/resurs/ny", form, tools); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a taken id = %d", rec.Code)
	}
}

func TestAResourceWithBookingsIsTurnedOffNotRemoved(t *testing.T) {
	h := adminHarness(t)
	h.book("anna.andersson", "elcykel", h.at(1, 10, 0), time.Hour)
	bikes := h.adminLogin("anna.andersson")
	if rec := h.do("POST", "/admin/resurs/elcykel/ta-bort", url.Values{}, bikes); rec.Code != http.StatusConflict {
		t.Errorf("removing a booked bike = %d, want 409", rec.Code)
	}
	if rec := h.do("POST", "/admin/resurs/tvattstugan/ta-bort", url.Values{}, bikes); rec.Code != http.StatusSeeOther {
		t.Errorf("removing an unbooked one = %d", rec.Code)
	}
	if _, ok := h.server.conf().Resource("tvattstugan"); ok {
		t.Error("it is still there")
	}
}

func TestOnlyTheRightAdminCancelsABookingAndItIsLogged(t *testing.T) {
	h := adminHarness(t)
	b := h.book("anna.andersson", "elcykel", h.at(1, 10, 0), time.Hour)
	if rec := h.do("POST", "/admin/avboka/"+b.ID, url.Values{}, h.adminLogin("bo.bengtsson")); rec.Code != http.StatusForbidden {
		t.Errorf("the tool admin cancelling a bike = %d", rec.Code)
	}
	if rec := h.do("POST", "/admin/avboka/"+b.ID, url.Values{}, h.adminLogin("cecilia.dahl")); rec.Code != http.StatusSeeOther {
		t.Errorf("the admin of both cancelling a bike = %d", rec.Code)
	}
	log, _ := h.store.AuditLog(context.Background(), store.AuditFilter{All: true, Action: "booking.cancel"})
	if len(log) != 1 || log[0].Actor != "cecilia.dahl" || log[0].Target != b.ID {
		t.Errorf("log: %+v", log)
	}
	// And the bookings page only lists what is theirs.
	body := h.do("GET", "/admin?period=all", nil, h.adminLogin("bo.bengtsson")).Body.String()
	if strings.Contains(body, b.ID) {
		t.Error("the tool admin sees the bike booking")
	}
}

func TestASuperadminDecidesWhoMayDoWhat(t *testing.T) {
	h := adminHarness(t)
	super := h.adminLogin("mikael.ostberg")

	// Give Bo the bikes as well.
	rec := h.do("POST", "/admin/behorigheter", url.Values{"username": {"bo.bengtsson"}, "scope": {"verktyg", "cyklar"}}, super)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save: %d", rec.Code)
	}
	if rec := h.do("GET", "/admin/resurs/elcykel", nil, h.adminLogin("bo.bengtsson")); rec.Code != http.StatusOK {
		t.Errorf("Bo cannot edit the bike he was given: %d", rec.Code)
	}
	// Take Anna's away: her next click is refused.
	anna := h.adminLogin("anna.andersson")
	h.do("POST", "/admin/behorigheter", url.Values{"username": {"anna.andersson"}}, super)
	if rec := h.do("GET", "/admin/resurser", nil, anna); rec.Code != http.StatusSeeOther {
		t.Errorf("Anna still gets in after losing her grant: %d", rec.Code)
	}
	// A superadmin cannot drop their own superadmin.
	rec = h.do("POST", "/admin/behorigheter", url.Values{"username": {"mikael.ostberg"}, "scope": {"cyklar"}}, super)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("dropping your own superadmin = %d", rec.Code)
	}
	// Somebody who is not in Mattermost cannot be made an admin.
	rec = h.do("POST", "/admin/behorigheter", url.Values{"ny": {"1"}, "username": {"finns.inte"}, "scope": {"cyklar"}}, super)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an unknown account = %d", rec.Code)
	}
	// The bike admins see in their log that Bo was given the bikes.
	log, _ := h.store.AuditLog(context.Background(), store.AuditFilter{Scopes: []string{"cyklar"}, Action: "grants."})
	var targets []string
	for _, e := range log {
		targets = append(targets, e.Target)
	}
	if got := strings.Join(targets, ","); !strings.Contains(got, "bo.bengtsson") || !strings.Contains(got, "anna.andersson") {
		t.Errorf("the bike log has grants for %s", got)
	}
}

func TestTheAdminPasswordStillWorksAsABreakGlassSuperadmin(t *testing.T) {
	h := adminHarness(t)
	admin := h.login("admin-losenord")
	if rec := h.do("GET", "/admin/behorigheter", nil, admin); rec.Code != http.StatusOK {
		t.Fatalf("the admin password: %d", rec.Code)
	}
	form := editForm(h, "elcykel")
	form.Set("name", "Lösenordscykeln")
	h.do("POST", "/admin/resurs/elcykel", form, admin)
	log, _ := h.store.AuditLog(context.Background(), store.AuditFilter{All: true, Action: "resource.update"})
	if len(log) != 1 || log[0].Actor != passwordActor {
		t.Errorf("the change is not logged as made with the password: %+v", log)
	}
}

func TestTheExportIsAConfigFileThatLoadsAgain(t *testing.T) {
	h := adminHarness(t)
	rec := h.do("GET", "/admin/resurser/export.yaml", nil, h.adminLogin("mikael.ostberg"))
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "resources:") || !strings.Contains(body, "id: ellastcykel") {
		t.Errorf("export: %s", body[:min(len(body), 400)])
	}
}

func TestLineDiffKeepsWhatIsTheSame(t *testing.T) {
	got := lineDiff("a\nb\nc\n", "a\nx\nc\n")
	want := []diffLine{{"same", "a"}, {"del", "b"}, {"add", "x"}, {"same", "c"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestNumbersAreReadTheWayPeopleTypeThem(t *testing.T) {
	for in, want := range map[string]string{
		"0.5 1 2":     "0.5|1|2",
		"0,5 1 2":     "0,5|1|2",
		"0,5; 1; 2":   "0,5|1|2",
		"0.5, 1, 2":   "0.5|1|2",
		"0.5,1,2":     "0.5|1|2",
		"1,5, 3, 4,5": "1,5|3|4,5",
	} {
		if got := strings.Join(splitNumbers(in), "|"); got != want {
			t.Errorf("splitNumbers(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestEveryAuditActionHasWords(t *testing.T) {
	for _, a := range auditActions {
		if got := auditWords("sv", "audit.action."+a, ""); got == "" {
			t.Errorf("%s has no words", a)
		}
	}
}

func TestTheDiffFoldsWhatDidNotChange(t *testing.T) {
	var before, after []string
	for i := 0; i < 20; i++ {
		before = append(before, itoa(int64(i)))
		after = append(after, itoa(int64(i)))
	}
	after[10] = "ten"
	got := folded(lineDiff(strings.Join(before, "\n"), strings.Join(after, "\n")), 3)
	// ⋯, 7..9, -10, +ten, 11..13, ⋯
	if len(got) != 10 || got[0].Kind != "gap" || got[9].Kind != "gap" || got[0].Text != "⋯ 7" {
		t.Errorf("folded = %+v", got)
	}
}

// The placeholders are handed to the text-pair template as keys, out of reach
// of the phrase test's pattern; this catches them instead.
func TestEveryPlaceholderKeyExists(t *testing.T) {
	ph := regexp.MustCompile(`"(?:Ph|PhEN|Label)"\s+"([a-z0-9._]+)"`)
	for path, src := range templateSources(t) {
		for _, m := range ph.FindAllStringSubmatch(src, -1) {
			if !i18n.Has(m[1]) {
				t.Errorf("%s: placeholder %s is missing from the catalogue", path, m[1])
			}
		}
	}
}

// upload sends a file the way the page's script does.
func (h *harness) upload(name string, data []byte, cookies []*http.Cookie) *httptest.ResponseRecorder {
	h.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	req := httptest.NewRequest("POST", "/admin/bilder", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func tinyPNG(t *testing.T) []byte {
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAPictureDroppedOnTheGuideEndsUpInIt(t *testing.T) {
	h := adminHarness(t)
	bikes := h.adminLogin("anna.andersson")

	rec := h.upload("Batteriet_laddas.png", tinyPNG(t), bikes)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var got uploadReply
	json.Unmarshal(rec.Body.Bytes(), &got)
	if !strings.HasPrefix(got.Path, "uploads/") || got.Markdown != "![Batteriet laddas]("+got.Path+")" {
		t.Fatalf("reply: %+v", got)
	}

	form := editForm(h, "elcykel")
	form.Set("guide", "## Ladda\n- Sätt i **laddaren**.\n> Röd lampa = laddar.\n"+got.Markdown)
	form.Set("guide_en", "## Charge\n- Plug in the charger.\n![The charger](x)")
	if rec := h.do("POST", "/admin/resurs/elcykel", form, bikes); rec.Code != http.StatusSeeOther {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	member := h.login("husets-losenord")
	page := h.do("GET", "/guider/elcykel", nil, member).Body.String()
	for _, want := range []string{"/bilder/" + strings.TrimPrefix(got.Path, "uploads/"), "<strong>laddaren</strong>", "Röd lampa"} {
		if !strings.Contains(page, want) {
			t.Errorf("the guide page is missing %q", want)
		}
	}
	pic := h.do("GET", got.URL, nil, member)
	if pic.Code != http.StatusOK || pic.Header().Get("Content-Type") != "image/png" {
		t.Errorf("the picture: %d %s", pic.Code, pic.Header().Get("Content-Type"))
	}
	if rec := h.do("GET", got.URL, nil, nil); rec.Code != http.StatusSeeOther {
		t.Errorf("the picture without the house password: %d", rec.Code)
	}
	// A picture that was never uploaded is refused when the guide is saved.
	form.Set("guide", "## Ladda\n![x](uploads/finnsinte.png)")
	if rec := h.do("POST", "/admin/resurs/elcykel", form, bikes); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a missing upload = %d", rec.Code)
	}
}

func TestOnlyPicturesFromAdminsAreTaken(t *testing.T) {
	h := adminHarness(t)
	if rec := h.upload("x.png", tinyPNG(t), h.login("husets-losenord")); rec.Code != http.StatusSeeOther {
		t.Errorf("a member uploading = %d", rec.Code)
	}
	rec := h.upload("evil.png", []byte("<script>alert(1)</script>"), h.adminLogin("anna.andersson"))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a script called .png = %d", rec.Code)
	}
}

func TestTheFormSaysWhatIsInEachClosedSection(t *testing.T) {
	h := adminHarness(t)
	body := h.do("GET", "/admin/resurs/borrhammare", nil, h.adminLogin("bo.bengtsson")).Body.String()
	for _, want := range []string{"per timme · 08:00–20:00", "@mikael.ostberg", "2 steg · 1 bild", `placeholder="`} {
		if !strings.Contains(body, want) {
			t.Errorf("the form is missing %q", want)
		}
	}
	if strings.Contains(body, `class="panel fold" open`) {
		t.Error("an existing resource opens with its sections open")
	}
}

func TestASuperadminHidesACategoryAndShowsItAgain(t *testing.T) {
	h := adminHarness(t)
	super := h.adminLogin("mikael.ostberg")
	member := h.login("husets-losenord")
	hide := url.Values{"synlighet": {"dolj"}}
	show := url.Values{"synlighet": {"visa"}}

	// A category admin may not hide even their own category.
	tools := h.adminLogin("bo.bengtsson")
	if rec := h.do("POST", "/admin/kategori/verktyg/synlighet", hide, tools); rec.Code != http.StatusForbidden {
		t.Errorf("the tools admin hid the tools: %d, want 403", rec.Code)
	}

	if rec := h.do("POST", "/admin/kategori/verktyg/synlighet", hide, super); rec.Code != http.StatusSeeOther {
		t.Fatalf("hide: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/kategori/verktyg", "/resurs/bultsax"} {
		if rec := h.do("GET", path, nil, member); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s with the tools hidden = %d, want 404", path, rec.Code)
		}
	}
	if body := h.do("GET", "/", nil, member).Body.String(); strings.Contains(body, "/resurs/bultsax") {
		t.Error("the start page still offers the bolt cutter")
	}
	if rec := h.do("POST", "/resurs/bultsax/boka", url.Values{}, member); rec.Code != http.StatusNotFound {
		t.Errorf("booking in a hidden category = %d, want 404", rec.Code)
	}
	// The admin still sees it all, marked hidden, and it keeps its own setting.
	if body := h.do("GET", "/admin/resurser", nil, tools).Body.String(); !strings.Contains(body, "/admin/resurs/bultsax") {
		t.Error("the tools admin lost sight of the bolt cutter")
	}
	if res, _ := h.server.conf().Resource("bultsax"); !res.On() || res.Active() {
		t.Errorf("bultsax on=%v active=%v, want on but not active", res.On(), res.Active())
	}
	// Editing the category's texts does not show it again.
	form := url.Values{"name": {"Verktygen"}}
	if rec := h.do("POST", "/admin/kategori/verktyg", form, tools); rec.Code != http.StatusSeeOther {
		t.Fatalf("edit the hidden category: %d %s", rec.Code, rec.Body.String())
	}
	if cat, _ := h.server.conf().Category("verktyg"); !cat.Hidden || cat.Name != "Verktygen" {
		t.Errorf("after editing: hidden=%v name=%q", cat.Hidden, cat.Name)
	}

	if rec := h.do("POST", "/admin/kategori/verktyg/synlighet", show, super); rec.Code != http.StatusSeeOther {
		t.Fatalf("show: %d", rec.Code)
	}
	if rec := h.do("GET", "/resurs/bultsax", nil, member); rec.Code != http.StatusOK {
		t.Errorf("the bolt cutter did not come back: %d", rec.Code)
	}
	// A resource that was off before stays off when its category comes back.
	if rec := h.do("POST", "/admin/kategori/cyklar/synlighet", hide, super); rec.Code != http.StatusSeeOther {
		t.Fatal("hide the bikes")
	}
	h.do("POST", "/admin/kategori/cyklar/synlighet", show, super)
	if res, _ := h.server.conf().Resource("avstangd"); res.Active() {
		t.Error("the turned-off bike came back on with its category")
	}

	list, err := h.store.AuditLog(context.Background(), store.AuditFilter{All: true, Action: "category.", Target: "verktyg"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range list {
		got = append(got, e.Action)
	}
	if want := "category.show category.update category.hide"; strings.Join(got, " ") != want {
		t.Errorf("audit = %v, want %s", got, want)
	}
}

func TestOnlyAnEmptyCategoryCanBeRemoved(t *testing.T) {
	h := adminHarness(t)
	super := h.adminLogin("mikael.ostberg")
	if rec := h.do("POST", "/admin/kategori/verktyg/ta-bort", url.Values{}, super); rec.Code != http.StatusConflict {
		t.Errorf("removing the tools with tools in it = %d, want 409", rec.Code)
	}
	// Hidden is not empty.
	h.do("POST", "/admin/kategori/verktyg/synlighet", url.Values{"synlighet": {"dolj"}}, super)
	if rec := h.do("POST", "/admin/kategori/verktyg/ta-bort", url.Values{}, super); rec.Code != http.StatusConflict {
		t.Errorf("removing the hidden tools = %d, want 409", rec.Code)
	}
	body := h.do("GET", "/admin/resurser", nil, super).Body.String()
	if strings.Contains(body, `/admin/kategori/verktyg/ta-bort`) {
		t.Error("the page offers to remove a category with things in it")
	}
	if rec := h.do("POST", "/admin/kategori/ny", url.Values{"id": {"tradgard"}, "name": {"Trädgård"}}, super); rec.Code != http.StatusSeeOther {
		t.Fatalf("new category: %d %s", rec.Code, rec.Body.String())
	}
	body = h.do("GET", "/admin/resurser", nil, super).Body.String()
	if !strings.Contains(body, `/admin/kategori/tradgard/ta-bort`) {
		t.Error("an empty category has no remove button")
	}
	if rec := h.do("POST", "/admin/kategori/tradgard/ta-bort", url.Values{}, super); rec.Code != http.StatusSeeOther {
		t.Errorf("removing the empty one = %d", rec.Code)
	}
	if _, ok := h.server.conf().Category("tradgard"); ok {
		t.Error("it is still there")
	}
}

func TestACategoryAdminHidesAndShowsTheirOwnThings(t *testing.T) {
	h := adminHarness(t)
	tools := h.adminLogin("bo.bengtsson")
	member := h.login("husets-losenord")
	hide := url.Values{"synlighet": {"dolj"}}
	show := url.Values{"synlighet": {"visa"}}

	if rec := h.do("POST", "/admin/resurs/elcykel/synlighet", hide, tools); rec.Code != http.StatusForbidden {
		t.Errorf("the tools admin hid a bike: %d, want 403", rec.Code)
	}
	if rec := h.do("POST", "/admin/resurs/bultsax/synlighet", hide, tools); rec.Code != http.StatusSeeOther {
		t.Fatalf("hide: %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do("GET", "/resurs/bultsax", nil, member); rec.Code != http.StatusNotFound {
		t.Errorf("the hidden bolt cutter = %d, want 404", rec.Code)
	}
	if rec := h.do("GET", "/resurs/borrhammare", nil, member); rec.Code != http.StatusOK {
		t.Errorf("its neighbour went too: %d", rec.Code)
	}
	body := h.do("GET", "/admin/resurser", nil, tools).Body.String()
	if !strings.Contains(body, `action="/admin/resurs/bultsax/synlighet"`) || !strings.Contains(body, `value="visa"`) {
		t.Error("the list offers no way to show it again")
	}
	if rec := h.do("POST", "/admin/resurs/bultsax/synlighet", show, tools); rec.Code != http.StatusSeeOther {
		t.Fatalf("show: %d", rec.Code)
	}
	if rec := h.do("GET", "/resurs/bultsax", nil, member); rec.Code != http.StatusOK {
		t.Errorf("the bolt cutter did not come back: %d", rec.Code)
	}
	// Showing what already shows writes nothing.
	h.do("POST", "/admin/resurs/bultsax/synlighet", show, tools)

	list, err := h.store.AuditLog(context.Background(), store.AuditFilter{Scopes: []string{"verktyg"}, Action: "resource.", Target: "bultsax"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range list {
		got = append(got, e.Actor+":"+e.Action)
	}
	if want := "bo.bengtsson:resource.show bo.bengtsson:resource.hide"; strings.Join(got, " ") != want {
		t.Errorf("audit = %v, want %s", got, want)
	}
}
