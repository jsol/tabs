package music

import (
	"strings"
	"testing"
)

// text writes a layout as the page shows it.
func text(l Layout) string {
	if l.Err != "" {
		return l.Err
	}
	var sb strings.Builder
	for _, b := range l.Blocks {
		sb.WriteString(b.Chords + "\n")
		for _, line := range b.Lines {
			sb.WriteString(line.Prefix)
			for _, c := range line.Cells {
				sb.WriteString("-" + c.Text)
			}
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

func TestParsePitch(t *testing.T) {
	for in, want := range map[string]string{"E3": "E3", "C#4": "C#4", "Bb2": "A#2", "C10": "C10", "B0": "B0"} {
		p, ok := ParsePitch(in)
		if !ok || p.String() != want {
			t.Errorf("ParsePitch(%q) = %v, %v; want %s", in, p, ok, want)
		}
	}
	for _, in := range []string{"", "E", "H3", "E#", "e3", "E+3", "E-1", "C11", "A3+C4", "-", "|"} {
		if p, ok := ParsePitch(in); ok {
			t.Errorf("ParsePitch(%q) = %v, want an error", in, p)
		}
	}
	if a4, _ := ParsePitch("A4"); a4 != 57 {
		t.Errorf("A4 = %d", a4)
	}
}

func TestRenderGuitar(t *testing.T) {
	// Open strings, a fret on each string, two notes together, a pause,
	// two-digit frets widening the column, and a new line.
	l := Render(Parse("E2 F2 A2 E4 | C4+E4 - E5 G#3"), Chords{0: "E", 5: "Am", 8: "E7"}, Options{Instrument: InstrumentNamed("guitar")})
	want := "" +
		"       E\n" +
		"E4 | --------0\n" +
		"B3 | ---------\n" +
		"G3 | ---------\n" +
		"D3 | ---------\n" +
		"A2 | ------0--\n" +
		"E2 | --0-1----\n" +
		"       Am     E7\n" +
		"E4 | --0---12----\n" +
		"B3 | --1---------\n" +
		"G3 | ---------1--\n" +
		"D3 | ------------\n" +
		"A2 | ------------\n" +
		"E2 | ------------\n"
	if got := text(l); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	// Positions: the cells of the second block start after the "|" (4).
	if c := l.Blocks[1].Lines[0].Cells[0]; c.Pos != 5 || c.Text != "0" {
		t.Errorf("first cell of line 2 = %+v", c)
	}
	// The added pause at the end is where an editor's cursor goes.
	last := l.Blocks[1].Lines[0].Cells
	if last[len(last)-1].Pos != 9 {
		t.Errorf("last position = %d, want 9", last[len(last)-1].Pos)
	}
}

func TestRenderTranspose(t *testing.T) {
	g := InstrumentNamed("guitar")
	// Down an octave: E3 → E2, the open low string.
	if got := text(Render(Parse("E3"), nil, Options{Instrument: g, Octaves: -1})); !strings.Contains(got, "E2 | --0") {
		t.Errorf("octave down:\n%s", got)
	}
	// Each note of a chord moves (the old app broke on "A3+C4" when
	// transposing), and B3+D4 both belong on the B string: the lower note
	// moves to the G string instead of disappearing.
	got := text(Render(Parse("A3+C4"), Chords{0: "Am"}, Options{Instrument: g, Semitones: 2}))
	if !strings.Contains(got, "B3 | --3") || !strings.Contains(got, "G3 | --4") || !strings.Contains(got, "Bm") {
		t.Errorf("transposed chord:\n%s", got)
	}
	// Too low for the instrument.
	if got := Render(Parse("E2"), nil, Options{Instrument: InstrumentNamed("mandolin")}); got.Err != "Cannot print progression, E2 is lower than G3" {
		t.Errorf("too low: %q", got.Err)
	}
	if got := Render(Parse("E3 X9"), nil, Options{Instrument: g}); !strings.Contains(got.Err, "X9 could not be found") {
		t.Errorf("unknown note: %q", got.Err)
	}
	if got := Render(Parse("G4+G4+G4+G4+G4"), nil, Options{Instrument: InstrumentNamed("ukulele")}); !strings.Contains(got.Err, "too many notes") {
		t.Errorf("too many notes: %q", got.Err)
	}
}

func TestRenderBanjoFifthString(t *testing.T) {
	// The short fifth string (G4) is printed last and takes notes from G4 up,
	// as in the old app.
	got := text(Render(Parse("A4 D4"), nil, Options{Instrument: InstrumentNamed("banjo")}))
	if !strings.Contains(got, "G4 | --2----") || !strings.Contains(got, "D4 | ----0--") {
		t.Errorf("banjo:\n%s", got)
	}
}

func TestChordLineOverlap(t *testing.T) {
	// Long chord names on neighbouring notes stay apart.
	l := Render(Parse("E4 E4"), Chords{0: "Cmaj7", 1: "Dm"}, Options{Instrument: InstrumentNamed("guitar")})
	if got := l.Blocks[0].Chords; got != "       Cmaj7 Dm" {
		t.Errorf("chords = %q", got)
	}
}

func TestTransposeChord(t *testing.T) {
	for _, c := range []struct {
		in   string
		semi int
		want string
	}{
		{"Am", 2, "Bm"}, {"B7", 1, "C7"}, {"C", -1, "B"}, {"Bb", 1, "B"}, {"C/G", 1, "C#/G#"},
		{"F#m7b5", -6, "Cm7b5"}, {"N.C.", 3, "N.C."}, {"", 3, ""}, {"Am", 0, "Am"},
	} {
		if got := TransposeChord(c.in, c.semi); got != c.want {
			t.Errorf("TransposeChord(%q, %d) = %q, want %q", c.in, c.semi, got, c.want)
		}
	}
}

func TestChords(t *testing.T) {
	c, err := ParseChords(`{"1":"Am","6":"","11":"G ","40":"C"}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Clean(20).JSON(); got != `{"1":"Am","11":"G"}` {
		t.Errorf("cleaned = %s", got)
	}
	for _, bad := range []string{`[]`, `{"x":"Am"}`, `{"-1":"Am"}`, `{"1":2}`} {
		if _, err := ParseChords(bad); err == nil {
			t.Errorf("ParseChords(%s) accepted", bad)
		}
	}
	if c, err := ParseChords(""); err != nil || len(c) != 0 {
		t.Errorf("empty: %v %v", c, err)
	}
}

func TestCheckTokens(t *testing.T) {
	if bad, ok := CheckTokens(Parse("E3 - | A3+C#4 Bb2")); !ok {
		t.Errorf("rejected %q", bad)
	}
	if bad, ok := CheckTokens(Parse("E3 A3+ C4")); ok || bad != "A3+" {
		t.Errorf("accepted A3+: %q", bad)
	}
}
