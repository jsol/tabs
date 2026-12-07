package web

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jsol/tabs/internal/db"
)

const (
	sessionCookie   = "tabs_session"
	sessionDuration = 180 * 24 * time.Hour
)

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// editing reports whether editing is turned on (a password is configured).
func (s *Server) editing() bool { return len(s.editPassword) > 0 }

// loggedIn reports whether the request has a valid editor session.
func (s *Server) loggedIn(r *http.Request) bool {
	if !s.editing() {
		return false
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return false
	}
	n, err := s.store.Q.SessionValid(r.Context(), db.SessionValidParams{TokenHash: tokenHash(c.Value), Now: s.now().Unix()})
	if err != nil {
		log.Printf("error: checking session: %v", err)
	}
	return err == nil && n > 0
}

// requireEditor lets only logged-in editors through; others are sent to the
// login page (and back afterwards).
func (s *Server) requireEditor(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !s.editing():
			s.editingOff(w, r)
		case !s.loggedIn(r):
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
				return
			}
			s.message(w, r, http.StatusForbidden, "Logged out", "Log in and try again.")
		default:
			h(w, r)
		}
	}
}

func (s *Server) editingOff(w http.ResponseWriter, r *http.Request) {
	s.message(w, r, http.StatusForbidden, "Editing is turned off",
		"No edit password is configured on the server, so tabs can only be viewed.")
}

// safeNext keeps redirects after login on this site.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/edit"
	}
	return next
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if !s.editing() {
		s.editingOff(w, r)
		return
	}
	s.render(w, r, http.StatusOK, "login", map[string]any{"Next": safeNext(r.FormValue("next"))})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.editing() {
		s.editingOff(w, r)
		return
	}
	next := safeNext(r.FormValue("next"))
	if !s.checkPassword(r.FormValue("password")) {
		s.render(w, r, http.StatusUnauthorized, "login", map[string]any{"Next": next, "Error": "Wrong password."})
		return
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := s.now().Add(sessionDuration)
	if err := s.store.Q.CreateSession(r.Context(), db.CreateSessionParams{TokenHash: tokenHash(token), ExpiresAt: expires.Unix()}); err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureRequest(r),
	})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// checkPassword compares in constant time (via hashes of equal length);
// guesses are taken one at a time and a wrong one takes failDelay.
func (s *Server) checkPassword(password string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	a := sha256.Sum256([]byte(password))
	b := sha256.Sum256(s.editPassword)
	if subtle.ConstantTimeCompare(a[:], b[:]) == 1 {
		return true
	}
	time.Sleep(s.failDelay)
	return false
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.store.Q.DeleteSession(r.Context(), tokenHash(c.Value)); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureRequest(r)})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// secureRequest: behind Caddy the connection is HTTPS even though this
// process only sees a Unix socket. Only the proxy can reach the socket, so
// its header is trusted.
func secureRequest(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
