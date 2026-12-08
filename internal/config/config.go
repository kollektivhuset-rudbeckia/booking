// Package config loads the declarative description of what can be booked and
// under which rules, plus the runtime settings that come from the environment.
package config

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Mode describes how a resource is booked.
type Mode string

const (
	// ModeHours books a resource for a number of hours inside a single day,
	// e.g. a cargo bike for 4 hours.
	ModeHours Mode = "hours"
	// ModeDays books a resource for whole days/nights, e.g. a guest room.
	ModeDays Mode = "days"
)

// Config is the whole bookable world: site settings, categories and resources.
type Config struct {
	Site       Site       `yaml:"site"`
	Categories []Category `yaml:"categories"`
	Resources  []Resource `yaml:"resources"`

	location *time.Location
}

// Site holds presentation-level settings shared by every page.
type Site struct {
	Title string `yaml:"title"`
	// Language is what a visitor sees before choosing for themselves, and the
	// language of anything written to somebody we cannot ask. "sv" or "en".
	Language   string `yaml:"language"`
	Tagline    string `yaml:"tagline"`
	TaglineEN  string `yaml:"tagline_en"`
	HouseName  string `yaml:"house_name"`
	Timezone   string `yaml:"timezone"`
	HomeURL    string `yaml:"home_url"`
	SupportURL string `yaml:"support_url"`
	// FooterNote is rendered at the bottom of every page (Markdown-free plain text).
	FooterNote   string `yaml:"footer_note"`
	FooterNoteEN string `yaml:"footer_note_en"`
}

// TaglineFor and FooterFor give the house's own words in one language.
func (s Site) TaglineFor(lang string) string { return pick(lang, s.Tagline, s.TaglineEN) }
func (s Site) FooterFor(lang string) string  { return pick(lang, s.FooterNote, s.FooterNoteEN) }

// pick returns the wording for a language, falling back to the other one.
// Half a translation is better than a blank space where a sentence was: the
// reader can still make out what the house meant.
func pick(lang, sv, en string) string {
	sv, en = strings.TrimSpace(sv), strings.TrimSpace(en)
	if lang == "en" {
		if en != "" {
			return en
		}
		return sv
	}
	if sv != "" {
		return sv
	}
	return en
}

// Category groups resources on the start page. Everything a member reads has
// an _en sibling; leave it out and the Swedish is shown instead.
type Category struct {
	ID            string `yaml:"id,omitempty"`
	Name          string `yaml:"name,omitempty"`
	NameEN        string `yaml:"name_en,omitempty"`
	Description   string `yaml:"description,omitempty"`
	DescriptionEN string `yaml:"description_en,omitempty"`
	Emoji         string `yaml:"emoji,omitempty"`
	// Link and LinkText point somewhere the group belongs, typically the
	// Mattermost channel where the house talks about these things.
	Link       string `yaml:"link,omitempty"`
	LinkText   string `yaml:"link_text,omitempty"`
	LinkTextEN string `yaml:"link_text_en,omitempty"`
	// Collapse shows the category on the start page as a single box that
	// opens a page of its own, instead of a card for everything in it. It is
	// for a shelf of things — tools — where the start page should say that
	// there are tools, not list every one of them.
	Collapse bool `yaml:"collapse,omitempty"`
	// Hidden takes the whole category off the site: everything in it is
	// shown and booked as if it were turned off, and comes back as it was
	// when the category is shown again. Bookings already made stay.
	Hidden bool `yaml:"hidden,omitempty"`
}

// NameFor and DescriptionFor give the category's words in one language.
func (c Category) NameFor(lang string) string { return pick(lang, c.Name, c.NameEN) }
func (c Category) DescriptionFor(lang string) string {
	return pick(lang, c.Description, c.DescriptionEN)
}

// LinkLabelFor is the text to show for Link, falling back to the bare address.
func (c Category) LinkLabelFor(lang string) string {
	if label := pick(lang, c.LinkText, c.LinkTextEN); label != "" {
		return label
	}
	return c.Link
}

// Resource is one bookable thing: a bike, a room, a workshop. Everything a
// member reads has an _en sibling; leave it out and the Swedish is shown, so a
// house that only speaks one language writes each thing once.
type Resource struct {
	ID             string `yaml:"id,omitempty"`
	Category       string `yaml:"category,omitempty"`
	Name           string `yaml:"name,omitempty"`
	NameEN         string `yaml:"name_en,omitempty"`
	Emoji          string `yaml:"emoji,omitempty"`
	Description    string `yaml:"description,omitempty"`
	DescriptionEN  string `yaml:"description_en,omitempty"`
	Location       string `yaml:"location,omitempty"`
	LocationEN     string `yaml:"location_en,omitempty"`
	Instructions   string `yaml:"instructions,omitempty"`
	InstructionsEN string `yaml:"instructions_en,omitempty"`
	InfoURL        string `yaml:"info_url,omitempty"`
	Enabled        *bool  `yaml:"enabled,omitempty"`
	// Opens is the first day ("2027-01-01") the house books this thing
	// through the site. Until then it is there for the test login only, so it
	// can be tried out without being offered to everybody. Empty means open.
	Opens string `yaml:"opens,omitempty"`
	// opensAt is Opens as midnight in the site's timezone; zero when unset.
	opensAt time.Time
	Rules   Rules    `yaml:"booking,omitempty"`
	Fields  []string `yaml:"extra_fields,omitempty"`
	// Guide is a step-by-step quick start for the thing, with pictures: how
	// to start the bike, how to leave it. Optional.
	Guide *Guide `yaml:"guide,omitempty"`
	// categoryHidden is set when the resource's category is hidden.
	categoryHidden bool
}

// NameFor, DescriptionFor, LocationFor and InstructionsFor give the house's
// own words about this thing in one language.
func (r Resource) NameFor(lang string) string { return pick(lang, r.Name, r.NameEN) }
func (r Resource) DescriptionFor(lang string) string {
	return pick(lang, r.Description, r.DescriptionEN)
}
func (r Resource) LocationFor(lang string) string { return pick(lang, r.Location, r.LocationEN) }
func (r Resource) InstructionsFor(lang string) string {
	return pick(lang, r.Instructions, r.InstructionsEN)
}

// Guide is a quick start in numbered steps. Like everything else a member
// reads, each piece has an _en sibling that falls back to the Swedish.
type Guide struct {
	Title   string      `yaml:"title,omitempty"`
	TitleEN string      `yaml:"title_en,omitempty"`
	Steps   []GuideStep `yaml:"steps,omitempty"`
}

// GuideStep is one numbered step: a heading, a few short points, optionally
// one thing that must not be missed, and pictures.
type GuideStep struct {
	Title       string       `yaml:"title,omitempty"`
	TitleEN     string       `yaml:"title_en,omitempty"`
	Points      []string     `yaml:"points,omitempty"`
	PointsEN    []string     `yaml:"points_en,omitempty"`
	Important   string       `yaml:"important,omitempty"`
	ImportantEN string       `yaml:"important_en,omitempty"`
	Images      []GuideImage `yaml:"images,omitempty"`
}

// GuideImage is a picture under static/, e.g. "guides/elcykel-batteri.jpg",
// and the words that describe it.
type GuideImage struct {
	File  string `yaml:"file,omitempty"`
	Alt   string `yaml:"alt,omitempty"`
	AltEN string `yaml:"alt_en,omitempty"`
}

// TitleFor is the guide's own title, or empty to let the page name it.
func (g Guide) TitleFor(lang string) string { return pick(lang, g.Title, g.TitleEN) }

func (st GuideStep) TitleFor(lang string) string { return pick(lang, st.Title, st.TitleEN) }
func (st GuideStep) ImportantFor(lang string) string {
	return pick(lang, st.Important, st.ImportantEN)
}

// PointsFor gives the step's points in one language, falling back as a whole:
// a half-translated list would mix two languages in one step.
func (st GuideStep) PointsFor(lang string) []string {
	if lang == "en" && len(st.PointsEN) > 0 {
		return st.PointsEN
	}
	if len(st.Points) > 0 {
		return st.Points
	}
	return st.PointsEN
}

func (im GuideImage) AltFor(lang string) string { return pick(lang, im.Alt, im.AltEN) }

// HasGuide reports whether the resource has a quick start worth showing.
func (r Resource) HasGuide() bool { return r.Guide != nil && len(r.Guide.Steps) > 0 }

// Active reports whether the resource should be offered for booking: it is
// turned on, and its category is not hidden.
func (r Resource) Active() bool { return r.On() && !r.categoryHidden }

// On reports whether the resource itself is turned on, whatever its category.
func (r Resource) On() bool { return r.Enabled == nil || *r.Enabled }

// CategoryHidden reports whether the resource is off the site because its
// whole category is hidden.
func (r Resource) CategoryHidden() bool { return r.categoryHidden }

// Open reports whether the house has started booking this thing through the
// site. A resource without an opening day always has.
func (r Resource) Open(now time.Time) bool { return r.opensAt.IsZero() || !now.Before(r.opensAt) }

// OpensAt is the day the resource opens, and whether it has one at all.
func (r Resource) OpensAt() (time.Time, bool) { return r.opensAt, !r.opensAt.IsZero() }

// Rules are the bookability parameters for one resource. Every field has a
// sensible default so a minimal config stays readable.
type Rules struct {
	Mode Mode `yaml:"mode,omitempty"`

	// --- hour mode ---
	// Durations are the offered lengths in hours, e.g. [1, 2, 4, 8]. They are
	// the one-click choices; see CustomDuration for anything in between.
	Durations []float64 `yaml:"durations,omitempty"`
	// CustomDuration lets a member type their own length instead of picking
	// one of Durations. It still has to fit MinDuration/MaxDuration, the
	// opening hours and the slot grid.
	CustomDuration bool `yaml:"custom_duration,omitempty"`
	// MinDurationMinutes and MaxDurationMinutes bound a typed-in length.
	// They default to the slot step and to the longest offered duration.
	MinDurationMinutes int `yaml:"min_duration_minutes,omitempty"`
	MaxDurationMinutes int `yaml:"max_duration_minutes,omitempty"`
	// SlotStepMinutes is the grid that start times snap to.
	SlotStepMinutes int `yaml:"slot_step_minutes,omitempty"`
	// OpenFrom/OpenTo bound the part of the day that can be booked ("06:00").
	OpenFrom string `yaml:"open_from,omitempty"`
	OpenTo   string `yaml:"open_to,omitempty"`

	// --- day mode ---
	MinDays  int    `yaml:"min_days,omitempty"`
	MaxDays  int    `yaml:"max_days,omitempty"`
	CheckIn  string `yaml:"check_in,omitempty"`
	CheckOut string `yaml:"check_out,omitempty"`

	// --- shared ---
	// BufferMinutes is mandatory free space kept between two bookings.
	BufferMinutes int `yaml:"buffer_minutes,omitempty"`
	// MaxAdvanceDays is how far into the future a booking may reach.
	MaxAdvanceDays int `yaml:"max_advance_days,omitempty"`
	// MinNoticeMinutes blocks bookings starting too soon from now.
	MinNoticeMinutes int `yaml:"min_notice_minutes,omitempty"`
	// MaxActivePerUser caps simultaneous upcoming bookings per member. 0 = no cap.
	MaxActivePerUser int `yaml:"max_active_per_user,omitempty"`
	// MaxHoursPerWeekPerUser caps booked hours in a rolling week. 0 = no cap.
	MaxHoursPerWeekPerUser float64 `yaml:"max_hours_per_week_per_user,omitempty"`
	// Caretakers lists the Mattermost usernames of the people who look after
	// the thing. Neither per-member cap applies to them, and they may block
	// off whole days for maintenance. Everything else — opening hours,
	// lengths, the buffer — still applies to their ordinary bookings.
	Caretakers []string `yaml:"caretakers,omitempty"`
	// NotifyCaretakers tells the caretakers in Mattermost whenever somebody
	// else books or cancels the thing. It is for what a caretaker has to
	// hand over: they hold the key to the cabinet it is locked in.
	NotifyCaretakers bool `yaml:"notify_caretakers,omitempty"`
	// RequireApproval is reserved for a future moderation step.
	RequireApproval bool `yaml:"require_approval,omitempty"`
}

// Caretaker reports whether a Mattermost username looks after this resource:
// exempt from the per-member caps, and allowed to block it off for maintenance.
func (ru Rules) Caretaker(username string) bool {
	username = member(username)
	if username == "" {
		return false
	}
	for _, u := range ru.Caretakers {
		if u == username {
			return true
		}
	}
	return false
}

// member normalizes a Mattermost username the way the store keys bookings:
// lower case, trimmed, without a leading @.
func member(username string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(username), "@"))
}

// Runtime holds the settings that come from the environment rather than YAML,
// because they are secrets or deployment specific.
type Runtime struct {
	ListenAddr    string
	ConfigPath    string
	DBPath        string
	BaseURL       string
	Password      string
	AdminPassword string
	// Superadmins are Mattermost usernames that may change everything,
	// including who else may change what, whatever the database says. It is
	// how the first superadmin gets in, and how nobody can be locked out by a
	// grant taken away by mistake.
	Superadmins []string
	// TestPassword is a third login for trying out what has not opened yet:
	// it books like the house password, and also sees every resource whose
	// opening day is still ahead. Empty turns it off.
	TestPassword  string
	SessionSecret []byte
	SessionMaxAge time.Duration
	Mattermost    MattermostSettings
	TrustProxy    bool
	// GuideSecrets are values a guide refers to as ${NAME} without the
	// configuration file having to hold them, such as the code to a lock.
	// Each comes from an environment variable called GUIDE_<NAME>.
	GuideSecrets map[string]string
	// Demo fills in throwaway passwords, seeds example bookings and shows a
	// banner saying so. Never enable it on a real deployment.
	Demo bool
}

// MattermostSettings configures the bot that notifies members and answers the
// booking form's user lookups.
type MattermostSettings struct {
	// URL is the Mattermost server, e.g. "https://chat.rudbeckia.nu".
	URL string
	// Token is the bot account's personal access token.
	Token string
	// Allow lists the usernames that may book at all. Empty means everyone in
	// the directory may book, which is where the house will end up; a short
	// list is how a rollout starts.
	Allow []string
}

// Enabled reports whether the bot can really reach Mattermost.
func (m MattermostSettings) Enabled() bool { return m.URL != "" && m.Token != "" }

// Allowed reports whether a Mattermost username may make bookings. With no
// allow list everyone may.
func (m MattermostSettings) Allowed(username string) bool {
	if len(m.Allow) == 0 {
		return true
	}
	username = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(username), "@")))
	for _, a := range m.Allow {
		if strings.ToLower(a) == username {
			return true
		}
	}
	return false
}

// AllowList is the allowed usernames as a readable list, for the pages and
// messages that have to explain the restriction.
func (m MattermostSettings) AllowList() string { return strings.Join(m.Allow, ", ") }

// Load reads and validates the YAML configuration at path.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := c.normalize(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) normalize() error {
	if c.Site.Title == "" {
		c.Site.Title = "Bokning"
	}
	if c.Site.Timezone == "" {
		c.Site.Timezone = "Europe/Stockholm"
	}
	if c.Site.Language == "" {
		c.Site.Language = "sv"
	}
	if c.Site.Language != "sv" && c.Site.Language != "en" {
		return fmt.Errorf(`site.language must be "sv" or "en", not %q`, c.Site.Language)
	}
	loc, err := time.LoadLocation(c.Site.Timezone)
	if err != nil {
		return fmt.Errorf("unknown timezone %q: %w", c.Site.Timezone, err)
	}
	c.location = loc

	seenCat := map[string]bool{}
	hiddenCat := map[string]bool{}
	for _, cat := range c.Categories {
		hiddenCat[cat.ID] = cat.Hidden
		if cat.ID == "" {
			return fmt.Errorf("category %q is missing an id", cat.Name)
		}
		if seenCat[cat.ID] {
			return fmt.Errorf("duplicate category id %q", cat.ID)
		}
		seenCat[cat.ID] = true
	}

	seenRes := map[string]bool{}
	for i := range c.Resources {
		r := &c.Resources[i]
		if r.ID == "" {
			return fmt.Errorf("resource %q is missing an id", r.Name)
		}
		if seenRes[r.ID] {
			return fmt.Errorf("duplicate resource id %q", r.ID)
		}
		seenRes[r.ID] = true
		if r.Category != "" && !seenCat[r.Category] {
			return fmt.Errorf("resource %q refers to unknown category %q", r.ID, r.Category)
		}
		r.categoryHidden = hiddenCat[r.Category]
		if r.Opens = strings.TrimSpace(r.Opens); r.Opens != "" {
			at, err := time.ParseInLocation("2006-01-02", r.Opens, loc)
			if err != nil {
				return fmt.Errorf("resource %q: opens %q is not a date like 2027-01-01", r.ID, r.Opens)
			}
			r.opensAt = at
		}
		if r.Guide != nil {
			for n, st := range r.Guide.Steps {
				if st.Title == "" && st.TitleEN == "" {
					return fmt.Errorf("resource %q: guide step %d has no title", r.ID, n+1)
				}
				for _, im := range st.Images {
					if im.File == "" || strings.Contains(im.File, "..") || strings.HasPrefix(im.File, "/") {
						return fmt.Errorf("resource %q: guide step %d: %q is not a file under static/", r.ID, n+1, im.File)
					}
				}
			}
		}
		if err := normalizeRules(r); err != nil {
			return fmt.Errorf("resource %q: %w", r.ID, err)
		}
	}
	return nil
}

func normalizeRules(r *Resource) error {
	ru := &r.Rules
	if ru.Mode == "" {
		ru.Mode = ModeHours
	}
	switch ru.Mode {
	case ModeHours:
		if len(ru.Durations) == 0 {
			ru.Durations = []float64{1, 2, 4, 8}
		}
		sort.Float64s(ru.Durations)
		for _, d := range ru.Durations {
			if d <= 0 {
				return fmt.Errorf("duration %v must be positive", d)
			}
		}
		if ru.SlotStepMinutes <= 0 {
			ru.SlotStepMinutes = 30
		}
		if ru.MinDurationMinutes <= 0 {
			ru.MinDurationMinutes = ru.SlotStepMinutes
		}
		if ru.MaxDurationMinutes <= 0 {
			// The longest one-click choice, so turning on custom_duration
			// alone never quietly widens what people may book.
			ru.MaxDurationMinutes = int(ru.Durations[len(ru.Durations)-1] * 60)
		}
		if ru.MaxDurationMinutes < ru.MinDurationMinutes {
			return fmt.Errorf("max_duration_minutes (%d) is smaller than min_duration_minutes (%d)",
				ru.MaxDurationMinutes, ru.MinDurationMinutes)
		}
		if ru.MinDurationMinutes%ru.SlotStepMinutes != 0 {
			return fmt.Errorf("min_duration_minutes (%d) must be a multiple of slot_step_minutes (%d)",
				ru.MinDurationMinutes, ru.SlotStepMinutes)
		}
		if ru.OpenFrom == "" {
			ru.OpenFrom = "00:00"
		}
		if ru.OpenTo == "" {
			ru.OpenTo = "24:00"
		}
		if _, err := ParseClock(ru.OpenFrom); err != nil {
			return fmt.Errorf("open_from: %w", err)
		}
		to, err := ParseClock(ru.OpenTo)
		if err != nil {
			return fmt.Errorf("open_to: %w", err)
		}
		from, _ := ParseClock(ru.OpenFrom)
		if to <= from {
			return fmt.Errorf("open_to (%s) must be after open_from (%s)", ru.OpenTo, ru.OpenFrom)
		}
	case ModeDays:
		if ru.MinDays <= 0 {
			ru.MinDays = 1
		}
		if ru.MaxDays <= 0 {
			ru.MaxDays = 14
		}
		if ru.MaxDays < ru.MinDays {
			return fmt.Errorf("max_days (%d) is smaller than min_days (%d)", ru.MaxDays, ru.MinDays)
		}
		if ru.CheckIn == "" {
			ru.CheckIn = "15:00"
		}
		if ru.CheckOut == "" {
			ru.CheckOut = "12:00"
		}
		if _, err := ParseClock(ru.CheckIn); err != nil {
			return fmt.Errorf("check_in: %w", err)
		}
		if _, err := ParseClock(ru.CheckOut); err != nil {
			return fmt.Errorf("check_out: %w", err)
		}
	default:
		return fmt.Errorf("unknown booking mode %q (use %q or %q)", ru.Mode, ModeHours, ModeDays)
	}
	for i, u := range ru.Caretakers {
		ru.Caretakers[i] = member(u)
		if ru.Caretakers[i] == "" {
			return fmt.Errorf("caretakers: entry %d is empty", i+1)
		}
	}
	if ru.MaxAdvanceDays <= 0 {
		ru.MaxAdvanceDays = 90
	}
	if ru.BufferMinutes < 0 {
		return fmt.Errorf("buffer_minutes cannot be negative")
	}
	return nil
}

// Location is the timezone every date and time is presented in.
func (c *Config) Location() *time.Location { return c.location }

// Resource looks up a resource by id.
func (c *Config) Resource(id string) (Resource, bool) {
	for _, r := range c.Resources {
		if r.ID == id {
			return r, true
		}
	}
	return Resource{}, false
}

// Category looks up a category by id.
func (c *Config) Category(id string) (Category, bool) {
	for _, cat := range c.Categories {
		if cat.ID == id {
			return cat, true
		}
	}
	return Category{}, false
}

// Group is a category together with the resources that belong to it.
type Group struct {
	Category  Category
	Resources []Resource
}

// Grouped returns active resources bucketed by category, in config order.
// Resources without a category end up in a trailing group the page names.
func (c *Config) Grouped() []Group { return c.GroupedWhere(nil) }

// GroupedWhere is Grouped narrowed to the resources keep says yes to. A nil
// keep takes every active resource.
func (c *Config) GroupedWhere(keep func(Resource) bool) []Group {
	groups := make([]Group, 0, len(c.Categories)+1)
	index := map[string]int{}
	for _, cat := range c.Categories {
		index[cat.ID] = len(groups)
		groups = append(groups, Group{Category: cat})
	}
	var loose []Resource
	for _, r := range c.Resources {
		if !r.Active() || (keep != nil && !keep(r)) {
			continue
		}
		if i, ok := index[r.Category]; ok {
			groups[i].Resources = append(groups[i].Resources, r)
			continue
		}
		loose = append(loose, r)
	}
	out := groups[:0]
	for _, g := range groups {
		if len(g.Resources) > 0 {
			out = append(out, g)
		}
	}
	if len(loose) > 0 {
		// The name is left to the page, which has both languages.
		out = append(out, Group{Category: Category{ID: "ovrigt"}, Resources: loose})
	}
	return out
}

// ParseClock parses "HH:MM" into minutes since midnight. "24:00" is accepted
// and means end of day.
func ParseClock(s string) (int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	if h < 0 || h > 24 || m < 0 || m > 59 || (h == 24 && m != 0) {
		return 0, fmt.Errorf("%q is out of range", s)
	}
	return h*60 + m, nil
}

// FormatClock renders minutes since midnight as "HH:MM".
func FormatClock(minutes int) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}
