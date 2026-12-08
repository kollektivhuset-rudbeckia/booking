package web

import (
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/config"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/i18n"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/store"
)

// The calendar is the whole house on one page: every booking of every
// resource laid out on a month or a week, the way a wall calendar would show
// it. It is drawn here, from the house's own database — nothing is fetched
// from anybody else's calendar service.

const (
	calMonth = "manad"
	calWeek  = "vecka"

	// calMaxPerDay is how many bookings a day shows in the month view before
	// the rest fold into a "+3" that opens the week.
	calMaxPerDay = 4

	// calColors is how many colours the stylesheet has for resources.
	calColors = 8
)

// calEvent is one booking as it appears on one day. A booking that runs over
// several days appears once on each, and says which end of it this is so the
// pieces can be drawn as one bar.
type calEvent struct {
	ID string
	// Time is the clock part: "10:00", "10:00–12:00", or empty for a day in
	// the middle of a longer booking.
	Time string
	// What and Who are the resource and the booker; for a maintenance block
	// Who is the reason.
	What  string
	Who   string
	Emoji string
	// Title is the whole thing in a sentence, for the tooltip.
	Title string
	Color int
	Block bool
	// FromBefore and GoesOn mark a booking that started on an earlier day or
	// continues on a later one.
	FromBefore bool
	GoesOn     bool
}

// calDay is one square of the grid.
type calDay struct {
	Date    time.Time
	Outside bool // belongs to the month before or after the one shown
	Today   bool
	Events  []calEvent
	// More is how many bookings did not fit, and Link the week that shows them.
	More int
	Link string
	// Add starts a new booking on this day. Empty for days that have been.
	Add string
}

// calPick is one thing that can be booked from the calendar, and where
// choosing it leads.
type calPick struct {
	Resource config.Resource
	Link     string
	// Type is the resource as a filter value, which is how the script on the
	// page rebuilds the link for whichever day was clicked.
	Type string
}

// calPickGroup is a category's worth of them.
type calPickGroup struct {
	Category config.Category
	Picks    []calPick
}

// calNewPage asks what to book on a day, when the calendar could not tell.
type calNewPage struct {
	Date   time.Time
	Groups []calPickGroup
	Back   string
}

// typeMatches reports whether a resource is what a type filter asks for:
// "k-<category>", "r-<resource>", or everything when the filter is empty.
func typeMatches(typ string, res config.Resource) bool {
	switch {
	case typ == "":
		return true
	case strings.HasPrefix(typ, "k-"):
		return res.Category == strings.TrimPrefix(typ, "k-")
	case strings.HasPrefix(typ, "r-"):
		return res.ID == strings.TrimPrefix(typ, "r-")
	}
	return false
}

// typesMatch reports whether a resource is what any of several type filters
// asks for. No filters at all means everything.
func typesMatch(types []string, res config.Resource) bool {
	if len(types) == 0 {
		return true
	}
	for _, typ := range types {
		if typeMatches(typ, res) {
			return true
		}
	}
	return false
}

// cleanTypes keeps each type filter once, in the order given, and drops empty
// ones, so that an address built by hand or by a form says the same thing as
// one built here.
func cleanTypes(in []string) []string {
	var out []string
	for _, typ := range in {
		if typ != "" && !slices.Contains(out, typ) {
			out = append(out, typ)
		}
	}
	return out
}

// bookLink opens a resource's own booking page on a given day: the day's
// free times for something booked by the hour, one night from that day for
// something booked by the night.
func bookLink(res config.Resource, day time.Time) string {
	if res.Rules.Mode == config.ModeDays {
		return "/resurs/" + res.ID + "?manad=" + day.Format("2006-01") +
			"&fran=" + i18n.ISODate(day) + "&till=" + i18n.ISODate(day.AddDate(0, 0, 1)) + "#boka"
	}
	return "/resurs/" + res.ID + "?datum=" + i18n.ISODate(day)
}

// newLink is the address a click on a day leads to.
func newLink(types []string, day time.Time) string {
	q := url.Values{"datum": {i18n.ISODate(day)}}
	if len(types) > 0 {
		q["typ"] = types
	}
	return "/kalender/ny?" + q.Encode()
}

// picks lists what this reader could book that the type filters allow,
// grouped the way the start page groups it, with links for one day.
func (s *Server) picks(v *view, types []string, day time.Time) (groups []calPickGroup, n int) {
	for _, g := range s.conf().GroupedWhere(func(res config.Resource) bool {
		return s.opened(v.Role.Preview(), res) && typesMatch(types, res)
	}) {
		pg := calPickGroup{Category: g.Category}
		for _, res := range g.Resources {
			typ := "r-" + res.ID
			pg.Picks = append(pg.Picks, calPick{Resource: res, Link: newLink([]string{typ}, day), Type: typ})
			n++
		}
		groups = append(groups, pg)
	}
	return groups, n
}

// handleCalendarNew is what a click on a day in the calendar means: "I want
// to book something here". If the calendar was showing one resource, that is
// the something, and its booking page opens on that day. Otherwise the page
// asks which.
func (s *Server) handleCalendarNew(w http.ResponseWriter, r *http.Request, v *view) {
	loc := s.conf().Location()
	today := truncDay(s.now().In(loc), loc)
	day := today
	if t, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("datum"), loc); err == nil && t.After(today) {
		day = t
	}
	types := cleanTypes(r.URL.Query()["typ"])
	groups, n := s.picks(v, types, day)
	if n == 0 && len(types) > 0 {
		// A filter that matches nothing bookable: ask about everything.
		types = nil
		groups, n = s.picks(v, types, day)
	}
	if n == 1 {
		http.Redirect(w, r, bookLink(groups[0].Picks[0].Resource, day), http.StatusSeeOther)
		return
	}
	v.Title = i18n.T(v.Lang, "calendar.new")
	v.Data = calNewPage{
		Date:   day,
		Groups: groups,
		Back:   calFilter{View: calMonth, Date: day, Types: types}.query(),
	}
	s.render(w, r, http.StatusOK, "calendar_new.html", v)
}

// calOption is one choice in a filter.
type calOption struct {
	Value    string
	Label    string
	Selected bool
	// Indent marks a resource listed under its category.
	Indent bool
}

// calLegend explains one colour, and filters to it when clicked.
type calLegend struct {
	Resource config.Resource
	Color    int
	Link     string
	Selected bool
}

type calPage struct {
	View     string
	Heading  string
	Weekdays []time.Time
	Weeks    [][]calDay
	Count    int

	Prev, Next, Today string
	MonthLink         string
	WeekLink          string
	Clear             string
	Filtered          bool

	Date string
	// Types offers every category and resource to tick; TypeSummary is what
	// the closed list says is ticked.
	Types       []calOption
	TypeSummary string
	Bookers     []calOption
	Legend      []calLegend
	Feed        string

	// Picker is what a click on a day offers when the filter leaves more
	// than one thing to book; with exactly one, the click goes straight to it.
	Picker []calPickGroup
}

// calFilter is what the reader asked to see.
type calFilter struct {
	View string
	Date time.Time
	// Types are "k-<category id>" and "r-<resource id>": the page shows
	// whatever matches any of them, and everything when there are none. That
	// is how a reader looks at two guest rooms side by side.
	Types []string
	// Who is a booker's key (see bookerKey) or empty for everybody.
	Who string
}

// query renders the filter as the page's address, with one thing changed.
func (f calFilter) query(set ...string) string {
	q := url.Values{}
	put := func(key, val string) {
		if val == "" {
			q.Del(key)
		} else {
			q.Set(key, val)
		}
	}
	if f.View == calWeek {
		put("vy", calWeek)
	}
	put("datum", i18n.ISODate(f.Date))
	if len(f.Types) > 0 {
		q["typ"] = slices.Clone(f.Types)
	}
	put("vem", f.Who)
	for i := 0; i+1 < len(set); i += 2 {
		put(set[i], set[i+1])
	}
	if q.Get("vy") == calMonth {
		q.Del("vy")
	}
	if len(q) == 0 {
		return "/kalender"
	}
	return "/kalender?" + q.Encode()
}

// withTypes is the same filter showing other types.
func (f calFilter) withTypes(types []string) calFilter {
	f.Types = cleanTypes(types)
	return f
}

// bookerKey identifies who made a booking: their Mattermost account, or for
// bookings from before accounts were recorded, the name they were made under.
func bookerKey(b store.Booking) string {
	if b.MMUsername != "" {
		return b.MMUsername
	}
	return store.Member(b.Name)
}

func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request, v *view) {
	loc := s.conf().Location()
	now := s.now().In(loc)
	today := truncDay(now, loc)
	q := r.URL.Query()

	f := calFilter{View: calMonth, Date: today, Types: cleanTypes(q["typ"]), Who: store.Member(q.Get("vem"))}
	if q.Get("vy") == calWeek {
		f.View = calWeek
	}
	if t, err := time.ParseInLocation("2006-01-02", q.Get("datum"), loc); err == nil {
		f.Date = t
	}

	// The resources this reader may see, each with a colour that stays the
	// same whatever is filtered: the cargo bike is the same yellow all year.
	type shown struct {
		res   config.Resource
		color int
	}
	visible := map[string]shown{}
	var order []string
	for i, res := range s.conf().Resources {
		if !res.Active() || !s.opened(v.Role.Preview(), res) {
			continue
		}
		visible[res.ID] = shown{res: res, color: i % calColors}
		order = append(order, res.ID)
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	wanted := func(res config.Resource) bool { return typesMatch(f.Types, res) }

	// Which days? Whole weeks, Monday first, covering the month or the week.
	var first, last time.Time
	page := calPage{View: f.View, Date: i18n.ISODate(f.Date)}
	switch f.View {
	case calWeek:
		first = mondayOf(f.Date)
		last = first.AddDate(0, 0, 6)
		page.Heading = i18n.DateShort(v.Lang, first) + " – " + i18n.DateShort(v.Lang, last) + " " + last.Format("2006")
		page.Prev = f.query("datum", i18n.ISODate(first.AddDate(0, 0, -7)))
		page.Next = f.query("datum", i18n.ISODate(first.AddDate(0, 0, 7)))
	default:
		month := time.Date(f.Date.Year(), f.Date.Month(), 1, 0, 0, 0, 0, loc)
		first = mondayOf(month)
		last = mondayOf(month.AddDate(0, 1, -1)).AddDate(0, 0, 6)
		page.Heading = i18n.TitleCase(i18n.MonthYear(v.Lang, month))
		page.Prev = f.query("datum", i18n.ISODate(month.AddDate(0, -1, 0)))
		page.Next = f.query("datum", i18n.ISODate(month.AddDate(0, 1, 0)))
	}
	page.Today = f.query("datum", "")
	page.MonthLink = f.query("vy", calMonth)
	page.WeekLink = f.query("vy", calWeek)
	page.Filtered = len(f.Types) > 0 || f.Who != ""
	page.Clear = f.query("typ", "", "vem", "")
	page.Feed = s.feedURL(v.Role, "/kalender/alla.ics")
	for d := 0; d < 7; d++ {
		page.Weekdays = append(page.Weekdays, first.AddDate(0, 0, d))
	}

	list, err := s.store.InRange(r.Context(), "", first, last.AddDate(0, 0, 1))
	if err != nil {
		s.log.Error("load calendar", "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "error.noread", "error.tryagain")
		return
	}

	// Narrow to what was asked for. The booker list is built from everything
	// of the chosen type on screen, so it only offers people who are there.
	names := map[string]string{}
	var kept []store.Booking
	for _, b := range list {
		sh, ok := visible[b.ResourceID]
		if !ok || !wanted(sh.res) {
			continue
		}
		if !b.IsBlock() {
			names[bookerKey(b)] = b.Name
		}
		if f.Who != "" && (b.IsBlock() || bookerKey(b) != f.Who) {
			continue
		}
		kept = append(kept, b)
	}
	page.Count = len(kept)

	// Bookings that span days come first and keep their order from one day to
	// the next, so the pieces of one booking line up into a bar.
	multi := func(b store.Booking) bool {
		return !truncDay(b.Start.In(loc), loc).Equal(truncDay(b.End.Add(-time.Second).In(loc), loc))
	}
	sort.SliceStable(kept, func(i, j int) bool {
		a, b := kept[i], kept[j]
		if ma, mb := multi(a), multi(b); ma != mb {
			return ma
		}
		if !a.Start.Equal(b.Start) {
			return a.Start.Before(b.Start)
		}
		return rank[a.ResourceID] < rank[b.ResourceID]
	})

	l := string(v.Lang)
	var week []calDay
	for day := first; !day.After(last); day = day.AddDate(0, 0, 1) {
		next := day.AddDate(0, 0, 1)
		cell := calDay{
			Date:    day,
			Outside: f.View == calMonth && day.Month() != f.Date.Month(),
			Today:   day.Equal(today),
			Link:    f.query("vy", calWeek, "datum", i18n.ISODate(day)),
		}
		if !day.Before(today) {
			cell.Add = newLink(f.Types, day)
		}
		for _, b := range kept {
			start, end := b.Start.In(loc), b.End.In(loc)
			if !start.Before(next) || !end.After(day) {
				continue
			}
			if f.View == calMonth && len(cell.Events) == calMaxPerDay {
				cell.More++
				continue
			}
			sh := visible[b.ResourceID]
			ev := calEvent{
				ID:         b.ID,
				What:       sh.res.NameFor(l),
				Who:        b.Name,
				Emoji:      sh.res.Emoji,
				Color:      sh.color,
				Block:      b.IsBlock(),
				FromBefore: start.Before(day),
				GoesOn:     end.After(next),
			}
			switch {
			case ev.Block:
				ev.Who = i18n.T(v.Lang, "ical.block", b.Note)
			case !ev.FromBefore && !ev.GoesOn:
				ev.Time = i18n.Clock(start)
				if f.View == calWeek {
					ev.Time += "–" + i18n.Clock(end)
				}
			case !ev.FromBefore:
				ev.Time = i18n.Clock(start)
			case !ev.GoesOn:
				ev.Time = "–" + i18n.Clock(end)
			}
			ev.Title = ev.What + " – " + ev.Who + ", " + i18n.Interval(v.Lang, start, end)
			if !ev.Block && b.Note != "" {
				ev.Title += " · " + b.Note
			}
			cell.Events = append(cell.Events, ev)
		}
		week = append(week, cell)
		if len(week) == 7 {
			page.Weeks = append(page.Weeks, week)
			week = nil
		}
	}

	// The type filter: each category, with its resources under it, any
	// number of them ticked.
	var ticked []string
	for _, g := range s.conf().GroupedWhere(func(res config.Resource) bool { _, ok := visible[res.ID]; return ok }) {
		if g.Category.ID != "ovrigt" {
			opt := calOption{Value: "k-" + g.Category.ID, Label: g.Category.NameFor(l)}
			opt.Selected = slices.Contains(f.Types, opt.Value)
			page.Types = append(page.Types, opt)
		}
		for _, res := range g.Resources {
			opt := calOption{Value: "r-" + res.ID, Label: res.NameFor(l), Indent: true}
			opt.Selected = slices.Contains(f.Types, opt.Value)
			page.Types = append(page.Types, opt)
		}
	}
	for _, opt := range page.Types {
		if opt.Selected {
			ticked = append(ticked, opt.Label)
		}
	}
	switch {
	case len(ticked) == 0:
		page.TypeSummary = i18n.T(v.Lang, "calendar.alltypes")
	case len(ticked) <= 2:
		page.TypeSummary = strings.Join(ticked, ", ")
	default:
		page.TypeSummary = i18n.T(v.Lang, "calendar.nselected", len(ticked))
	}

	// The booker filter. Whoever is chosen stays in the list even on a month
	// they have nothing in, or the choice would silently vanish.
	if f.Who != "" && names[f.Who] == "" {
		names[f.Who] = f.Who
	}
	page.Bookers = []calOption{{Label: i18n.T(v.Lang, "calendar.everybody"), Selected: f.Who == ""}}
	keys := make([]string, 0, len(names))
	for key := range names {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return strings.ToLower(names[keys[i]]) < strings.ToLower(names[keys[j]])
	})
	for _, key := range keys {
		page.Bookers = append(page.Bookers, calOption{Value: key, Label: names[key], Selected: f.Who == key})
	}

	// The colour key switches one resource on or off and leaves the rest of
	// the choice alone, so a click on each of two guest rooms shows the two.
	toggle := func(res config.Resource) []string {
		if len(f.Types) == 0 {
			return []string{"r-" + res.ID}
		}
		if !wanted(res) {
			return append(slices.Clone(f.Types), "r-"+res.ID)
		}
		var out []string
		for _, typ := range f.Types {
			if !typeMatches(typ, res) {
				out = append(out, typ)
				continue
			}
			if strings.HasPrefix(typ, "k-") {
				// Switching off one room of a chosen category keeps the
				// others in it.
				for _, id := range order {
					other := visible[id].res
					if other.ID != res.ID && typeMatches(typ, other) {
						out = append(out, "r-"+other.ID)
					}
				}
			}
		}
		return out
	}
	for _, id := range order {
		sh := visible[id]
		page.Legend = append(page.Legend, calLegend{
			Resource: sh.res, Color: sh.color,
			Link:     f.withTypes(toggle(sh.res)).query(),
			Selected: wanted(sh.res),
		})
	}

	if groups, n := s.picks(v, f.Types, today); n > 1 {
		page.Picker = groups
	}

	v.Title = i18n.T(v.Lang, "nav.calendar")
	v.Data = page
	s.render(w, r, http.StatusOK, "calendar.html", v)
}

// mondayOf is the Monday of the week a day falls in.
func mondayOf(day time.Time) time.Time {
	back := (int(day.Weekday()) + 6) % 7
	return time.Date(day.Year(), day.Month(), day.Day()-back, 0, 0, 0, 0, day.Location())
}
