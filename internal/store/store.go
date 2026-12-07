// Package store keeps tabs in the database: checking what an editor saves,
// and importing and exporting the old app's JSON.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jsol/tabs/internal/db"
	"github.com/jsol/tabs/internal/music"
)

// ErrNotFound: no tab with that ID.
var ErrNotFound = errors.New("no such tab")

// InputError is a problem with what the user entered, shown to them.
type InputError string

func (e InputError) Error() string { return string(e) }

const maxTitle = 256 // as the old database column

// Store is the tabs database.
type Store struct {
	DB  *sql.DB
	Q   *db.Queries
	Now func() time.Time
}

// New wraps an open database.
func New(conn *sql.DB) *Store { return &Store{DB: conn, Q: db.New(conn), Now: time.Now} }

// Tab is a tab ready to store.
type Tab struct {
	Title       string
	Progression []string
	Chords      music.Chords
}

// Check parses and checks what an editor sent: a title, the notes as text
// (any whitespace between them) and the chords as JSON.
func Check(title, notes, chords string) (Tab, error) {
	t := Tab{Title: strings.TrimSpace(title), Progression: music.Parse(notes)}
	switch {
	case t.Title == "":
		return t, InputError("The tab needs a title.")
	case utf8.RuneCountInString(t.Title) > maxTitle:
		return t, InputError(fmt.Sprintf("The title is too long (at most %d characters).", maxTitle))
	case len(t.Progression) == 0:
		return t, InputError("The tab has no notes.")
	}
	if bad, ok := music.CheckTokens(t.Progression); !ok {
		return t, InputError(fmt.Sprintf("%q is not a note. Write notes like E3, C#4 or A3+C4, - for a pause and | for a new line.", bad))
	}
	c, err := music.ParseChords(chords)
	if err != nil {
		return t, InputError("The chords could not be read.")
	}
	t.Chords = c.Clean(len(t.Progression))
	return t, nil
}

// Create stores a new tab and returns its ID.
func (s *Store) Create(ctx context.Context, t Tab) (string, error) {
	id := NewID()
	err := s.Q.CreateTab(ctx, db.CreateTabParams{ID: id, Title: t.Title, Progression: music.Format(t.Progression),
		Chords: t.Chords.JSON(), Now: s.Now().Unix()})
	return id, err
}

// Update replaces a tab.
func (s *Store) Update(ctx context.Context, id string, t Tab) error {
	n, err := s.Q.UpdateTab(ctx, db.UpdateTabParams{ID: id, Title: t.Title, Progression: music.Format(t.Progression),
		Chords: t.Chords.JSON(), Now: s.Now().Unix()})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	return err
}

// Delete removes a tab.
func (s *Store) Delete(ctx context.Context, id string) error {
	n, err := s.Q.DeleteTab(ctx, id)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	return err
}

// Get returns a tab.
func (s *Store) Get(ctx context.Context, id string) (db.Tab, error) {
	t, err := s.Q.GetTab(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return t, err
}

// OldTab is a tab as the old app's API (GET /v1/tab) sent it, which is also
// the import and export format.
type OldTab struct {
	UUID        string          `json:"uuid"`
	Title       string          `json:"title"`
	Progression string          `json:"progression"`
	Chords      json.RawMessage `json:"chords"` // an object, or the same as a JSON string
}

// Export returns every tab in the old API's format.
func (s *Store) Export(ctx context.Context) ([]OldTab, error) {
	rows, err := s.Q.ListTabs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]OldTab, 0, len(rows))
	for _, r := range rows {
		out = append(out, ExportTab(r))
	}
	return out, nil
}

// ExportTab converts one stored tab.
func ExportTab(r db.Tab) OldTab {
	chords := json.RawMessage(r.Chords)
	if !json.Valid(chords) {
		chords = json.RawMessage("{}")
	}
	return OldTab{UUID: r.ID, Title: r.Title, Progression: r.Progression, Chords: chords}
}

// Import reads a JSON array of tabs in the old API's format and stores
// them, replacing tabs with the same ID. All or nothing.
func (s *Store) Import(ctx context.Context, r io.Reader) (int, error) {
	var in []OldTab
	dec := json.NewDecoder(r)
	if err := dec.Decode(&in); err != nil {
		return 0, fmt.Errorf("reading the tabs: %w", err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	q := s.Q.WithTx(tx)
	for i, o := range in {
		chords := string(o.Chords)
		var asString string
		if json.Unmarshal(o.Chords, &asString) == nil { // stored as text in MySQL
			chords = asString
		}
		if chords == "null" {
			chords = ""
		}
		t, err := Check(o.Title, o.Progression, chords)
		if err != nil {
			return 0, fmt.Errorf("tab %d (%q): %w", i+1, o.Title, err)
		}
		id := strings.TrimSpace(o.UUID)
		if id == "" {
			id = NewID()
		}
		if err := q.UpsertTab(ctx, db.UpsertTabParams{ID: id, Title: t.Title, Progression: music.Format(t.Progression),
			Chords: t.Chords.JSON(), Now: s.Now().Unix()}); err != nil {
			return 0, fmt.Errorf("tab %d (%q): %w", i+1, o.Title, err)
		}
	}
	return len(in), tx.Commit()
}

// NewID returns a random (version 4) UUID, like the old app's.
func NewID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails (crypto/rand panics instead)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
