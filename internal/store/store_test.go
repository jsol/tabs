package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jsol/tabs/internal/db"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "tabs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return New(conn)
}

func TestImport(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	// Chords as an object (the old API) or as the JSON text MySQL stored,
	// empty, or missing; a tab without an ID gets one.
	n, err := s.Import(ctx, strings.NewReader(`[
	 {"uuid":"a","title":"One","progression":"E3 A3","chords":{"0":"Am"}},
	 {"uuid":"b","title":"Two","progression":"E3","chords":"{\"0\":\"C\",\"1\":\"\"}"},
	 {"uuid":"c","title":"Three","progression":"E3","chords":""},
	 {"title":"Four","progression":"E3"}]`))
	if err != nil || n != 4 {
		t.Fatalf("import: %d %v", n, err)
	}
	tabs, _ := s.Export(ctx)
	got := map[string]string{}
	for _, tb := range tabs {
		got[tb.Title] = tb.UUID + " " + string(tb.Chords)
	}
	if got["One"] != `a {"0":"Am"}` || got["Two"] != `b {"0":"C"}` || got["Three"] != `c {}` || len(got["Four"]) != 36+3 {
		t.Errorf("imported %v", got)
	}

	// Importing again replaces by ID; a bad tab stops the whole import.
	_, err = s.Import(ctx, strings.NewReader(`[{"uuid":"a","title":"One again","progression":"E3"},
	 {"uuid":"x","title":"Bad","progression":"E3 Q3"}]`))
	if err == nil || !strings.Contains(err.Error(), `tab 2 ("Bad")`) {
		t.Fatalf("bad import: %v", err)
	}
	if tb, _ := s.Get(ctx, "a"); tb.Title != "One" {
		t.Errorf("a failed import changed a tab: %+v", tb)
	}
	if _, err := s.Import(ctx, strings.NewReader(`[{"uuid":"a","title":"One again","progression":"E3"}]`)); err != nil {
		t.Fatal(err)
	}
	if tb, _ := s.Get(ctx, "a"); tb.Title != "One again" {
		t.Errorf("re-import: %+v", tb)
	}
	if tabs, _ := s.Export(ctx); len(tabs) != 4 {
		t.Errorf("re-import added tabs: %d", len(tabs))
	}
	if _, err := s.Import(ctx, strings.NewReader(`{"not":"a list"}`)); err == nil {
		t.Error("accepted an object")
	}
}

func TestNewID(t *testing.T) {
	a, b := NewID(), NewID()
	if a == b || len(a) != 36 || a[14] != '4' || !strings.ContainsRune("89ab", rune(a[19])) {
		t.Errorf("NewID: %s %s", a, b)
	}
}

func TestReopen(t *testing.T) {
	// The schema is applied once; opening again keeps the data.
	path := filepath.Join(t.TempDir(), "tabs.db")
	ctx := context.Background()
	conn, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(conn).Import(ctx, strings.NewReader(`[{"uuid":"a","title":"One","progression":"E3"}]`)); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	conn, err = db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if tb, err := New(conn).Get(ctx, "a"); err != nil || tb.Title != "One" {
		t.Errorf("after reopening: %+v %v", tb, err)
	}
}
