package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestGuidesHaveATabAndFillInTheirSecrets(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")

	if rec := h.do("GET", "/guider", nil, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("the guides without a session = %d, want a redirect to /login", rec.Code)
	}
	list := h.do("GET", "/guider", nil, member).Body.String()
	for _, want := range []string{`href="/guider"`, "Snabbstart: Borrhammaren", "Hämta ut", "Lämna tillbaka", "2 steg"} {
		if !strings.Contains(list, want) {
			t.Errorf("the guide list is missing %q", want)
		}
	}
	if strings.Contains(list, "Snabbstart: Ellastcykeln") {
		t.Error("a resource without a guide is listed among the guides")
	}

	rec := h.do("GET", "/guider/borrhammare", nil, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("guide = %d", rec.Code)
	}
	page := rec.Body.String()
	for _, want := range []string{"Koden är 4711.", "Okänt: ••••.", "Använd hörselskydd.", "Viktigt:",
		`src="/static/guides/elcykel-batteri.jpg?v=`, `alt="Skåpet"`, `href="/resurs/borrhammare"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the guide is missing %q", want)
		}
	}
	// A picture is a link to itself that the page's own viewer takes over.
	for _, want := range []string{`<dialog class="lightbox" id="lightbox"`, ` data-lightbox>`, `aria-label="Stäng"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the guide's picture viewer is missing %q", want)
		}
	}
	if strings.Contains(page, "SKAP_KOD") || strings.Contains(page, "${") {
		t.Error("a placeholder was shown as written")
	}
	// The picture itself is served.
	if img := h.do("GET", "/static/guides/elcykel-batteri.jpg", nil, nil); img.Code != http.StatusOK ||
		img.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("guide picture = %d %q", img.Code, img.Header().Get("Content-Type"))
	}

	// English falls back per step where there is no translation.
	en := append(member, &http.Cookie{Name: "rb_lang", Value: "en"})
	page = h.do("GET", "/guider/borrhammare", nil, en).Body.String()
	for _, want := range []string{"Quick start: Borrhammaren", "Collect it", "The code is 4711.", "Lämna tillbaka"} {
		if !strings.Contains(page, want) {
			t.Errorf("the English guide is missing %q", want)
		}
	}
	if strings.Contains(page, "Okänt") {
		t.Error("a translated step should not mix in the Swedish points")
	}

	// The resource page links to its guide; one without a guide has no page.
	if body := h.do("GET", "/resurs/borrhammare", nil, member).Body.String(); !strings.Contains(body, `href="/guider/borrhammare"`) {
		t.Error("the resource page should link to its guide")
	}
	if rec := h.do("GET", "/guider/ellastcykel", nil, member); rec.Code != http.StatusNotFound {
		t.Errorf("a guide that does not exist = %d, want 404", rec.Code)
	}
}

func TestTheConfirmationLinksToTheGuide(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")
	rec := h.do("POST", "/resurs/borrhammare/boka", url.Values{
		"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"mikael.ostberg"},
	}, member)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("booking = %d. Body:\n%s", rec.Code, rec.Body.String())
	}
	dm := h.chat.waitForDM(t, 1)
	if !strings.Contains(dm.Message, "https://booking.rudbeckia.nu/guider/borrhammare") {
		t.Errorf("the confirmation has no guide link:\n%s", dm.Message)
	}
	// The secret stays on the site; the message only links there.
	if strings.Contains(dm.Message, "4711") {
		t.Error("the confirmation carries the guide's secret")
	}
	if page := h.do("GET", rec.Header().Get("Location"), nil, member).Body.String(); !strings.Contains(page, `href="/guider/borrhammare"`) {
		t.Error("the booking page should link to the guide")
	}
}

func TestToolsAreOneBoxOnTheStartPageAndAPageOfTheirOwn(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")

	start := h.do("GET", "/", nil, member).Body.String()
	for _, want := range []string{`href="/kategori/verktyg"`, "Verktyg", "Bultsaxen", "Borrhammaren", "2 att boka"} {
		if !strings.Contains(start, want) {
			t.Errorf("the start page is missing %q", want)
		}
	}
	// One box, not a card and a quick-book button per tool.
	for _, absent := range []string{`href="/resurs/bultsax"`, `href="/resurs/bultsax/nu"`, `href="/resurs/borrhammare"`} {
		if strings.Contains(start, absent) {
			t.Errorf("the start page has %q; tools should be behind their own box", absent)
		}
	}
	// The other categories are as before.
	if !strings.Contains(start, `href="/resurs/ellastcykel"`) {
		t.Error("the bikes should still have their cards on the start page")
	}

	rec := h.do("GET", "/kategori/verktyg", nil, member)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools page = %d", rec.Code)
	}
	page := rec.Body.String()
	for _, want := range []string{"Inlåsta i verktygsskåpet.", `href="/resurs/bultsax"`, `href="/resurs/borrhammare"`,
		"@mikael.ostberg och @cecilia.dahl", `href="/kalender?typ=k-verktyg"`, "Ledigt"} {
		if !strings.Contains(page, want) {
			t.Errorf("the tools page is missing %q", want)
		}
	}
	if rec := h.do("GET", "/kategori/finns-inte", nil, member); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown category = %d, want 404", rec.Code)
	}
	// A category whose things have not opened is not there for a member.
	if rec := h.do("GET", "/kategori/lokaler", nil, member); rec.Code != http.StatusNotFound {
		t.Errorf("a category of unopened rooms = %d for a member, want 404", rec.Code)
	}
}

func TestTheKeyHoldersHearAboutToolBookings(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")

	// Anna books the bolt cutter: she is confirmed, and both key holders hear.
	rec := h.do("POST", "/resurs/bultsax/boka", url.Values{
		"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"},
		"medlem": {"anna.andersson"}, "note": {"Kapar ett cykellås"},
	}, member)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("booking = %d. Body:\n%s", rec.Code, rec.Body.String())
	}
	h.chat.waitForDM(t, 3)
	got := map[string]string{}
	for _, dm := range h.chat.messages() {
		got[dm.Username] = dm.Message
	}
	if !strings.Contains(got["anna.andersson"], "bekräftad") {
		t.Errorf("Anna's confirmation:\n%s", got["anna.andersson"])
	}
	for _, keeper := range []string{"mikael.ostberg", "cecilia.dahl"} {
		for _, want := range []string{"Anna Andersson", "@anna.andersson", "Bultsaxen", "Kapar ett cykellås", "/bokning/"} {
			if !strings.Contains(got[keeper], want) {
				t.Errorf("%s was not told %q:\n%s", keeper, want, got[keeper])
			}
		}
	}

	// Cancelling tells them too.
	id := strings.TrimSuffix(strings.TrimPrefix(rec.Header().Get("Location"), "/bokning/"), "?ny=1")
	b, _ := h.store.Get(context.Background(), id)
	h.do("POST", "/bokning/"+id+"/avboka", url.Values{"token": {b.CancelToken}}, member)
	h.chat.waitForDM(t, 6)
	cancelled := 0
	for _, dm := range h.chat.messages()[3:] {
		if dm.Username != "anna.andersson" && strings.Contains(dm.Message, "avbokat") {
			cancelled++
		}
	}
	if cancelled != 2 {
		t.Errorf("%d key holders heard about the cancellation, want 2", cancelled)
	}
}

func TestAKeyHolderIsNotToldAboutTheirOwnBookingOrOtherResources(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")

	// Mikael holds the key and books it himself: only Cecilia needs telling.
	h.do("POST", "/resurs/bultsax/boka", url.Values{
		"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"mikael.ostberg"},
	}, member)
	h.chat.waitForDM(t, 2)
	// The hammer drill has a caretaker but does not ask for messages, and the
	// cargo bike never did: one confirmation each and nothing more.
	h.do("POST", "/resurs/borrhammare/boka", url.Values{
		"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"anna.andersson"},
	}, member)
	h.do("POST", "/resurs/ellastcykel/boka", url.Values{
		"datum": {h.date(1)}, "start": {"10:00"}, "langd": {"2"}, "medlem": {"anna.andersson"},
	}, member)
	h.chat.waitForDM(t, 4)
	to := map[string]int{}
	for _, dm := range h.chat.messages() {
		to[dm.Username]++
	}
	if to["mikael.ostberg"] != 1 || to["cecilia.dahl"] != 1 || to["anna.andersson"] != 2 || len(h.chat.messages()) != 4 {
		t.Errorf("messages went to %v, want Mikael 1 (his confirmation), Cecilia 1, Anna 2", to)
	}
}

func TestTheStartPageRemembersHowItIsLaidOut(t *testing.T) {
	h := newHarness(t)
	member := h.login("husets-losenord")

	if body := h.do("GET", "/", nil, member).Body.String(); !strings.Contains(body, `class="browse view-kort"`) {
		t.Error("the start page should open as the overview")
	}
	// Choosing a layout sets a cookie and comes back to the plain address.
	rec := h.do("GET", "/?vy=lista", nil, member)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("choosing the list = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	var remembered *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "rb_view" {
			remembered = c
		}
	}
	if remembered == nil || remembered.Value != "lista" || remembered.MaxAge < 300*24*3600 {
		t.Fatalf("the choice was not remembered for long: %+v", remembered)
	}
	with := append(member, remembered)
	body := h.do("GET", "/", nil, with).Body.String()
	if !strings.Contains(body, `class="browse view-lista"`) ||
		!strings.Contains(body, `<a href="/?vy=lista" aria-current="true">`) {
		t.Error("the list should be shown, and marked as chosen")
	}
	// Whatever the layout, everything is still there to click.
	if !strings.Contains(body, `href="/resurs/ellastcykel"`) || !strings.Contains(body, `href="/kategori/verktyg"`) {
		t.Error("the list lost something to book")
	}
	// The tools page follows the same choice.
	if page := h.do("GET", "/kategori/verktyg", nil, with).Body.String(); !strings.Contains(page, "view-lista") {
		t.Error("the tools page should use the remembered layout")
	}
	// Nonsense is ignored rather than remembered.
	if rec := h.do("GET", "/?vy=hologram", nil, member); rec.Code != http.StatusOK {
		t.Errorf("an unknown layout = %d, want the page as usual", rec.Code)
	}
	bad := append(member, &http.Cookie{Name: "rb_view", Value: `"><script>`})
	if body := h.do("GET", "/", nil, bad).Body.String(); !strings.Contains(body, `class="browse view-kort"`) {
		t.Error("a cookie with an unknown layout should fall back to the overview")
	}
}
