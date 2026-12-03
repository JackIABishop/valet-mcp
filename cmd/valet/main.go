// Command valet serves a local wardrobe database over MCP stdio.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/JackIABishop/valet-mcp/internal/db"
	"github.com/JackIABishop/valet-mcp/internal/mcp"
)

const version = "0.1.0-preview"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "valet:", err)
		os.Exit(1)
	}
}

func run() error {
	dbPath := flag.String("db", "", "database path (default: user config directory/valet-mcp/wardrobe.db)")
	backup := flag.String("backup", "", "write a consistent backup and exit")
	restore := flag.String("restore", "", "restore a backup into --db and exit")
	force := flag.Bool("force", false, "allow restore to replace an existing database")
	demo := flag.Bool("demo", false, "create synthetic starter items/preferences in an empty database and exit")
	readOnly := flag.Bool("read-only-tools", false, "expose only the five query tools (startup still initialises the database)")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	modes := 0
	for _, enabled := range []bool{*backup != "", *restore != "", *demo} {
		if enabled {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("--backup, --restore and --demo cannot be combined")
	}
	if *dbPath == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir := filepath.Join(base, "valet-mcp")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		*dbPath = filepath.Join(dir, "wardrobe.db")
	}
	if *restore != "" {
		return db.RestoreFile(context.Background(), *restore, *dbPath, *force)
	}
	conn, err := db.Open(*dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *backup != "" {
		return db.BackupFile(ctx, conn, *backup)
	}
	if *demo {
		return db.LoadDemo(ctx, conn)
	}
	tools := mcp.WardrobeTools(conn)
	if *readOnly {
		tools = mcp.ReadOnlyTools(tools)
	}
	server, err := mcp.NewServer("valet", version, mcp.ServerInstructions, tools)
	if err != nil {
		return err
	}
	return server.Serve(ctx, os.Stdin, os.Stdout)
}
