package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/jsol/tabs/internal/db"
	"github.com/jsol/tabs/internal/music"
	"github.com/jsol/tabs/internal/store"
)

// tabView is what the "tab" template shows.
type tabView struct {
	music.Layout
	Cursor int // the editor's position; -1 in the viewer
}

// Common is what both the viewer and the editor show: the list of tabs and
// the instrument and transposition menus.
type Common struct {
	Titles      []db.ListTitlesRow
	View        view
	Instruments []music.Instrument
	Octaves     []int
	Shifts      []int
	Editing     bool // an edit password is configured
	LoggedIn    bool
}

func (s *Server) common(r *http.Request) (Common, error) {
	titles, err := s.store.Q.ListTitles(r.Context())
	return Common{Titles: titles, View: viewFrom(r), Instruments: music.Instruments,
		Octaves: octaveChoices, Shifts: shiftChoices, Editing: s.editing(), LoggedIn: s.loggedIn(r)}, err
}

// viewPage shows a tab, transposed for an instrument: GET /?tab=ID.
func (s *Server) viewPage(w http.ResponseWriter, r *http.Request) {
	c, err := s.common(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data := struct {
		Common
		Tab      db.Tab
		NotFound bool
		Shown    tabView
	}{Common: c}
	status := http.StatusOK
	if id := r.FormValue("tab"); id != "" {
		t, err := s.store.Get(r.Context(), id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			data.NotFound, status = true, http.StatusNotFound
		case err != nil:
			s.fail(w, r, err)
			return
		default:
			data.Tab = t
			chords, _ := music.ParseChords(t.Chords) // checked when saved
			data.Shown = tabView{Layout: music.Render(music.Parse(t.Progression), chords, c.View.options()), Cursor: -1}
		}
	}
	s.render(w, r, status, "view", data)
}

// editState is the editor's starting point for app.js.
type editState struct {
	Progression []string     `json:"progression"`
	Chords      music.Chords `json:"chords"`
}

type editData struct {
	Common
	ID     string // empty for a new tab
	Title  string
	Notes  string // the progression as text, a line per line of music
	State  editState
	Shown  tabView
	Done   string // "saved", "deleted"
	Error  string
	Status int
}

// editPage is the editor: GET /edit (a new tab) or /edit?tab=ID.
func (s *Server) editPage(w http.ResponseWriter, r *http.Request) {
	c, err := s.common(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := editData{Common: c, State: editState{Progression: []string{}, Chords: music.Chords{}}}
	if id := r.FormValue("tab"); id != "" {
		t, err := s.store.Get(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		d.ID, d.Title = t.ID, t.Title
		chords, _ := music.ParseChords(t.Chords)
		d.State = editState{Progression: music.Parse(t.Progression), Chords: chords}
	}
	switch done := r.FormValue("done"); done {
	case "saved", "deleted":
		d.Done = done
	}
	s.showEditor(w, r, http.StatusOK, d)
}

func (s *Server) showEditor(w http.ResponseWriter, r *http.Request, status int, d editData) {
	d.Notes = notesText(d.State.Progression)
	d.Shown = tabView{Layout: music.Render(d.State.Progression, d.State.Chords, d.View.options()), Cursor: len(d.State.Progression)}
	s.render(w, r, status, "edit", d)
}

// notesText is the progression as the editor's text box shows it: a line
// of text per line of music.
func notesText(tokens []string) string {
	var out []byte
	for i, t := range tokens {
		if i > 0 {
			if tokens[i-1] == music.NewLine {
				out = append(out, '\n')
			} else {
				out = append(out, ' ')
			}
		}
		out = append(out, t...)
	}
	return string(out)
}

// saveTab: POST /tabs (new) or /tabs/{id}. On a problem the editor is shown
// again with what was sent, so nothing typed is lost.
func (s *Server) saveTab(w http.ResponseWriter, r *http.Request) {
	if !s.editing() {
		s.editingOff(w, r)
		return
	}
	c, err := s.common(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := r.PathValue("id")
	t, err := store.Check(r.FormValue("title"), r.FormValue("notes"), r.FormValue("chords"))
	again := func(status int, msg string) {
		chords := t.Chords
		if chords == nil { // unreadable: keep whatever can be read
			chords, _ = music.ParseChords(r.FormValue("chords"))
			if chords == nil {
				chords = music.Chords{}
			}
		}
		prog := t.Progression
		if prog == nil {
			prog = []string{}
		}
		s.showEditor(w, r, status, editData{Common: c, ID: id, Title: r.FormValue("title"),
			State: editState{Progression: prog, Chords: chords}, Error: msg})
	}
	var inputErr store.InputError
	switch {
	case !s.loggedIn(r):
		again(http.StatusForbidden, "You are not logged in (any more). Log in in another tab, then save again.")
		return
	case errors.As(err, &inputErr):
		again(http.StatusBadRequest, inputErr.Error())
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	if id == "" {
		id, err = s.store.Create(r.Context(), t)
	} else {
		err = s.store.Update(r.Context(), id, t)
	}
	if errors.Is(err, store.ErrNotFound) {
		id = ""
		again(http.StatusNotFound, "This tab was deleted meanwhile. Save it again to keep it as a new tab.")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	target := "/edit?tab=" + id + "&done=saved"
	if q := c.View.query(); q != "" {
		target += "&" + q
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) deleteTab(w http.ResponseWriter, r *http.Request) {
	err := s.store.Delete(r.Context(), r.PathValue("id"))
	if err != nil && !errors.Is(err, store.ErrNotFound) { // already gone: fine
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/edit?done=deleted", http.StatusSeeOther)
}

// renderTab lays out the editor's progression: POST /render with notes,
// chords (JSON), instrument, octave, shift and pos (the cursor).
func (s *Server) renderTab(w http.ResponseWriter, r *http.Request) {
	chords, err := music.ParseChords(r.FormValue("chords"))
	if err != nil {
		chords = music.Chords{}
	}
	tv := tabView{Layout: music.Render(music.Parse(r.FormValue("notes")), chords, viewFrom(r).options()), Cursor: -1}
	if pos, err := strconv.Atoi(r.FormValue("pos")); err == nil {
		tv.Cursor = pos
	}
	s.fragment(w, r, "edit", "tab", tv)
}

// exportAll: GET /v1/tab, every tab as the old app's API sent them (also
// the import format).
func (s *Server) exportAll(w http.ResponseWriter, r *http.Request) {
	tabs, err := s.store.Export(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, tabs)
}

// exportOne: GET /v1/tab/{id}, a list of one like the old API.
func (s *Server) exportOne(w http.ResponseWriter, r *http.Request) {
	t, err := s.store.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, []store.OldTab{})
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, []store.OldTab{store.ExportTab(t)})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(v)
}
