package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/auth"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/config"
)

// A resource can carry an opening day: the first day the house books it
// through the site. Until then it is kept from the start page, its own pages
// and the calendar feeds for everybody but the test login, which sees it and
// books it as if the day had come. That is how something new is tried out for
// real, on the real site, without being offered to the whole house early.

// opened reports whether a resource's opening day is no obstacle: it has come,
// the viewer previews, or this is the demo, where everything is on show.
func (s *Server) opened(preview bool, res config.Resource) bool {
	return preview || s.rt.Demo || res.Open(s.now())
}

// lookup finds a resource by id for somebody with this role. A resource that
// has not opened to them is reported exactly like one that does not exist.
func (s *Server) lookup(role auth.Role, id string) (config.Resource, bool) {
	res, ok := s.conf().Resource(id)
	if !ok || !s.opened(role.Preview(), res) {
		return config.Resource{}, false
	}
	return res, true
}

// feedKey is what a calendar application shows instead of a password. A
// calendar subscribes with a bare address and cannot log in, so the address
// carries a key derived from the session secret: it changes when the house
// password does, like every session. The preview key also opens what the test
// login sees, and is its own value so handing out the ordinary address never
// hands out more than the house password would.
func (s *Server) feedKey(preview bool) string {
	label := "calendar-feed"
	if preview {
		label = "calendar-feed-preview"
	}
	mac := hmac.New(sha256.New, s.rt.SessionSecret)
	mac.Write([]byte(label))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:24]
}

// feedURL is the full address of a feed, key included, ready to paste into a
// calendar application.
func (s *Server) feedURL(role auth.Role, path string) string {
	return s.rt.BaseURL + path + "?k=" + s.feedKey(role.Preview())
}

// feedAccess lets a feed request through on a key in the address or on an
// ordinary session, and reports whether it previews. When it returns false
// the response has already been written.
func (s *Server) feedAccess(w http.ResponseWriter, r *http.Request) (preview, ok bool) {
	if k := r.URL.Query().Get("k"); k != "" {
		same := func(want string) bool { return subtle.ConstantTimeCompare([]byte(k), []byte(want)) == 1 }
		switch {
		case s.guard.HasTester() && same(s.feedKey(true)):
			return true, true
		case same(s.feedKey(false)):
			return false, true
		}
		http.Error(w, "unknown calendar key", http.StatusForbidden)
		return false, false
	}
	role := s.guard.Role(r)
	if !role.LoggedIn() {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return false, false
	}
	return role.Preview(), true
}
