package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/grunclepug/metrix/internal/db"
	"github.com/grunclepug/metrix/internal/http"
	"github.com/grunclepug/metrix/internal/model"
	"github.com/grunclepug/metrix/internal/provider"
	"github.com/joho/godotenv"
)

var Version = "dev"

func main() {
	// 1. Load optional .env file
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on flags and environment variables")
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
		log.Fatalf("Failed to create data directory %s: %v", dataDir, err)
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
	flag.Parse()

	// 3. Initialize Internal Storage (SQLite)
	store, err := db.New(*dbPath)
	if err != nil {
		log.Fatalf("Failed to initialize SQLite: %v", err)
	}
	defer store.Close()

	// 4. Initialize Provider Registry
	reg := provider.NewRegistry()
	defer reg.Close()

	// Auto-migrate legacy METRIX_DSN into SQLite as a default datasource if provided
	if *dsn != "" {
		_, err := store.GetDatasourceByName("default")
		if err != nil {
			log.Println("Auto-migrating legacy DSN into SQLite datasource 'default'...")
			err = store.CreateDatasource(model.Datasource{
				Name: "default",
				Type: "mysql",
				DSN:  *dsn,
			})
			if err != nil {
				log.Printf("Failed to auto-migrate legacy DSN: %v", err)
			}
		}
	}

	// 5. Setup and Start Server
	server := http.NewServer(store, reg, *writeMode)

	log.Printf("Metrix starting on %s", *addr)
	if err := server.Start(*addr); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
