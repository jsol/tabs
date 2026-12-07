// Package music turns a melody written as note names into tablature for a
// stringed instrument, transposed if asked, with chord names above it.
//
// A progression is a list of tokens: a note ("E3", "C#4"), notes played
// together ("A3+C4"), a pause ("-") or the end of a line ("|"). Chords are
// keyed by the position of the token they start on.
package music

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	Pause   = "-"
	NewLine = "|"
)

var noteNames = [12]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

var flats = map[string]string{"Db": "C#", "Eb": "D#", "Gb": "F#", "Ab": "G#", "Bb": "A#"}

// Pitch is a note's number in semitones: C0 is 0, A4 is 57.
type Pitch int

// The range of notes: C0 to B10, as the old app's scale (C1–B10) plus one.
const (
	minPitch Pitch = 0
	maxPitch Pitch = 11*12 - 1
)

// ParsePitch parses "E3", "C#4" or "Bb2".
func ParsePitch(s string) (Pitch, bool) {
	i := 1
	if len(s) > 1 && (s[1] == '#' || s[1] == 'b') {
		i = 2
	}
	if len(s) <= i {
		return 0, false
	}
	name := s[:i]
	if sharp, ok := flats[name]; ok {
		name = sharp
	}
	idx := -1
	for n, nn := range noteNames {
		if nn == name {
			idx = n
		}
	}
	octave, err := strconv.Atoi(s[i:])
	if idx < 0 || err != nil || s[i] == '+' || s[i] == '-' {
		return 0, false
	}
	p := Pitch(octave*12 + idx)
	return p, p >= minPitch && p <= maxPitch
}

func (p Pitch) String() string {
	return fmt.Sprintf("%s%d", noteNames[((int(p)%12)+12)%12], int(p)/12)
}

// Instrument is a stringed instrument's tuning, strings in the order they
// are printed (the highest first; a banjo's short fifth string last).
type Instrument struct {
	Name    string // in URLs: "guitar"
	Label   string
	Strings []Pitch
}

func mustPitches(names ...string) []Pitch {
	out := make([]Pitch, len(names))
	for i, n := range names {
		p, ok := ParsePitch(n)
		if !ok {
			panic("bad tuning " + n)
		}
		out[i] = p
	}
	return out
}

// Instruments in the order the menu lists them; the first is the default.
var Instruments = []Instrument{
	{"guitar", "Guitar", mustPitches("E4", "B3", "G3", "D3", "A2", "E2")},
	{"mandolin", "Mandolin", mustPitches("E5", "A4", "D4", "G3")},
	{"banjo", "Banjo", mustPitches("D4", "B3", "G3", "D3", "G4")},
	{"bass", "Bass", mustPitches("G2", "D2", "A1", "E1")},
	{"ukulele", "Ukulele", mustPitches("A4", "E4", "C4", "G4")},
}

// InstrumentNamed returns the named instrument, or the default (guitar).
func InstrumentNamed(name string) Instrument {
	for _, in := range Instruments {
		if in.Name == name {
			return in
		}
	}
	return Instruments[0]
}

// Parse splits text (one token per word, any whitespace) into tokens.
func Parse(text string) []string { return strings.Fields(text) }

// Format writes tokens back as stored: separated by single spaces.
func Format(tokens []string) string { return strings.Join(tokens, " ") }

// CheckTokens returns the first token that is neither a note, notes played
// together, a pause nor a new line.
func CheckTokens(tokens []string) (bad string, ok bool) {
	for _, t := range tokens {
		if t == Pause || t == NewLine {
			continue
		}
		for _, part := range strings.Split(t, "+") {
			if _, ok := ParsePitch(part); !ok {
				return t, false
			}
		}
	}
	return "", true
}

// Chords maps a position in the progression to a chord name.
type Chords map[int]string

// ParseChords reads the stored JSON form, {"3":"Am"}. Empty means none.
func ParseChords(s string) (Chords, error) {
	if strings.TrimSpace(s) == "" {
		return Chords{}, nil
	}
	var raw map[string]string
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil, fmt.Errorf("chords: %w", err)
	}
	c := Chords{}
	for k, v := range raw {
		pos, err := strconv.Atoi(k)
		if err != nil || pos < 0 {
			return nil, fmt.Errorf("chords: bad position %q", k)
		}
		c[pos] = v
	}
	return c, nil
}

// Clean drops empty chords and chords past the end of a progression of n
// tokens, and trims spaces.
func (c Chords) Clean(n int) Chords {
	out := Chords{}
	for pos, name := range c {
		if name = strings.TrimSpace(name); name != "" && pos <= n {
			out[pos] = name
		}
	}
	return out
}

// JSON is the stored form, keys in position order.
func (c Chords) JSON() string {
	m := make(map[string]string, len(c))
	for pos, name := range c {
		m[strconv.Itoa(pos)] = name
	}
	b, _ := json.Marshal(m) // map keys are sorted (as strings, which is fine)
	return string(b)
}

// TransposeChord moves a chord name's root (and a bass note after "/") by
// semitones: "Am7" +2 → "Bm7", "C/G" +1 → "C#/G#". Names it does not
// understand are kept as they are.
func TransposeChord(chord string, semitones int) string {
	if semitones == 0 {
		return chord
	}
	main, bass, slash := strings.Cut(chord, "/")
	out := transposeRoot(main, semitones)
	if slash {
		out += "/" + transposeRoot(bass, semitones)
	}
	return out
}

func transposeRoot(s string, semitones int) string {
	if s == "" || s[0] < 'A' || s[0] > 'G' {
		return s
	}
	n := 1
	if len(s) > 1 && (s[1] == '#' || s[1] == 'b') {
		n = 2
	}
	root := s[:n]
	if sharp, ok := flats[root]; ok {
		root = sharp
	}
	for i, name := range noteNames {
		if name == root {
			return noteNames[((i+semitones)%12+12)%12] + s[n:]
		}
	}
	return s // "E#", "Cb": leave alone
}

// Layout is a progression laid out as tablature: blocks (lines of music)
// of one text line per string, and a line of chords above each.
type Layout struct {
	Err    string // why it cannot be shown on this instrument
	Blocks []Block
}

// Block is one line of music.
type Block struct {
	Chords string // spaces and chord names, aligned with the cells
	Lines  []Line
}

// Line is one string: "E4 | -" then each cell preceded by "-".
type Line struct {
	Prefix string
	Cells  []Cell
}

// Cell is the fret to play at one position (or dashes).
type Cell struct {
	Pos  int // position in the progression
	Text string
}

// Options for Render.
type Options struct {
	Instrument Instrument
	Octaves    int // whole octaves up (+) or down (-)
	Semitones  int // transposes notes and chords
}

// Render lays out tokens as tablature. A pause is added at the end so an
// editor can place its cursor after the last note (position len(tokens)).
func Render(tokens []string, chords Chords, o Options) Layout {
	shift := o.Octaves*12 + o.Semitones
	strs := o.Instrument.Strings
	lowestString := strs[0]
	for _, s := range strs {
		lowestString = min(lowestString, s)
	}

	// Parse and transpose first: errors before any output.
	type column struct {
		newLine bool
		frets   map[int]int // string index → fret
	}
	cols := make([]column, 0, len(tokens)+1)
	for _, t := range append(tokens[:len(tokens):len(tokens)], Pause) {
		switch t {
		case NewLine:
			cols = append(cols, column{newLine: true})
			continue
		case Pause:
			cols = append(cols, column{})
			continue
		}
		col := column{frets: map[int]int{}}
		var pitches []Pitch
		for _, part := range strings.Split(t, "+") {
			p, ok := ParsePitch(part)
			if !ok {
				return Layout{Err: fmt.Sprintf("Cannot print progression, note %s could not be found", part)}
			}
			p += Pitch(shift)
			if p < lowestString {
				return Layout{Err: fmt.Sprintf("Cannot print progression, %s is lower than %s", p, lowestString)}
			}
			pitches = append(pitches, p)
		}
		// Each note goes on the highest open string at or below it. Notes
		// played together take strings from the highest note down, so a
		// lower note moves to the next string instead of overwriting.
		sort.Slice(pitches, func(i, j int) bool { return pitches[i] > pitches[j] })
		for _, p := range pitches {
			best := -1
			for i, s := range strs {
				if _, taken := col.frets[i]; !taken && s <= p && (best < 0 || s > strs[best]) {
					best = i
				}
			}
			if best < 0 { // more notes than strings below them
				return Layout{Err: fmt.Sprintf("Cannot print progression, too many notes together in %s", t)}
			}
			col.frets[best] = int(p - strs[best])
		}
		cols = append(cols, col)
	}

	var out Layout
	var b *Block
	var widths []int // the width of each cell in the current block
	var chordAt []int
	start := func() {
		out.Blocks = append(out.Blocks, Block{Lines: make([]Line, len(strs))})
		b = &out.Blocks[len(out.Blocks)-1]
		for i, s := range strs {
			b.Lines[i].Prefix = s.String() + " | -"
		}
		widths, chordAt = widths[:0], chordAt[:0]
	}
	finish := func() {
		b.Chords = chordLine(len(b.Lines[0].Prefix), widths, chordAt, chords, o.Semitones)
	}
	start()
	for pos, col := range cols {
		if col.newLine {
			finish()
			start()
			continue
		}
		w := 1
		for _, f := range col.frets {
			w = max(w, len(strconv.Itoa(f)))
		}
		for i := range strs {
			text := strings.Repeat("-", w)
			if f, ok := col.frets[i]; ok {
				text = strconv.Itoa(f)
			}
			b.Lines[i].Cells = append(b.Lines[i].Cells, Cell{Pos: pos, Text: text})
		}
		widths = append(widths, w)
		chordAt = append(chordAt, pos)
	}
	finish()
	return out
}

// chordLine places each chord over its cell, at least one space after the
// previous one.
func chordLine(prefix int, widths, positions []int, chords Chords, semitones int) string {
	var sb strings.Builder
	col := prefix
	used := 0 // characters written so far
	for i, pos := range positions {
		col++ // the "-" before each cell
		if name, ok := chords[pos]; ok && strings.TrimSpace(name) != "" {
			name = TransposeChord(strings.TrimSpace(name), semitones)
			at := col
			if used > 0 {
				at = max(at, used+1)
			}
			sb.WriteString(strings.Repeat(" ", at-used))
			sb.WriteString(name)
			used = at + len([]rune(name))
		}
		col += widths[i]
	}
	return sb.String()
}
