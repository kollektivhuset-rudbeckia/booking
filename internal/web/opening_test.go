package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The test configuration has two resources that open on 1 January 2027, and
// the harness's clock stands in May 2026: they are not open yet.

func TestAResourceThatHasNotOpenedIsOnlyThereForTheTestLogin(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")
	tester := h.login("test-losenord")

	body := h.do("GET", "/", nil, member).Body.String()
	for _, hidden := range []string{"Takrummet", "Gästrum höger", "Lokaler", "Testinloggning"} {
		if strings.Contains(body, hidden) {
			t.Errorf("the member's start page shows %q before it has opened", hidden)
		}
	}
	for _, path := range []string{"/resurs/takrum", "/resurs/takrum/bokningar", "/resurs/takrum/nu",
		"/kalender/takrum/flode.ics"} {
		if rec := h.do("GET", path, nil, member); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s as a member = %d, want 404", path, rec.Code)
		}
	}
	form := url.Values{"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"anna.andersson"}}
	if rec := h.do("POST", "/resurs/takrum/boka", form, member); rec.Code != http.StatusNotFound {
		t.Errorf("a member booking an unopened room = %d, want 404", rec.Code)
	}

	body = h.do("GET", "/", nil, tester).Body.String()
	for _, want := range []string{"Takrummet", "Gästrum höger", "Lokaler", "Ellastcykeln",
		"Öppnar fredag 1 januari 2027", "Testinloggning"} {
		if !strings.Contains(body, want) {
			t.Errorf("the tester's start page is missing %q", want)
		}
	}
	if rec := h.do("GET", "/resurs/takrum", nil, tester); rec.Code != http.StatusOK {
		t.Errorf("the tester's resource page = %d", rec.Code)
	}
	if rec := h.do("GET", "/admin", nil, tester); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/admin/login") {
		t.Errorf("the test login reached /admin: %d", rec.Code)
	}
}

func TestTheTestLoginBooksRoomsAndMattermostConfirmsThem(t *testing.T) {
	h := newHarness(t)
	tester := h.login("test-losenord")

	rec := h.do("POST", "/resurs/takrum/boka", url.Values{
		"datum": {h.date(1)}, "start": {"18:00"}, "langd": {"4"},
		"medlem": {"anna.andersson"}, "note": {"Kalas"},
	}, tester)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("booking the roof room = %d. Body:\n%s", rec.Code, rec.Body.String())
	}
	dm := h.chat.waitForDM(t, 1)
	if dm.Username != "anna.andersson" {
		t.Errorf("the confirmation went to %q", dm.Username)
	}
	for _, want := range []string{"Takrummet", "Takplanet", "Kalas", "4 h", "/bokning/"} {
		if !strings.Contains(dm.Message, want) {
			t.Errorf("the confirmation is missing %q:\n%s", want, dm.Message)
		}
	}
	if len(dm.Files) != 1 || !strings.HasSuffix(dm.Files[0], ".ics") {
		t.Errorf("the confirmation should carry one calendar file, got %v", dm.Files)
	}

	// A guest room is booked by the night, and Bo reads English.
	rec = h.do("POST", "/resurs/gastrum-hoger/boka", url.Values{
		"fran": {h.date(3)}, "till": {h.date(5)}, "medlem": {"bo.bengtsson"},
	}, tester)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("booking the guest room = %d. Body:\n%s", rec.Code, rec.Body.String())
	}
	dm = h.chat.waitForDM(t, 2)
	for _, want := range []string{"Gästrum höger", "2 nights", "Markplan", "Städa rummet efter dig."} {
		if !strings.Contains(dm.Message, want) {
			t.Errorf("the guest room confirmation is missing %q:\n%s", want, dm.Message)
		}
	}

	// Cancelling tells the member too.
	id := strings.TrimSuffix(strings.TrimPrefix(rec.Header().Get("Location"), "/bokning/"), "?ny=1")
	b, err := h.store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("read booking: %v", err)
	}
	if rec := h.do("POST", "/bokning/"+id+"/avboka", url.Values{"token": {b.CancelToken}}, tester); rec.Code != http.StatusSeeOther {
		t.Fatalf("cancel = %d", rec.Code)
	}
	if dm := h.chat.waitForDM(t, 3); !strings.Contains(dm.Message, "Gästrum höger") {
		t.Errorf("the cancellation does not name the room:\n%s", dm.Message)
	}
}

func TestEverybodyGetsTheRoomOnceItsDayHasCome(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")
	opened := time.Date(2027, 1, 1, 0, 0, 0, 0, h.loc)
	h.server.now = func() time.Time { return opened }

	body := h.do("GET", "/", nil, member).Body.String()
	if !strings.Contains(body, "Takrummet") || !strings.Contains(body, "Gästrum höger") {
		t.Error("the rooms should be on the start page from their opening day")
	}
	if strings.Contains(body, "Öppnar") {
		t.Error("an open room should not be labelled as opening")
	}
	rec := h.do("POST", "/resurs/takrum/boka", url.Values{
		"datum": {"2027-01-02"}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"anna.andersson"},
	}, member)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("a member booking the opened room = %d. Body:\n%s", rec.Code, rec.Body.String())
	}
}

func TestCalendarsSubscribeWithAKeyInsteadOfALogin(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")
	tester := h.login("test-losenord")

	h.do("POST", "/resurs/ellastcykel/boka", url.Values{
		"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"anna.andersson"},
	}, member)
	h.do("POST", "/resurs/takrum/boka", url.Values{
		"datum": {h.date(1)}, "start": {"18:00"}, "langd": {"2"}, "medlem": {"bo.bengtsson"},
	}, tester)

	key, preview := h.server.feedKey(false), h.server.feedKey(true)
	if key == preview {
		t.Fatal("the two feed keys must differ")
	}

	// The calendar page hands out the address, key included.
	body := h.do("GET", "/kalender", nil, member).Body.String()
	if !strings.Contains(body, "https://booking.rudbeckia.nu/kalender/alla.ics?k="+key) {
		t.Error("the calendar page should show the house calendar's address")
	}
	if strings.Contains(body, preview) {
		t.Error("a member was handed the preview key")
	}
	if body := h.do("GET", "/kalender", nil, tester).Body.String(); !strings.Contains(body, "alla.ics?k="+preview) {
		t.Error("the tester should be handed the preview address")
	}

	// No cookies from here on: this is a calendar application.
	rec := h.do("GET", "/kalender/alla.ics?k="+key, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("house feed with the key = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/calendar") {
		t.Errorf("content type = %q", ct)
	}
	feed := rec.Body.String()
	if strings.Count(feed, "BEGIN:VEVENT") != 1 || !strings.Contains(feed, "Ellastcykeln") {
		t.Errorf("the house feed should hold the bike booking only:\n%s", feed)
	}
	if strings.Contains(feed, "Takrummet") {
		t.Error("the ordinary feed shows a room that has not opened")
	}

	feed = h.do("GET", "/kalender/alla.ics?k="+preview, nil, nil).Body.String()
	if strings.Count(feed, "BEGIN:VEVENT") != 2 || !strings.Contains(feed, "Takrummet") {
		t.Errorf("the preview feed should hold both bookings:\n%s", feed)
	}

	if rec := h.do("GET", "/kalender/ellastcykel/flode.ics?k="+key, nil, nil); rec.Code != http.StatusOK {
		t.Errorf("resource feed with the key = %d", rec.Code)
	}
	if rec := h.do("GET", "/kalender/takrum/flode.ics?k="+key, nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unopened room's feed with the ordinary key = %d, want 404", rec.Code)
	}
	if rec := h.do("GET", "/kalender/takrum/flode.ics?k="+preview, nil, nil); rec.Code != http.StatusOK {
		t.Errorf("unopened room's feed with the preview key = %d", rec.Code)
	}
	if rec := h.do("GET", "/kalender/alla.ics?k=nonsense", nil, nil); rec.Code != http.StatusForbidden {
		t.Errorf("a wrong key = %d, want 403", rec.Code)
	}
	if rec := h.do("GET", "/kalender/alla.ics", nil, nil); rec.Code != http.StatusSeeOther {
		t.Errorf("no key and no session = %d, want a redirect to /login", rec.Code)
	}
	if rec := h.do("GET", "/kalender/alla.ics", nil, member); rec.Code != http.StatusOK {
		t.Errorf("a logged-in member downloading the feed = %d", rec.Code)
	}
}

func TestTryingARoomOutLeavesNoMarkOnTheStatistics(t *testing.T) {
	h := newHarness(t)
	tester := h.login("test-losenord")
	h.do("POST", "/resurs/takrum/boka", url.Values{
		"datum": {h.date(1)}, "start": {"18:00"}, "langd": {"2"}, "medlem": {"bo.bengtsson"},
	}, tester)

	body := h.do("GET", "/statistik", nil, h.login("husets-losenord")).Body.String()
	if strings.Contains(body, "Takrummet") || strings.Contains(body, "Bo Bengtsson") {
		t.Error("the statistics count a booking in a room that has not opened")
	}
}
