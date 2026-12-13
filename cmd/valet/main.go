// Command valet serves a wardrobe database to an AI stylist over MCP.
//
// Transport is a flag, not an architecture. With no flags it serves MCP over
// stdio, for Claude Desktop and other local clients: no hosting, no public URL
// and no cost. --http serves the same tools over Streamable HTTP, plus a small
// web interface, for remote clients such as a claude.ai custom connector.
//
// The subcommands manage the database itself: demo, import, export and config.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/JackIABishop/valet-mcp/examples"
	"github.com/JackIABishop/valet-mcp/internal/db"
	"github.com/JackIABishop/valet-mcp/internal/fit"
	"github.com/JackIABishop/valet-mcp/internal/mcp"
	"github.com/JackIABishop/valet-mcp/internal/portable"
	valetweb "github.com/JackIABishop/valet-mcp/internal/web"
)

// version is overwritten at release time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `Valet serves a wardrobe database to an AI stylist over MCP.

Usage:
  valet [--db FILE] [--read-only-tools] serve MCP over stdio (default)
  valet [--db FILE] --http :8080        serve MCP and the web UI over HTTP
  valet demo   [--db FILE] [--force]    create a database with a demo wardrobe
  valet import [--db FILE] WARDROBE.json
  valet export [--db FILE] [OUT.json]   write the whole wardrobe as JSON
  valet config [--db FILE] list|get KEY|set KEY VALUE|unset KEY
  valet [--db FILE] --backup FILE       consistent online backup
  valet --db FILE --restore FILE [--force]
  valet version

The database defaults to valet/valet.db in your user config folder
(~/Library/Application Support on macOS, ~/.config on Linux, %AppData% on
Windows) and is created on first use. --read-only-tools hides every tool that
changes the wardrobe.
HTTP mode reads its access token from VALET_TOKEN, and extra browser origins
allowed to call it (comma-separated) from VALET_ALLOWED_ORIGINS.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "valet: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "demo":
			return runDemo(args[1:])
		case "import":
			return runImport(args[1:])
		case "export":
			return runExport(args[1:])
		case "config":
			return runConfig(args[1:])
		case "version", "--version", "-v":
			fmt.Println("valet", version)
			return nil
		case "help", "--help", "-h":
			fmt.Print(usage)
			return nil
		}
	}
	return runServe(args)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("valet", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	var (
		dbPath      = fs.String("db", defaultDB(), "path to the wardrobe database")
		readOnly    = fs.Bool("read-only-tools", false, "expose only the read tools; nothing can change the wardrobe")
		httpAddr    = fs.String("http", "", "serve the web UI and MCP over HTTP on this address, e.g. :8080 (default: stdio MCP)")
		backupPath  = fs.String("backup", "", "write a consistent online backup to this path, then exit")
		restorePath = fs.String("restore", "", "restore this backup into --db, then exit")
		force       = fs.Bool("force", false, "allow --restore to replace an existing --db file")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unknown command %q; run valet help", fs.Arg(0))
	}
	if *backupPath != "" && *restorePath != "" {
		return errors.New("--backup and --restore cannot be used together")
	}
	if *restorePath != "" {
		if err := db.RestoreFile(context.Background(), *restorePath, *dbPath, *force); err != nil {
			return fmt.Errorf("restore database: %w", err)
		}
		fmt.Fprintf(os.Stderr, "restored %s from %s\n", *dbPath, *restorePath)
		return nil
	}

	conn, err := openDB(*dbPath)
	if err != nil {
		return fmt.Errorf("open wardrobe database: %w", err)
	}
	defer conn.Close()
	if *backupPath != "" {
		if err := db.BackupFile(context.Background(), conn, *backupPath); err != nil {
			return fmt.Errorf("back up database: %w", err)
		}
		fmt.Fprintf(os.Stderr, "backed up %s to %s\n", *dbPath, *backupPath)
		return nil
	}

	instructions, err := serverInstructions(conn)
	if err != nil {
		return err
	}
	tools := mcp.WardrobeTools(conn)
	if *readOnly {
		tools = mcp.ReadOnly(tools)
	}
	server, err := mcp.NewServer("valet", version, instructions, tools)
	if err != nil {
		return fmt.Errorf("build MCP server: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *httpAddr != "" {
		return serveHTTP(ctx, conn, server, *httpAddr, *dbPath)
	}
	return serveStdio(ctx, server, *dbPath)
}

// defaultDB is where the wardrobe lives when --db is not given: in the user's
// config folder, not wherever the command happens to be run from, so every
// client and every shell finds the same database.
func defaultDB() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return "valet.db"
	}
	return filepath.Join(base, "valet", "valet.db")
}

// openDB opens path, creating its folder first.
func openDB(path string) (*sql.DB, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return db.Open(path)
}

// serverInstructions are the owner's own, if set, and the generic default
// otherwise. They are read once at start-up: restart after changing them.
func serverInstructions(conn *sql.DB) (string, error) {
	custom, ok, err := db.GetSetting(context.Background(), conn, db.SettingInstructions)
	if err != nil {
		return "", err
	}
	if ok && strings.TrimSpace(custom) != "" {
		return custom, nil
	}
	return mcp.DefaultInstructions, nil
}

func runDemo(args []string) error {
	fs := flag.NewFlagSet("valet demo", flag.ContinueOnError)
	dbPath := fs.String("db", "demo.db", "where to create the demo database")
	force := fs.Bool("force", false, "replace the file if it already exists")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if _, err := os.Stat(*dbPath); err == nil {
		if !*force {
			return fmt.Errorf("%s already exists; pass --force to replace it", *dbPath)
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(*dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove old demo: %w", err)
			}
		}
	}

	doc, err := portable.Read(bytes.NewReader(examples.DemoWardrobe))
	if err != nil {
		return err
	}
	// Dates in the file are fixed; shifting them so the last fit was
	// yesterday keeps cooldowns and staleness meaningful whenever it is built.
	if err := doc.ShiftOutfits(time.Now().AddDate(0, 0, -1)); err != nil {
		return err
	}

	conn, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := portable.Import(context.Background(), conn, doc); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Created %s: %d items, %d logged fits, %d style rules, owned by \"Alex\".\n",
		*dbPath, len(doc.Items), len(doc.Outfits), len(doc.StyleBrief))
	fmt.Fprintf(os.Stderr, "Serve it with: valet --db %s\n", *dbPath)
	return nil
}

func runImport(args []string) error {
	fs := flag.NewFlagSet("valet import", flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB(), "database to import into; must hold no wardrobe yet")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: valet import [--db FILE] WARDROBE.json")
	}

	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	doc, err := portable.Read(f)
	if err != nil {
		return err
	}

	conn, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := portable.Import(context.Background(), conn, doc); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Imported %d items, %d directions, %d outfits and %d style rules into %s.\n",
		len(doc.Items), len(doc.Directions), len(doc.Outfits), len(doc.StyleBrief), *dbPath)
	return nil
}

func runExport(args []string) error {
	fs := flag.NewFlagSet("valet export", flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB(), "database to export")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("usage: valet export [--db FILE] [OUT.json]")
	}
	if _, err := os.Stat(*dbPath); err != nil {
		return fmt.Errorf("no database at %s", *dbPath)
	}

	conn, err := db.Open(*dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	doc, err := portable.Export(context.Background(), conn)
	if err != nil {
		return err
	}

	var out io.Writer = os.Stdout
	if fs.NArg() == 1 {
		f, err := os.OpenFile(fs.Arg(0), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	return portable.Write(out, doc)
}

func runConfig(args []string) error {
	fs := flag.NewFlagSet("valet config", flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB(), "database to configure")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		rest = []string{"list"}
	}

	conn, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx := context.Background()

	switch {
	case rest[0] == "list" && len(rest) == 1:
		set, err := db.Settings(ctx, conn)
		if err != nil {
			return err
		}
		values := map[string]string{}
		for _, kv := range set {
			values[kv[0]] = kv[1]
		}
		keys := make([]string, 0, len(db.KnownSettings))
		for k := range db.KnownSettings {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v, ok := values[k]
			if !ok {
				v = "(default)"
			} else if strings.Contains(v, "\n") || len(v) > 60 {
				v = fmt.Sprintf("(%d characters; valet config get %s)", len(v), k)
			}
			fmt.Printf("%-16s %s\n%-16s   %s\n", k, v, "", db.KnownSettings[k])
		}
		return nil
	case rest[0] == "get" && len(rest) == 2:
		v, ok, err := db.GetSetting(ctx, conn, rest[1])
		if err != nil {
			return err
		}
		if !ok {
			if rest[1] == db.SettingInstructions {
				v = mcp.DefaultInstructions
			} else {
				return fmt.Errorf("%s is not set", rest[1])
			}
		}
		fmt.Println(v)
		return nil
	case rest[0] == "set" && len(rest) == 3:
		value := rest[2]
		if value == "-" {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			value = strings.TrimRight(string(b), "\n")
		}
		if err := validateSetting(rest[1], value); err != nil {
			return err
		}
		return db.SetSetting(ctx, conn, rest[1], value)
	case rest[0] == "unset" && len(rest) == 2:
		return db.UnsetSetting(ctx, conn, rest[1])
	}
	return errors.New("usage: valet config [--db FILE] list | get KEY | set KEY VALUE | unset KEY  (VALUE - reads stdin)")
}

// validateSetting catches a bad value when it is set, rather than on the next
// logged fit.
func validateSetting(key, value string) error {
	switch key {
	case db.SettingFitDateFormat:
		_, err := fit.DateLayout(value)
		return err
	case db.SettingFitLabels:
		var labels map[string]string
		if err := json.Unmarshal([]byte(value), &labels); err != nil {
			return fmt.Errorf(`%s must be a JSON object, e.g. {"wearable":"Tracker"}: %w`, key, err)
		}
		for role := range labels {
			if !fit.KnownRole(role) {
				return fmt.Errorf("%q is not a fit card role; roles are: %s", role, strings.Join(fit.Roles(), ", "))
			}
		}
	}
	return nil
}

func serveStdio(ctx context.Context, server *mcp.Server, dbPath string) error {
	// stdout is the protocol channel, so every diagnostic goes to stderr.
	// A stray log line on stdout corrupts the JSON-RPC stream.
	fmt.Fprintf(os.Stderr, "valet %s serving MCP over stdio (database: %s)\n", version, dbPath)

	if err := server.Serve(ctx, os.Stdin, os.Stdout); err != nil {
		return fmt.Errorf("serve stdio: %w", err)
	}
	return nil
}

func serveHTTP(ctx context.Context, conn *sql.DB, server *mcp.Server, addr, dbPath string) error {
	// The token comes from the environment rather than a flag: a flag is
	// visible to anyone who can run ps.
	token := os.Getenv("VALET_TOKEN")
	if token == "" {
		return errors.New("VALET_TOKEN is not set.\n" +
			"  Generate one:  openssl rand -hex 32\n" +
			"  Then:          VALET_TOKEN=<token> valet --http :8080\n" +
			"  Connector:     https://<host>/mcp/<token>, or /mcp with Authorization: Bearer <token>")
	}

	mcpHandler, err := mcp.HTTPHandler(server, token, mcp.HTTPOptions{
		AllowedOrigins: strings.Split(os.Getenv("VALET_ALLOWED_ORIGINS"), ","),
	})
	if err != nil {
		return fmt.Errorf("build HTTP handler: %w", err)
	}
	webHandler, err := valetweb.NewHandler(conn, token)
	if err != nil {
		return fmt.Errorf("build web handler: %w", err)
	}

	root := http.NewServeMux()
	root.Handle("/mcp/", mcpHandler)
	root.Handle("/mcp", mcpHandler)
	root.Handle("/", webHandler)
	mcp.SetLogWriter(os.Stderr)

	srv := &http.Server{
		Addr:              addr,
		Handler:           root,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// The token is never logged: it is the whole of the authentication.
	fmt.Fprintf(os.Stderr, "valet %s serving web UI and MCP over HTTP on %s (database: %s)\n",
		version, addr, dbPath)

	errs := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs <- fmt.Errorf("listen on %s: %w", addr, err)
			return
		}
		errs <- nil
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shut down: %w", err)
		}
		return nil
	}
}
