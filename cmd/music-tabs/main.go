// Command music-tabs serves the tabs web app: melodies written as note names,
// shown as tablature for guitar, mandolin, banjo, bass or ukulele.
//
//	music-tabs                    serve (on the socket systemd passes in, or LISTEN_PORT)
//	music-tabs import FILE.json   add or replace tabs from the old app's JSON
//	music-tabs export             write every tab as JSON to standard output
//
// Configuration (environment):
//
//	TABS_DB                  SQLite database (default $STATE_DIRECTORY/tabs.db)
//	TABS_EDIT_PASSWORD_FILE  the edit password, when not run by systemd
//
// The edit password is read from the systemd credential "edit_password"
// ($CREDENTIALS_DIRECTORY/edit_password). Without one, tabs can only be
// viewed.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	sdsocket "github.com/jsol/sd_socket"

	"github.com/jsol/tabs/internal/db"
	"github.com/jsol/tabs/internal/store"
	"github.com/jsol/tabs/internal/web"
)

func main() {
	log.SetFlags(0) // journald adds timestamps
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

const usage = "usage: music-tabs [import FILE.json | export]"

func run(args []string) error {
	dbPath := os.Getenv("TABS_DB")
	if dbPath == "" {
		dir := os.Getenv("STATE_DIRECTORY")
		if dir == "" {
			return errors.New("set TABS_DB (or run it from systemd, which sets STATE_DIRECTORY)")
		}
		dbPath = filepath.Join(dir, "tabs.db")
	}
	ctx := context.Background()
	conn, err := db.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	st := store.New(conn)

	switch {
	case len(args) == 0:
		return serve(st, dbPath)
	case args[0] == "import" && len(args) == 2:
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		n, err := st.Import(ctx, f)
		if err != nil {
			return err
		}
		log.Printf("imported %d tabs into %s", n, dbPath)
		return nil
	case args[0] == "export" && len(args) == 1:
		tabs, err := st.Export(ctx)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", " ")
		return enc.Encode(tabs)
	default:
		return fmt.Errorf("%s", usage)
	}
}

func serve(st *store.Store, dbPath string) error {
	pw, err := readPassword()
	if err != nil {
		return err
	}
	if len(pw) == 0 {
		log.Print("no edit_password credential: tabs can be viewed but not edited")
	}
	srv, err := web.New(st, pw)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go cleanSessions(ctx, st)

	l, err := sdsocket.Listener()
	if err != nil {
		return err
	}
	log.Printf("serving; database %s", dbPath)
	err = sdsocket.Serve(&http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}, l, 15*time.Second)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, sdsocket.ErrForcedShutdown) {
		return err
	}
	return nil
}

// readPassword reads the edit password credential, if there is one.
func readPassword() ([]byte, error) {
	path := os.Getenv("TABS_EDIT_PASSWORD_FILE")
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		path = filepath.Join(dir, "edit_password")
	}
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pw := bytes.TrimRight(data, "\r\n")
	if len(pw) > 0 && len(pw) < 12 {
		return nil, errors.New("the edit password must have at least 12 characters")
	}
	return pw, nil
}

func cleanSessions(ctx context.Context, st *store.Store) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := st.Q.DeleteExpiredSessions(ctx, time.Now().Unix()); err != nil && ctx.Err() == nil {
			log.Printf("cleaning sessions: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
