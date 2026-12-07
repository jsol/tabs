// tabs: confirmations, and the editor (fretboard, cursor, chords, keyboard).
// No inline scripts: the Content-Security-Policy only allows /static files.
// The server lays out the tab (POST /render); this file keeps the notes.
(() => {
  "use strict";

  // Forms with data-confirm ask first (deleting a tab).
  document.addEventListener("submit", (e) => {
    const msg = e.target.dataset && e.target.dataset.confirm;
    if (msg && !window.confirm(msg)) e.preventDefault();
  });

  const editor = document.getElementById("editor");
  if (!editor) return;

  const state = JSON.parse(document.getElementById("tab-state").textContent);
  let progression = state.progression; // tokens: "E3", "A3+C4", "-", "|"
  let chords = state.chords;           // position → chord name
  let pos = progression.length;        // the cursor: where the next note goes
  let ctrlPressed = false;
  let ctrlUsed = false;
  let chordMode = false;
  let dirty = false;

  const $ = (id) => document.getElementById(id);
  const notes = $("notes");
  const menus = ["instrument", "octave", "shift"].map($);
  const saveForm = $("save");

  // --- Chords follow their notes when notes are added or removed -----------
  function shiftChords(from, by) {
    const out = {};
    for (const [k, v] of Object.entries(chords)) {
      const p = Number(k);
      out[p >= from ? p + by : p] = v;
    }
    chords = out;
  }

  // --- Drawing ------------------------------------------------------------------
  let request = 0;
  function render() {
    notes.value = progression.join(" ").replace(/\| /g, "|\n");
    $("chords").value = JSON.stringify(chords);
    const body = new URLSearchParams({
      notes: progression.join(" "),
      chords: JSON.stringify(chords),
      pos: String(pos),
    });
    menus.forEach((m) => body.set(m.name, m.value));
    const mine = ++request;
    fetch("/render", { method: "POST", body })
      .then((r) => {
        if (!r.ok) throw new Error(r.status);
        return r.text();
      })
      .then((html) => {
        if (mine === request) $("tabcontainer").outerHTML = html; // only the latest
      })
      .catch(() => {
        if (mine === request) $("tabcontainer").textContent = "Could not draw the tab. Is the server running?";
      });
  }

  function changed() {
    dirty = true;
    render();
  }

  // Moving the cursor needs no new layout.
  function moveCursor(p) {
    pos = p;
    document.querySelectorAll("#tabcontainer .active").forEach((el) => el.classList.remove("active"));
    document.querySelectorAll(`#tabcontainer [data-pos="${p}"]`).forEach((el) => el.classList.add("active"));
  }

  // --- Editing ------------------------------------------------------------------
  function add(note, multi) {
    if (multi && ctrlPressed) {
      // Notes played together: the first click adds a note, the next ones
      // join it; releasing Ctrl moves on.
      if (pos >= progression.length) {
        progression.push(note);
        pos = progression.length - 1;
      } else {
        progression[pos] += "+" + note;
      }
      ctrlUsed = true;
      changed();
      return;
    }
    if (pos >= progression.length) {
      progression.push(note);
      pos = progression.length;
    } else {
      progression.splice(pos, 0, note);
      shiftChords(pos, 1);
      pos++;
    }
    changed();
  }

  function remove() {
    if (pos >= progression.length) return;
    progression.splice(pos, 1);
    delete chords[pos];
    shiftChords(pos + 1, -1);
    changed();
  }

  // Copy the selected notes (and their chords) to the end.
  function copyPaste() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return;
    const range = sel.getRangeAt(0);
    const picked = [...document.querySelectorAll("#tabcontainer [data-pos]")]
      .filter((el) => range.intersectsNode(el))
      .map((el) => Number(el.dataset.pos))
      .filter((p) => p < progression.length);
    if (picked.length === 0) return;
    const start = Math.min(...picked);
    const stop = Math.max(...picked);
    const offset = progression.length - start;
    for (let p = start; p <= stop; p++) {
      if (chords[p]) chords[p + offset] = chords[p];
    }
    progression.push(...progression.slice(start, stop + 1));
    pos = progression.length;
    sel.removeAllRanges();
    changed();
  }

  function parseNotes() {
    progression = notes.value.split(/\s+/).filter((t) => t !== "");
    pos = progression.length;
    for (const k of Object.keys(chords)) if (Number(k) > progression.length) delete chords[k];
    changed();
  }

  function toggleChords() {
    chordMode = !chordMode;
    const b = $("addChords");
    b.classList.toggle("active", chordMode);
    b.setAttribute("aria-pressed", String(chordMode));
    $("chordhint").hidden = !chordMode;
  }

  // --- Events -------------------------------------------------------------------
  editor.addEventListener("click", (e) => {
    const fret = e.target.closest("[data-note]");
    if (fret) return add(fret.dataset.note, true);
    const cell = e.target.closest("#tabcontainer [data-pos]");
    if (cell && window.getSelection().isCollapsed) return moveCursor(Number(cell.dataset.pos));
    const act = e.target.closest("[data-act]");
    if (!act) return;
    ({
      space: () => add("-"),
      newline: () => add("|"),
      remove,
      copy: copyPaste,
      parse: parseNotes,
      chords: toggleChords,
    })[act.dataset.act]();
  });

  // The instrument menu also switches the fretboard.
  menus.forEach((m) =>
    m.addEventListener("change", () => {
      document.querySelectorAll(".neck").forEach((t) => (t.hidden = t.dataset.instrument !== menus[0].value));
      saveForm.elements[m.name].value = m.value;
      render();
    })
  );

  // Typing in a field is typing, not chord editing.
  const typing = (e) => e.target.closest && e.target.closest("input, textarea, select");

  document.addEventListener("keydown", (e) => {
    if (e.key === "Control") {
      ctrlPressed = true;
      ctrlUsed = false;
    }
    if (!chordMode || typing(e) || e.ctrlKey || e.metaKey || e.altKey) return;
    const cur = chords[pos] || "";
    if (e.key === "Delete") {
      delete chords[pos];
    } else if (e.key === "Backspace") {
      if (cur.length <= 1) delete chords[pos];
      else chords[pos] = cur.slice(0, -1);
    } else if (e.key.length === 1) {
      chords[pos] = cur + e.key;
    } else {
      return;
    }
    e.preventDefault(); // no scrolling on space, no going back on Backspace
    changed();
  });

  document.addEventListener("keyup", (e) => {
    if (e.key !== "Control" || !ctrlPressed) return;
    ctrlPressed = false;
    if (ctrlUsed) {
      pos++;
      render();
    }
  });
  // Ctrl released in another window.
  window.addEventListener("blur", () => (ctrlPressed = false));

  // Unsaved changes: ask before leaving.
  notes.addEventListener("input", () => (dirty = true));
  $("title").addEventListener("input", () => (dirty = true));
  saveForm.addEventListener("submit", () => {
    $("chords").value = JSON.stringify(chords);
    dirty = false;
  });
  window.addEventListener("beforeunload", (e) => {
    if (dirty) e.preventDefault();
  });
})();
