// Package auth implements the house's shared-password gate. There are no user
// accounts: one password lets a member in, an optional second one unlocks the
// admin view, and an optional third is for trying out what has not opened yet.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Role is what a session is allowed to do.
type Role string

const (
	RoleNone   Role = ""
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
	// RoleTester books like a member and also sees the resources whose
	// opening day is still ahead.
	RoleTester Role = "tester"
)

// Admin reports whether the role may see every booking.
func (r Role) Admin() bool { return r == RoleAdmin }

// LoggedIn reports whether the role passed the password gate.
func (r Role) LoggedIn() bool { return r == RoleMember || r == RoleAdmin || r == RoleTester }

// Preview reports whether the role sees resources before they open.
func (r Role) Preview() bool { return r == RoleTester }

const (
	sessionCookie = "rb_session"
	identCookie   = "rb_ident"
)

// Guard validates passwords and issues session cookies.
type Guard struct {
	password      string
	adminPassword string
	testPassword  string
	secret        []byte
	maxAge        time.Duration
	secure        bool
}

// New builds a Guard. secure marks cookies Secure, which is right behind HTTPS.
func New(password, adminPassword string, secret []byte, maxAge time.Duration, secure bool) *Guard {
	return &Guard{password: password, adminPassword: adminPassword, secret: secret, maxAge: maxAge, secure: secure}
}

// WithTester turns on the test login. An empty password leaves it off.
func (g *Guard) WithTester(password string) *Guard {
	g.testPassword = password
	return g
}

// HasTester reports whether a test password was configured at all.
func (g *Guard) HasTester() bool { return g.testPassword != "" }

// HasAdmin reports whether an admin password was configured at all.
func (g *Guard) HasAdmin() bool { return g.adminPassword != "" }

// Check returns the role a password grants, or RoleNone.
func (g *Guard) Check(password string) Role {
	// Compare all of them every time so timing does not reveal which matched.
	tester := g.testPassword != "" && subtle.ConstantTimeCompare([]byte(password), []byte(g.testPassword)) == 1
	admin := g.adminPassword != "" && subtle.ConstantTimeCompare([]byte(password), []byte(g.adminPassword)) == 1
	member := subtle.ConstantTimeCompare([]byte(password), []byte(g.password)) == 1
	switch {
	case admin:
		return RoleAdmin
	case member:
		return RoleMember
	case tester:
		return RoleTester
	default:
		return RoleNone
	}
}

// Issue writes the session cookie for a role.
func (g *Guard) Issue(w http.ResponseWriter, role Role) {
	exp := time.Now().Add(g.maxAge)
	value := g.sign(string(role), exp)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(g.maxAge.Seconds()),
		HttpOnly: true,
		Secure:   g.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// Clear removes the session cookie.
func (g *Guard) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   g.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// Role reads and verifies the session cookie on a request.
func (g *Guard) Role(r *http.Request) Role {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return RoleNone
	}
	role, ok := g.verify(c.Value)
	if !ok {
		return RoleNone
	}
	switch Role(role) {
	case RoleAdmin:
		// An admin session is void if the admin password was removed.
		if g.adminPassword == "" {
			return RoleNone
		}
		return RoleAdmin
	case RoleMember:
		return RoleMember
	case RoleTester:
		// Taking the test password away ends the test sessions with it.
		if g.testPassword == "" {
			return RoleNone
		}
		return RoleTester
	}
	return RoleNone
}

func (g *Guard) sign(payload string, exp time.Time) string {
	body := payload + "." + strconv.FormatInt(exp.Unix(), 10)
	mac := hmac.New(sha256.New, g.secret)
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (g *Guard) verify(value string) (string, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return "", false
	}
	body := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, g.secret)
	mac.Write([]byte(body))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(want), []byte(parts[2])) != 1 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().After(time.Unix(exp, 0)) {
		return "", false
	}
	return parts[0], true
}

// Identity is the member's own details, remembered in a cookie so the booking
// form comes pre-filled. It is a convenience, never a permission.
type Identity struct {
	Name      string
	Apartment string
	// MMUsername and MMUserID are the member's Mattermost account, which is
	// how the booking system knows who someone is and how to reach them.
	MMUsername string
	MMUserID   string
	Phone      string
}

// Empty reports whether nothing is remembered.
func (i Identity) Empty() bool { return i.Name == "" && i.MMUsername == "" }

// RememberIdentity stores the member's details in a signed cookie.
func (g *Guard) RememberIdentity(w http.ResponseWriter, id Identity) {
	raw := strings.Join([]string{
		base64.RawURLEncoding.EncodeToString([]byte(id.Name)),
		base64.RawURLEncoding.EncodeToString([]byte(id.Apartment)),
		base64.RawURLEncoding.EncodeToString([]byte(id.MMUsername)),
		base64.RawURLEncoding.EncodeToString([]byte(id.MMUserID)),
		base64.RawURLEncoding.EncodeToString([]byte(id.Phone)),
	}, "~")
	exp := time.Now().Add(365 * 24 * time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name:     identCookie,
		Value:    g.sign(raw, exp),
		Path:     "/",
		Expires:  exp,
		MaxAge:   365 * 24 * 3600,
		HttpOnly: true,
		Secure:   g.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// Identity reads the remembered member details.
func (g *Guard) Identity(r *http.Request) Identity {
	c, err := r.Cookie(identCookie)
	if err != nil {
		return Identity{}
	}
	raw, ok := g.verify(c.Value)
	if !ok {
		return Identity{}
	}
	parts := strings.Split(raw, "~")
	// Cookies written before the Mattermost switch had four parts and an
	// e-mail address where the account now goes. There is nothing to salvage,
	// so they are simply forgotten.
	if len(parts) != 5 {
		return Identity{}
	}
	dec := func(s string) string {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			return ""
		}
		return string(b)
	}
	return Identity{
		Name:       dec(parts[0]),
		Apartment:  dec(parts[1]),
		MMUsername: dec(parts[2]),
		MMUserID:   dec(parts[3]),
		Phone:      dec(parts[4]),
	}
}

// Token returns a random URL-safe token, used for cancel links.
func Token() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failing is fatal for anything security related.
		panic(fmt.Sprintf("crypto/rand unavailable: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// ID returns a random identifier for a booking.
func ID() string {
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand unavailable: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// --- admins ------------------------------------------------------------------
//
// The house password says somebody lives here; it does not say who. Looking
// after the bikes, the tools or the guest rooms is given to named people, so
// an admin logs in as themselves: with a one-time link the house's Mattermost
// bot sends to their own account. The session that link opens is a cookie of
// its own, shorter-lived than the house one, carrying the Mattermost username.
// What that username may do is looked up on every request, so taking a grant
// away needs no logout.

const adminCookie = "rb_admin"

// AdminSessionLength is how long an admin stays logged in.
const AdminSessionLength = 12 * time.Hour

// IssueAdmin logs an admin in as a Mattermost username.
func (g *Guard) IssueAdmin(w http.ResponseWriter, username string) {
	exp := time.Now().Add(AdminSessionLength)
	// The username goes in encoded: Mattermost allows dots in it, and the
	// signed value is split on dots.
	payload := "admin~" + base64.RawURLEncoding.EncodeToString([]byte(username))
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookie,
		Value:    g.sign(payload, exp),
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(AdminSessionLength.Seconds()),
		HttpOnly: true,
		Secure:   g.secure,
		// Lax, like the house session: a form posted from another site
		// arrives without it.
		SameSite: http.SameSiteLaxMode,
	})
}

// AdminUser is the username of the logged-in admin, or "".
func (g *Guard) AdminUser(r *http.Request) string {
	c, err := r.Cookie(adminCookie)
	if err != nil {
		return ""
	}
	payload, ok := g.verify(c.Value)
	if !ok {
		return ""
	}
	enc, ok := strings.CutPrefix(payload, "admin~")
	if !ok {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return ""
	}
	return string(b)
}

// ClearAdmin logs the admin out, leaving the house session as it was.
func (g *Guard) ClearAdmin(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   g.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// HashToken is what is stored for a one-time login link: never the link.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
