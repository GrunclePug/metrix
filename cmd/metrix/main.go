package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/grunclepug/metrix/internal/db"
	"github.com/grunclepug/metrix/internal/http"
	"github.com/grunclepug/metrix/internal/model"
	"github.com/grunclepug/metrix/internal/provider"
	"github.com/joho/godotenv"
)

var Version = "dev"

func main() {
	os.Exit(run())
}

// run starts the service and returns the exit code, letting deferred cleanup run before os.Exit.
func run() int {
	// 1. Load optional .env file
	envErr := godotenv.Load()

	// METRIX_LOG_LEVEL: debug, info, warn or error.
	level := new(slog.LevelVar)
	if v := os.Getenv("METRIX_LOG_LEVEL"); v != "" {
		if err := level.UnmarshalText([]byte(v)); err != nil {
			slog.Error("invalid METRIX_LOG_LEVEL", "value", v, "err", err)
			return 1
		}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	if envErr != nil {
		slog.Info("no .env file found, relying on flags and environment variables")
	}

	// 2. Define CLI flags with environment fallbacks
	defaultAddr := os.Getenv("ADDR")
	if defaultAddr == "" {
		if port := os.Getenv("PORT"); port != "" {
			defaultAddr = ":" + port
		} else {
			defaultAddr = ":8080"
		}
	}
	addr := flag.String("addr", defaultAddr, "HTTP service address")

	// Determine data directory
	dataDir := os.Getenv("METRIX_DATA_DIR")
	if dataDir == "" {
		dataDir = "."
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		slog.Error("failed to create data directory", "dir", dataDir, "err", err)
		return 1
	}

	defaultDBPath := os.Getenv("DB_PATH")
	if defaultDBPath == "" {
		defaultDBPath = filepath.Join(dataDir, "metrix.db")
	} else if dataDir != "." && !filepath.IsAbs(defaultDBPath) {
		defaultDBPath = filepath.Join(dataDir, defaultDBPath)
	}
	dbPath := flag.String("db", defaultDBPath, "Path to SQLite configuration database")

	dsn := flag.String("dsn", os.Getenv("METRIX_DSN"), "MariaDB DSN (user:pass@tcp(host:port)/db)")
	writeMode := flag.Bool("write", os.Getenv("METRIX_WRITE") == "true", "Enable write/edit mode (modifications)")
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(Version)
		return 0
	}

	// 3. Initialize Internal Storage (SQLite)
	store, err := db.New(*dbPath)
	if err != nil {
		slog.Error("failed to initialize SQLite", "path", *dbPath, "err", err)
		return 1
	}
	defer func() {
		if err := store.Close(); err != nil {
			slog.Error("failed to close SQLite", "err", err)
		}
	}()

	// 4. Initialize Provider Registry
	reg := provider.NewRegistry()
	defer reg.Close()

	// Auto-migrate legacy METRIX_DSN into SQLite as a default datasource if provided
	if *dsn != "" {
		_, err := store.GetDatasourceByName("default")
		if err != nil {
			slog.Info("auto-migrating legacy DSN into SQLite datasource 'default'")
			err = store.CreateDatasource(model.Datasource{
				Name: "default",
				Type: "mysql",
				DSN:  *dsn,
			})
			if err != nil {
				slog.Error("failed to auto-migrate legacy DSN", "err", err)
			}
		}
	}

	// 5. Setup and Start Server
	server, err := http.NewServer(store, reg, *writeMode)
	if err != nil {
		slog.Error("failed to initialize server", "err", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("metrix starting", "addr", *addr, "version", Version, "write_mode", *writeMode)
	if err := server.Run(ctx, *addr); err != nil {
		slog.Error("server failed", "err", err)
		return 1
	}
	return 0
}
