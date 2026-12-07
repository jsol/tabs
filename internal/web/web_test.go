package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jsol/tabs/internal/db"
	"github.com/jsol/tabs/internal/store"
)

const password = "correct horse battery"

type env struct {
	t     *testing.T
	store *store.Store
	ts    *httptest.Server
}

func newEnv(t *testing.T, pw string) *env {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "tabs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	srv, err := New(st, []byte(pw))
	if err != nil {
		t.Fatal(err)
	}
	srv.failDelay = 0
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &env{t: t, store: st, ts: ts}
}

// seed imports tabs in the old app's format.
func (e *env) seed(js string) {
	e.t.Helper()
	if _, err := e.store.Import(context.Background(), strings.NewReader(js)); err != nil {
		e.t.Fatal(err)
	}
}

const lambada = `[{"uuid":"3b615781-53ff-4878-b8d8-a04b19a57cc9","title":"Lambada",
  "progression":"E3 E4 D4 C4 | A3+C4 -","chords":{"1":"Am","6":"","5":"G "}},
 {"uuid":"25169b3b-2ff9-42ce-8c88-b9f25f73c8aa","title":"Måsen","progression":"B2 E3","chords":"{}"}]`

// client is a browser: it keeps cookies, sends Origin on POSTs like browsers
// do, and does not follow redirects (so tests can see them).
type client struct {
	e    *env
	http *http.Client
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

func (c *client) get(path string) *http.Response {
	c.e.t.Helper()
	resp, err := c.http.Get(c.e.ts.URL + path)
	if err != nil {
		c.e.t.Fatal(err)
	}
	return resp
}

func (c *client) post(path string, form url.Values) *http.Response {
	c.e.t.Helper()
	req, _ := http.NewRequest("POST", c.e.ts.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", c.e.ts.URL)
	resp, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	return resp
}

func (c *client) login() {
	c.e.t.Helper()
	resp := c.post("/login", url.Values{"password": {password}, "next": {"/edit"}})
	expect(c.e.t, "login", resp, http.StatusSeeOther)
}

// expect checks a response's status and that its body contains each string;
// it returns the body.
func expect(t *testing.T, what string, resp *http.Response, status int, contains ...string) string {
	t.Helper()
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("%s: status %d, want %d\n%s", what, resp.StatusCode, status, body)
	}
	for _, s := range contains {
		if !strings.Contains(string(body), s) {
			t.Errorf("%s: no %q in\n%s", what, s, body)
		}
	}
	return string(body)
}

func TestViewer(t *testing.T) {
	e := newEnv(t, password)
	e.seed(lambada)
	c := e.client()

	body := expect(t, "home", c.get("/"), http.StatusOK, "Choose a tab", "Lambada", "Måsen", `href="/edit"`)
	if strings.Contains(body, "tabcontainer") {
		t.Error("a tab is shown before one is chosen")
	}
	resp := c.get("/?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9")
	expect(t, "tab", resp, http.StatusOK,
		"<title>Lambada – Tabs</title>",
		`<div class="chords">         Am</div>`, `<div class="chords">       G</div>`, // trimmed, empty chord dropped
		`E4 | --<span data-pos="0">-</span>-<span data-pos="1">0</span>`,
		`B3 | --<span data-pos="5">1</span>`)
	if resp.Header.Get("Content-Security-Policy") == "" {
		t.Error("no CSP")
	}
	// Transposed for a mandolin, chords too.
	expect(t, "mandolin", c.get("/?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9&instrument=mandolin&octave=1&shift=2"), http.StatusOK,
		`<option value="mandolin" selected>`, "Bm", "       A</div>", "G3 | --")
	expect(t, "too low", c.get("/?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9&instrument=mandolin"), http.StatusOK,
		"Cannot print progression, E3 is lower than G3")
	// Bad values fall back to the defaults.
	expect(t, "bad view", c.get("/?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9&instrument=kazoo&octave=9&shift=x"), http.StatusOK,
		`<option value="guitar" selected>`, `<option value="0" selected>0</option>`)
	expect(t, "missing", c.get("/?tab=nope"), http.StatusNotFound, "does not exist")
	// htmx swaps #result; the page is the same.
	req, _ := http.NewRequest("GET", e.ts.URL+"/?tab=25169b3b-2ff9-42ce-8c88-b9f25f73c8aa", nil)
	req.Header.Set("HX-Request", "true")
	resp, _ = http.DefaultClient.Do(req)
	expect(t, "htmx", resp, http.StatusOK, `<div id="result">`, `href="/edit?tab=25169b3b-2ff9-42ce-8c88-b9f25f73c8aa"`)
}

func TestStatic(t *testing.T) {
	e := newEnv(t, password)
	resp := e.client().get("/static/app.js?v=" + staticVersion)
	expect(t, "app.js", resp, http.StatusOK, "tab-state")
	if !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("Cache-Control = %q", resp.Header.Get("Cache-Control"))
	}
	expect(t, "page links", e.client().get("/"), http.StatusOK, "/static/app.js?v="+staticVersion)
}

func TestEditorNeedsLogin(t *testing.T) {
	e := newEnv(t, password)
	e.seed(lambada)
	c := e.client()
	resp := c.get("/edit?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9")
	expect(t, "edit logged out", resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/login?next=%2Fedit%3Ftab%3D3b615781-53ff-4878-b8d8-a04b19a57cc9" {
		t.Errorf("redirect to %q", loc)
	}
	// Saving and deleting change nothing; saving keeps what was typed.
	expect(t, "save logged out", c.post("/tabs/3b615781-53ff-4878-b8d8-a04b19a57cc9",
		url.Values{"title": {"Hacked"}, "notes": {"E3"}, "chords": {"{}"}}), http.StatusForbidden, "not logged in", `value="Hacked"`)
	expect(t, "create logged out", c.post("/tabs", url.Values{"title": {"New"}, "notes": {"E3"}}), http.StatusForbidden)
	expect(t, "delete logged out", c.post("/tabs/3b615781-53ff-4878-b8d8-a04b19a57cc9/delete", nil), http.StatusForbidden)
	tabs, _ := e.store.Export(context.Background())
	if len(tabs) != 2 || tabs[0].Title != "Lambada" {
		t.Errorf("tabs changed: %+v", tabs)
	}

	expect(t, "wrong password", c.post("/login", url.Values{"password": {"guess"}}), http.StatusUnauthorized, "Wrong password")
	resp = c.post("/login", url.Values{"password": {password}, "next": {"/edit?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9"}})
	expect(t, "login", resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/edit?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9" {
		t.Errorf("after login to %q", loc)
	}
	expect(t, "edit", c.get("/edit?tab=3b615781-53ff-4878-b8d8-a04b19a57cc9"), http.StatusOK, `value="Lambada"`, "Log out")

	// Elsewhere after login: never.
	for _, next := range []string{"https://evil.example/", "//evil.example/", `/\evil.example`} {
		resp = c.post("/login", url.Values{"password": {password}, "next": {next}})
		if loc := resp.Header.Get("Location"); loc != "/edit" {
			t.Errorf("next=%q redirects to %q", next, loc)
		}
		resp.Body.Close()
	}

	expect(t, "logout", c.post("/logout", nil), http.StatusSeeOther)
	expect(t, "edit after logout", c.get("/edit"), http.StatusSeeOther)
}

func TestEditingOff(t *testing.T) {
	e := newEnv(t, "")
	e.seed(lambada)
	c := e.client()
	body := expect(t, "home", c.get("/"), http.StatusOK, "Lambada")
	if strings.Contains(body, "/edit") {
		t.Error("an edit link without editing")
	}
	expect(t, "edit", c.get("/edit"), http.StatusForbidden, "Editing is turned off")
	expect(t, "login", c.post("/login", url.Values{"password": {""}}), http.StatusForbidden)
	expect(t, "save", c.post("/tabs", url.Values{"title": {"x"}, "notes": {"E3"}}), http.StatusForbidden)
}

func TestCreateUpdateDelete(t *testing.T) {
	e := newEnv(t, password)
	e.seed(lambada)
	c := e.client()
	c.login()

	expect(t, "new", c.get("/edit"), http.StatusOK, `action="/tabs"`, `<option value="">New tab</option>`,
		`<script type="application/json" id="tab-state">{"progression":[],"chords":{}}</script>`)

	// A new tab: notes in any whitespace, chords past the end dropped.
	resp := c.post("/tabs", url.Values{"title": {"  Wellerman "}, "notes": {"E3 A2\n|  B2\tC3+E3"},
		"chords": {`{"0":"Am","1":" ","9":"F"}`}, "instrument": {"bass"}, "shift": {"-2"}})
	expect(t, "create", resp, http.StatusSeeOther)
	loc := resp.Header.Get("Location")
	id := strings.TrimPrefix(strings.Split(loc, "&")[0], "/edit?tab=")
	if !strings.HasSuffix(loc, "&done=saved&instrument=bass&shift=-2") || len(id) != 36 {
		t.Fatalf("created: redirect to %q", loc)
	}
	tab, err := e.store.Get(context.Background(), id)
	if err != nil || tab.Title != "Wellerman" || tab.Progression != "E3 A2 | B2 C3+E3" || tab.Chords != `{"0":"Am"}` {
		t.Fatalf("stored %+v, %v", tab, err)
	}
	expect(t, "after create", c.get(loc), http.StatusOK, "Saved.", `<option value="bass" selected>`,
		"E3 A2 |\nB2 C3&#43;E3</textarea>", `"progression":["E3","A2","|","B2","C3+E3"]`, `"chords":{"0":"Am"}`)

	// Problems: shown with what was typed, nothing stored.
	for _, c2 := range []struct {
		name string
		form url.Values
		msg  string
	}{
		{"no title", url.Values{"title": {" "}, "notes": {"E3"}}, "needs a title"},
		{"no notes", url.Values{"title": {"T"}, "notes": {" \n"}}, "has no notes"},
		{"bad note", url.Values{"title": {"T"}, "notes": {"E3 H2"}}, "&#34;H2&#34; is not a note"},
		{"bad chords", url.Values{"title": {"T"}, "notes": {"E3"}, "chords": {"[1]"}}, "chords could not be read"},
		{"long title", url.Values{"title": {strings.Repeat("å", 257)}, "notes": {"E3"}}, "too long"},
	} {
		body := expect(t, c2.name, c.post("/tabs/"+id, c2.form), http.StatusBadRequest, c2.msg)
		if c2.name == "bad note" && !strings.Contains(body, "E3 H2</textarea>") {
			t.Errorf("bad note: the notes are lost")
		}
	}
	if t2, _ := e.store.Get(context.Background(), id); t2 != tab {
		t.Errorf("a refused save changed the tab: %+v", t2)
	}

	// Update.
	expect(t, "update", c.post("/tabs/"+id, url.Values{"title": {"Wellerman 2"}, "notes": {"E3"}, "chords": {""}}), http.StatusSeeOther)
	if t2, _ := e.store.Get(context.Background(), id); t2.Title != "Wellerman 2" || t2.Progression != "E3" || t2.Chords != "{}" {
		t.Errorf("updated: %+v", t2)
	}
	expect(t, "update missing", c.post("/tabs/nope", url.Values{"title": {"X"}, "notes": {"E3"}}), http.StatusNotFound,
		"deleted meanwhile", `action="/tabs"`)

	// Delete, twice (a repeated click).
	for range 2 {
		resp = c.post("/tabs/"+id+"/delete", nil)
		expect(t, "delete", resp, http.StatusSeeOther)
		if loc := resp.Header.Get("Location"); loc != "/edit?done=deleted" {
			t.Errorf("delete: redirect to %q", loc)
		}
	}
	if _, err := e.store.Get(context.Background(), id); err != store.ErrNotFound {
		t.Errorf("after delete: %v", err)
	}
	expect(t, "deleted", c.get("/edit?done=deleted"), http.StatusOK, "Deleted.")
	expect(t, "edit missing", c.get("/edit?tab="+id), http.StatusNotFound)
}

func TestCrossSiteRefused(t *testing.T) {
	e := newEnv(t, password)
	e.seed(lambada)
	c := e.client()
	c.login()
	req, _ := http.NewRequest("POST", e.ts.URL+"/tabs/3b615781-53ff-4878-b8d8-a04b19a57cc9/delete", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "cross-site delete", resp, http.StatusForbidden)
	if _, err := e.store.Get(context.Background(), "3b615781-53ff-4878-b8d8-a04b19a57cc9"); err != nil {
		t.Errorf("deleted anyway: %v", err)
	}
}

func TestRender(t *testing.T) {
	e := newEnv(t, password)
	c := e.client()
	// No login needed: it only lays out what it is sent.
	expect(t, "render", c.post("/render", url.Values{"notes": {"E4 F4"}, "chords": {`{"1":"F"}`}, "pos": {"1"}, "shift": {"2"}}),
		http.StatusOK, `<div id="tabcontainer">`, `<div class="chords">         G</div>`,
		`E4 | --<span data-pos="0">2</span>-<span data-pos="1" class="active">3</span>`)
	expect(t, "render bad", c.post("/render", url.Values{"notes": {"E4 Q"}, "chords": {`nonsense`}}), http.StatusOK,
		"note Q could not be found")
}

func TestExportImportRoundTrip(t *testing.T) {
	e := newEnv(t, password)
	e.seed(lambada)
	resp := e.client().get("/v1/tab")
	var tabs []store.OldTab
	body := expect(t, "export", resp, http.StatusOK)
	if err := json.Unmarshal([]byte(body), &tabs); err != nil || len(tabs) != 2 {
		t.Fatalf("export: %v %s", err, body)
	}
	if string(tabs[0].Chords) != `{"1":"Am","5":"G"}` || tabs[1].Title != "Måsen" {
		t.Errorf("export: %+v", tabs)
	}
	expect(t, "one", e.client().get("/v1/tab/25169b3b-2ff9-42ce-8c88-b9f25f73c8aa"), http.StatusOK, `[{"uuid":"25169b3b-2ff9-42ce-8c88-b9f25f73c8aa","title":"Måsen"`)
	expect(t, "none", e.client().get("/v1/tab/nope"), http.StatusOK, "[]")

	// Into another database: the same tabs.
	e2 := newEnv(t, password)
	if n, err := e2.store.Import(context.Background(), strings.NewReader(body)); err != nil || n != 2 {
		t.Fatalf("import: %d %v", n, err)
	}
	again := expect(t, "export 2", e2.client().get("/v1/tab"), http.StatusOK)
	if again != body {
		t.Errorf("round trip changed the tabs:\n%s\n%s", body, again)
	}
}
