// Package web is the tabs web interface: a viewer anyone can use, and an
// editor behind a password. Server-rendered templates; the editor's
// fretboard and keyboard handling are in static/app.js.
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jsol/tabs/internal/music"
	"github.com/jsol/tabs/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Server serves the web interface.
type Server struct {
	store *store.Store
	// editPassword guards the editor; empty turns editing off.
	editPassword []byte
	pages        map[string]*template.Template
	now          func() time.Time
	// loginMu makes password guesses one at a time, each failure taking a
	// second.
	loginMu   sync.Mutex
	failDelay time.Duration
}

var pageNames = []string{"view", "edit", "login", "message"}

// New creates the server. An empty editPassword turns editing off.
func New(st *store.Store, editPassword []byte) (*Server, error) {
	funcs := template.FuncMap{
		// A static file's address with this release's version: browsers
		// cache it, and a new release gets a new address.
		"asset": func(name string) string { return "/static/" + name + "?v=" + staticVersion },
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		// The neck: frets 0–12, and the note at a fret of an open string.
		"frets": func() []int { return []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} },
		"fret":  func(p music.Pitch, n int) music.Pitch { return p + music.Pitch(n) },
		"signed": func(n int) string {
			if n > 0 {
				return "+" + strconv.Itoa(n)
			}
			return strconv.Itoa(n)
		},
	}
	layout, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html")
	if err != nil {
		return nil, err
	}
	s := &Server{store: st, editPassword: editPassword, pages: map[string]*template.Template{}, now: time.Now, failDelay: time.Second}
	for _, name := range pageNames {
		t, err := template.Must(layout.Clone()).ParseFS(templateFS, "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	return s, nil
}

// Handler returns the HTTP handler with all routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(365*24*time.Hour, http.FileServerFS(static))))

	mux.HandleFunc("GET /{$}", s.viewPage)
	mux.HandleFunc("POST /render", s.renderTab)
	mux.HandleFunc("GET /v1/tab", s.exportAll)
	mux.HandleFunc("GET /v1/tab/{id}", s.exportOne)

	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)

	mux.HandleFunc("GET /edit", s.requireEditor(s.editPage))
	mux.HandleFunc("POST /tabs", s.saveTab)
	mux.HandleFunc("POST /tabs/{id}", s.saveTab)
	mux.HandleFunc("POST /tabs/{id}/delete", s.requireEditor(s.deleteTab))

	// Refuses cross-site POSTs (Sec-Fetch-Site / Origin), so another site
	// cannot make a logged-in editor's browser change tabs.
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Cross-site request refused", http.StatusForbidden)
	}))
	return s.recoverer(securityHeaders(csrf.Handler(mux)))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
			"frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// cacheFor marks responses as cacheable: static files are linked with
// their checksum ({{asset}}), so a release gets new addresses.
func cacheFor(d time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d, immutable", int(d.Seconds())))
		next.ServeHTTP(w, r)
	})
}

// recoverer turns a panic into a 500 and a log line.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				log.Printf("error: %s %s: panic: %v", r.Method, r.URL.Path, rec)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// render writes a full page.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	s.execute(w, r, status, page, "layout.html", data)
}

// fragment writes one named template from a page.
func (s *Server) fragment(w http.ResponseWriter, r *http.Request, page, name string, data any) {
	s.execute(w, r, http.StatusOK, page, name, data)
}

func (s *Server) execute(w http.ResponseWriter, r *http.Request, status int, page, name string, data any) {
	var buf strings.Builder
	if err := s.pages[page].ExecuteTemplate(&buf, name, data); err != nil {
		s.fail(w, r, fmt.Errorf("template %s/%s: %w", page, name, err))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	// Pages change whenever someone saves a tab.
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(status)
	fmt.Fprint(w, buf.String())
}

// fail logs an error and answers 500 without revealing details.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("error: %s %s: %v", r.Method, r.URL.Path, err)
	http.Error(w, "Something went wrong. Please try again.", http.StatusInternalServerError)
}

func (s *Server) message(w http.ResponseWriter, r *http.Request, status int, title, text string) {
	s.render(w, r, status, "message", map[string]string{"Title": title, "Text": text})
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.message(w, r, http.StatusNotFound, "Not found", "That tab does not exist (any more).")
}

// staticVersion is a checksum of the static files.
var staticVersion = func() string {
	h := sha256.New()
	fs.WalkDir(staticFS, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := staticFS.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s %d\n", path, len(data))
		h.Write(data)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:16]
}()

// view is how a tab is shown: instrument and transposition, from the query
// or a form. Out-of-range values fall back to the defaults.
type view struct {
	Instrument music.Instrument
	Octave     int // -2..+2
	Shift      int // semitones, -5..+6
}

var (
	octaveChoices = []int{-2, -1, 0, 1, 2}
	shiftChoices  = []int{-5, -4, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6}
)

func viewFrom(r *http.Request) view {
	v := view{Instrument: music.InstrumentNamed(r.FormValue("instrument"))}
	if n, err := strconv.Atoi(r.FormValue("octave")); err == nil && n >= -2 && n <= 2 {
		v.Octave = n
	}
	if n, err := strconv.Atoi(r.FormValue("shift")); err == nil && n >= -5 && n <= 6 {
		v.Shift = n
	}
	return v
}

func (v view) options() music.Options {
	return music.Options{Instrument: v.Instrument, Octaves: v.Octave, Semitones: v.Shift}
}

// query is the view as URL parameters (defaults left out).
func (v view) query() string {
	var parts []string
	if v.Instrument.Name != music.Instruments[0].Name {
		parts = append(parts, "instrument="+v.Instrument.Name)
	}
	if v.Octave != 0 {
		parts = append(parts, "octave="+strconv.Itoa(v.Octave))
	}
	if v.Shift != 0 {
		parts = append(parts, "shift="+strconv.Itoa(v.Shift))
	}
	return strings.Join(parts, "&")
}
