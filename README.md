# tabs

Write a melody as note names and see it as tablature for guitar, mandolin,
banjo, bass or ukulele, moved up or down by octaves or semitones, with chord
names above the notes.

```
         Am          F       G       C
E4 | ----0----------------------------
B3 | ------3-1-0-------1-0------------
G3 | ------------2---2-----2-0-2------
D3 | --2-------------------------2-0-2
A2 | ---------------------------------
E2 | ---------------------------------
```

A Go rewrite of the original Node.js/MySQL app: one static binary with an
SQLite database, served on a socket-activated Unix socket behind
[caddy-systemd-proxy](https://github.com/jsol/caddy-systemd-proxy).
The package, command and units are called `music-tabs`: `/usr/bin/tabs`
belongs to ncurses.

## Using it

- **Viewer** (`/`): pick a tab, an instrument and a transposition (octaves,
  semitones). The address keeps the choice, e.g.
  `/?tab=<id>&instrument=mandolin&octave=1&shift=-2`, so it can be
  bookmarked. Works without JavaScript; on a phone the tab is scaled to the
  screen.
- **Editor** (`/edit`, needs the edit password): click the fretboard to add
  notes at the cursor, click a note in the tab to move the cursor there.
  *Space* adds a pause, *New line* starts a new line, *Remove note* removes
  the note at the cursor. Hold **Ctrl** while clicking to add notes played
  together. *Copy-paste*: select notes in the tab, press it, and they (and
  their chords) are added again at the end. *Edit chords*, then type: the
  chord name goes on the note at the cursor (Backspace, Delete). The notes
  are also a text box: edit it and press *Parse notes*, or just *Save*.
  *Save as new* keeps the original.

Notes are written `E3`, `C#4` (or `Db4`), notes played together `A3+C4`, a
pause `-`, a new line `|`. A note goes on the highest open string at or
below it.

## Running locally

```sh
go build -o /tmp/music-tabs ./cmd/music-tabs
printf '%s' 'a long edit password' > /tmp/tabs-password
TABS_DB=/tmp/tabs.db TABS_EDIT_PASSWORD_FILE=/tmp/tabs-password LISTEN_PORT=8080 /tmp/music-tabs
```

Then open <http://localhost:8080/>. (Build outside the repository: an old
`tabs` binary of the Node.js app may still lie in the checkout.)

| Setting | |
|---|---|
| `TABS_DB` | the SQLite database; default `$STATE_DIRECTORY/tabs.db` (`/var/lib/music-tabs/tabs.db` under systemd). Created and migrated at start. |
| credential `edit_password` | the edit password, at least 12 characters, from `$CREDENTIALS_DIRECTORY/edit_password` (systemd's `LoadCredential=`). Without it tabs can only be viewed. |
| `TABS_EDIT_PASSWORD_FILE` | the same, for running by hand. |
| `LISTEN_PORT` | listen on this TCP port when not started by systemd (via [sd_socket](https://github.com/jsol/sd_socket)). |

Development: `go vet ./...`, `go test -race ./...`, `gofmt -l .`. Queries
live in `internal/db/queries.sql`, the schema in
`internal/db/migrations/` (applied in order, version in `PRAGMA
user_version`); run `sqlc generate` after changing them. Released versions'
migrations are never edited: add a new file.

## On a server

The Debian package installs `music-tabs.socket` (`/run/music-tabs.sock`) and
`music-tabs.service` (`DynamicUser=yes`, no network, the database in
`StateDirectory=music-tabs`); neither is enabled on install.

```sh
sudo apt install music-tabs
sudo install -d -m 0755 /etc/music-tabs
sudo install -m 0600 /dev/null /etc/music-tabs/edit-password   # then write the password into it
sudo systemctl edit music-tabs.socket   # SocketGroup= and the domain for the proxy, below
sudo systemctl enable --now music-tabs.socket
```

The proxy drop-in, `/etc/systemd/system/music-tabs.socket.d/50-site.conf`:

```ini
[Socket]
SocketGroup=caddy-systemd-proxy

[X-Caddy]
FQDN=tabs.example.com
```

Restart the socket together with the service after changing it:
`sudo systemctl restart music-tabs.socket music-tabs.service`.

## Moving the data from the old app

`music-tabs import FILE.json` adds or replaces tabs (by ID) from the old app's
JSON, the list its `GET /v1/tab` returned; all or nothing. `music-tabs export`
and `GET /v1/tab` write the same format, so it is also the backup format.
Chords may be an object or the JSON text MySQL stored.

From a running MySQL with the old `tabs` table:

```sql
SELECT JSON_ARRAYAGG(JSON_OBJECT('uuid', uuid, 'title', title,
  'progression', progression, 'chords', chords)) FROM tabs;
```

(The old app stored UTF-8 bytes in latin1 columns; if titles come out as
`MÃ¥sen`, select `CONVERT(CAST(CONVERT(title USING latin1) AS BINARY) USING
utf8mb4)` instead of `title`.)

On the server, after the service has started once (that creates
`/var/lib/private/music-tabs`) and with it stopped (files root creates in the
state directory are handed to the dynamic user when the service starts):

```sh
sudo systemctl start music-tabs.service     # once, if it has never run
sudo systemctl stop music-tabs.service music-tabs.socket
sudo TABS_DB=/var/lib/private/music-tabs/tabs.db music-tabs import tabs.json
sudo systemctl start music-tabs.socket
```

## Releasing

Packaging uses [deb-tools](https://github.com/jsol/deb-tools):
`packaging/deb.conf` and the unit files. Build and lint locally with

```sh
~/git/github.com/jsol/deb-tools/build-deb.sh --lint   # .deb in dist/
```

Pushing a version tag (`v2.0.0`) runs `.github/workflows/deb.yml`: the
tests, then deb-tools' workflow builds and lints the package, attaches it
to a GitHub release and publishes it to the apt repository. The
repository's `apt` environment and secrets are set up from
`server-config/ansible/github.yml`.

## Changes from the old app

Kept: the same pages, buttons, fretboard, instruments, octave and semitone
menus, chord editing, and the old `GET /v1/tab` JSON (read only). Fixed or
added:

- **Editing needs a password.** The old API let anyone create, change or
  delete tabs. Cross-site form posts are refused.
- **Chords stay on their notes** when notes are inserted or removed; before,
  every chord after the edit slid onto the wrong note.
- **Transposing notes played together works** (`A3+C4` broke the whole
  tab), and when two of them fall on the same string the lower one moves to
  the next string instead of disappearing.
- Chord names that are not plain chords no longer vanish when transposing;
  flats and slash chords (`Bb`, `C/G`) transpose; chords are placed by
  character instead of measured pixel offsets, so they line up on any
  screen.
- Backspace in chord mode on a note without a chord no longer throws, and
  typing in the title or notes box no longer edits chords.
- Copy-paste works in every browser (it used the Chrome-only
  `Selection.baseNode`) and copies the chords too.
- The fretboard follows the chosen instrument (it was always a guitar).
- Saving shows what went wrong (empty title, no notes, a word that is not a
  note) and keeps what was typed; before, a failed save did nothing visible.
  Unsaved changes ask before leaving the page.
- A new tab can be started, saved as a copy, and deleted from the page.
- One page for phones and computers (CSS instead of the `screen.width`
  redirect), with a viewport so phones show it at a readable size; no
  jQuery from a CDN.
- "Ukelele" is spelled Ukulele.
