package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// calendarHarness books a bike for Anna, a bike for Bo and three nights in a
// guest room for Bo, all in the week after the harness's Monday 4 May 2026.
func calendarHarness(t *testing.T) (*harness, []*http.Cookie) {
	t.Helper()
	h := newHarness(t)
	member := h.login("husets-losenord")
	book := func(resource string, form url.Values) {
		t.Helper()
		if rec := h.do("POST", "/resurs/"+resource+"/boka", form, member); rec.Code != http.StatusSeeOther {
			t.Fatalf("booking %s = %d. Body:\n%s", resource, rec.Code, rec.Body.String())
		}
	}
	book("ellastcykel", url.Values{"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"anna.andersson"}})
	book("elcykel", url.Values{"datum": {h.date(2)}, "start": {"14:00"}, "langd": {"1"}, "medlem": {"bo.bengtsson"}})
	book("gastrum-1", url.Values{"fran": {h.date(3)}, "till": {h.date(6)}, "medlem": {"bo.bengtsson"}})
	return h, member
}

func TestTheCalendarShowsWhoBookedWhat(t *testing.T) {
	h, member := calendarHarness(t)

	if rec := h.do("GET", "/kalender", nil, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("the calendar without a session = %d, want a redirect to /login", rec.Code)
	}
	rec := h.do("GET", "/kalender", nil, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("calendar = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Maj 2026", "Ellastcykeln", "Anna Andersson", "Elcykeln", "Bo Bengtsson",
		"Gästrum 1", "10:00", "3 bokningar", `href="/kalender"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the month is missing %q", want)
		}
	}
	// Three nights touch four days, and each day shows its piece.
	if n := strings.Count(body, `<span class="bigcal-what">Gästrum 1</span>`); n != 4 {
		t.Errorf("the guest room stay is drawn on %d days, want 4", n)
	}
	// Everything is drawn by the site itself: nothing from anybody else.
	// (The page may name Google as somewhere to subscribe from; what it must
	// not do is load anything from there.)
	for _, foreign := range []string{"<iframe", `src="http`, `src="//`, "calendar.google.com", "googleapis"} {
		if strings.Contains(strings.ToLower(body), foreign) {
			t.Errorf("the calendar page loads something foreign: %q", foreign)
		}
	}

	week := h.do("GET", "/kalender?vy=vecka", nil, member).Body.String()
	for _, want := range []string{"4 maj – 10 maj 2026", "10:00–12:00", "14:00–15:00"} {
		if !strings.Contains(week, want) {
			t.Errorf("the week is missing %q", want)
		}
	}
	if next := h.do("GET", "/kalender?datum=2026-06-01", nil, member).Body.String(); !strings.Contains(next, "Juni 2026") ||
		strings.Contains(next, "Anna Andersson") {
		t.Error("June should be shown, and be empty of May's bookings")
	}
}

func TestTheCalendarFiltersOnTypeAndBooker(t *testing.T) {
	h, member := calendarHarness(t)
	events := func(query string) string {
		body := h.do("GET", "/kalender?"+query, nil, member).Body.String()
		// Only the grid: the filters name every resource and booker too.
		from, to := strings.Index(body, `class="bigcal-grid"`), strings.Index(body, `class="bigcal-legend"`)
		if from < 0 || to < from {
			t.Fatalf("no calendar grid for %q", query)
		}
		return body[from:to]
	}

	bikes := events("typ=k-cyklar")
	if !strings.Contains(bikes, "Ellastcykeln") || !strings.Contains(bikes, "Elcykeln") || strings.Contains(bikes, "Gästrum 1") {
		t.Error("the category filter should show both bikes and no guest room")
	}
	one := events("typ=r-elcykel")
	if !strings.Contains(one, "Elcykeln") || strings.Contains(one, "Ellastcykeln") || strings.Contains(one, "Gästrum 1") {
		t.Error("the resource filter should show that resource alone")
	}
	bo := events("vem=bo.bengtsson")
	if !strings.Contains(bo, "Elcykeln") || !strings.Contains(bo, "Gästrum 1") || strings.Contains(bo, "Anna Andersson") {
		t.Error("the booker filter should show Bo's bookings alone")
	}
	both := events("typ=k-gastrum&vem=bo.bengtsson")
	if !strings.Contains(both, "Gästrum 1") || strings.Contains(both, "Elcykeln") {
		t.Error("the two filters should combine")
	}
	if none := events("typ=k-gastrum&vem=anna.andersson"); strings.Contains(none, "bigcal-event") {
		t.Error("Anna has no guest room booked, so nothing should be drawn")
	}

	// The filters offer what is there, and remember the choice.
	body := h.do("GET", "/kalender?vem=bo.bengtsson", nil, member).Body.String()
	for _, want := range []string{`<option value="bo.bengtsson" selected>Bo Bengtsson</option>`,
		`<option value="anna.andersson" >Anna Andersson</option>`, `name="typ" value="k-cyklar" >`, `name="typ" value="r-gastrum-1" >`,
		"Rensa filter", "2 bokningar"} {
		if !strings.Contains(body, want) {
			t.Errorf("the filtered page is missing %q", want)
		}
	}
}

func TestTheCalendarShowsSeveralTypesAtOnce(t *testing.T) {
	h, member := calendarHarness(t)
	page := func(query string) (body, grid string) {
		t.Helper()
		body = h.do("GET", "/kalender?"+query, nil, member).Body.String()
		from, to := strings.Index(body, `class="bigcal-grid"`), strings.Index(body, `class="bigcal-legend"`)
		if from < 0 || to < from {
			t.Fatalf("no calendar grid for %q", query)
		}
		return body, body[from:to]
	}

	// Two resources from different categories ticked: both, and nothing else.
	body, grid := page("typ=r-gastrum-1&typ=r-elcykel")
	if !strings.Contains(grid, "Gästrum 1") || !strings.Contains(grid, "Elcykeln") || strings.Contains(grid, "Ellastcykeln") {
		t.Error("a ticked guest room and a ticked bike should show those two and nothing else")
	}
	for _, want := range []string{`name="typ" value="r-gastrum-1" checked>`, `name="typ" value="r-elcykel" checked>`,
		`name="typ" value="r-ellastcykel" >`, "Elcykeln, Gästrum 1", "2 bokningar", "Rensa filter"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page with two things ticked is missing %q", want)
		}
	}
	if body, _ := page("typ=r-gastrum-1&typ=r-elcykel&typ=r-ellastcykel"); !strings.Contains(body, "3 valda") {
		t.Error("three ticked things should be summed up rather than listed")
	}

	// A category and a resource from another one combine.
	if _, grid := page("typ=k-gastrum&typ=r-elcykel"); !strings.Contains(grid, "Gästrum 1") ||
		!strings.Contains(grid, "Elcykeln") || strings.Contains(grid, "Ellastcykeln") {
		t.Error("a ticked category and a ticked bike should show the rooms and that bike")
	}
	// Ticking the same thing twice, or nothing, changes nothing.
	if _, grid := page("typ=r-elcykel&typ=r-elcykel&typ="); !strings.Contains(grid, "Elcykeln") ||
		strings.Contains(grid, "Gästrum 1") {
		t.Error("a repeated or empty filter should be read once and ignored")
	}

	// The colour key adds and removes one resource at a time.
	body, _ = page("typ=r-gastrum-1")
	if !strings.Contains(body, `typ=r-gastrum-1&amp;typ=r-elcykel"`) {
		t.Error("the key for a bike should add it to the ticked guest room")
	}
	if !strings.Contains(body, `href="/kalender?datum=`+h.date(0)+`"`) && !strings.Contains(body, `href="/kalender"`) {
		t.Error("the key for the only ticked room should switch it off")
	}
	body, _ = page("typ=k-cyklar")
	if !strings.Contains(body, `typ=r-ellastcykel&amp;typ=r-tvattstugan"`) {
		t.Error("switching one bike off a ticked category should keep the others in it")
	}

	// A click on a day books among what is shown.
	day := h.date(1)
	rec := h.do("GET", "/kalender/ny?datum="+day+"&typ=r-gastrum-1&typ=r-elcykel", nil, member)
	if got := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(got, "Gästrum 1") ||
		!strings.Contains(got, "Elcykeln") || strings.Contains(got, "Ellastcykeln") {
		t.Errorf("booking with two things ticked = %d, should ask which of the two", rec.Code)
	}
}

func TestTheCalendarKeepsUnopenedRoomsToTheTestLogin(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")
	tester := h.login("test-losenord")
	h.do("POST", "/resurs/takrum/boka", url.Values{
		"datum": {h.date(1)}, "start": {"18:00"}, "langd": {"2"}, "medlem": {"bo.bengtsson"},
	}, tester)

	if body := h.do("GET", "/kalender", nil, member).Body.String(); strings.Contains(body, "Takrummet") ||
		strings.Contains(body, "Bo Bengtsson") {
		t.Error("the member's calendar shows a room that has not opened")
	}
	if body := h.do("GET", "/kalender", nil, tester).Body.String(); !strings.Contains(body, "Takrummet") ||
		!strings.Contains(body, "Bo Bengtsson") {
		t.Error("the tester's calendar should show the room and its booking")
	}
}

func TestAClickOnADayStartsABooking(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")
	day := h.date(2)

	// Every day from today on is a link to a new booking; days gone are not.
	body := h.do("GET", "/kalender", nil, member).Body.String()
	if !strings.Contains(body, `href="/kalender/ny?datum=`+day+`"`) {
		t.Error("a coming day should link to a new booking")
	}
	if strings.Contains(body, `href="/kalender/ny?datum=`+h.date(-1)+`"`) {
		t.Error("yesterday should not offer a booking")
	}
	// With several things to choose between the page carries the chooser.
	if !strings.Contains(body, `id="cal-new"`) || !strings.Contains(body, `data-pick="r-elcykel"`) {
		t.Error("the unfiltered calendar should carry the chooser")
	}

	// No filter: ask what to book, among everything open to a member.
	rec := h.do("GET", "/kalender/ny?datum="+day, nil, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("chooser = %d", rec.Code)
	}
	page := rec.Body.String()
	for _, want := range []string{"Ny bokning", "Ellastcykeln", "Elcykeln", "Gästrum 1",
		`href="/kalender/ny?datum=` + day + `&amp;typ=r-elcykel"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the chooser is missing %q", want)
		}
	}
	for _, hidden := range []string{"Avstängd cykel", "Takrummet"} {
		if strings.Contains(page, hidden) {
			t.Errorf("the chooser offers %q", hidden)
		}
	}

	// Filtered on one resource: straight to its booking page on that day.
	rec = h.do("GET", "/kalender/ny?datum="+day+"&typ=r-elcykel", nil, member)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/resurs/elcykel?datum="+day {
		t.Errorf("a bike filter led to %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := h.do("GET", rec.Header().Get("Location"), nil, member); page.Code != http.StatusOK {
		t.Errorf("the booking page it leads to = %d", page.Code)
	}
	// A guest room is booked by the night: one night from the day clicked.
	rec = h.do("GET", "/kalender/ny?datum="+day+"&typ=r-gastrum-1", nil, member)
	want := "/resurs/gastrum-1?manad=" + day[:7] + "&fran=" + day + "&till=" + h.date(3) + "#boka"
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Errorf("a guest room filter led to %d %q, want %q", rec.Code, rec.Header().Get("Location"), want)
	}
	// A category with one resource in it is as good as that resource.
	rec = h.do("GET", "/kalender/ny?datum="+day+"&typ=k-gastrum", nil, member)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/resurs/gastrum-1?") {
		t.Errorf("a one-room category led to %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// A category with several asks, among those only.
	page = h.do("GET", "/kalender/ny?datum="+day+"&typ=k-cyklar", nil, member).Body.String()
	if !strings.Contains(page, "Elcykeln") || strings.Contains(page, "Gästrum 1") {
		t.Error("a category filter should ask among that category only")
	}
	// The calendar filtered to one resource needs no chooser at all.
	one := h.do("GET", "/kalender?typ=r-elcykel", nil, member).Body.String()
	if strings.Contains(one, `id="cal-new"`) || !strings.Contains(one, `href="/kalender/ny?datum=`+day+`&amp;typ=r-elcykel"`) {
		t.Error("filtered to one resource, a day should lead straight to it")
	}

	// A room that has not opened cannot be reached this way by a member.
	rec = h.do("GET", "/kalender/ny?datum="+day+"&typ=r-takrum", nil, member)
	if rec.Code == http.StatusSeeOther && strings.Contains(rec.Header().Get("Location"), "takrum") {
		t.Error("a member was sent to a room that has not opened")
	}
	rec = h.do("GET", "/kalender/ny?datum="+day+"&typ=r-takrum", nil, h.login("test-losenord"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/resurs/takrum?datum="+day {
		t.Errorf("the tester's click led to %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
