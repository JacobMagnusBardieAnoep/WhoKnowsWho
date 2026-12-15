package main

import (
	"context"
	"database/sql"
	_ "embed" // for the //go:embed seed file
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" PostgreSQL driver for database/sql
)

// db is the shared database handle, initialized by initDB() at startup.
var db *sql.DB

// maxOpenConns caps the connections the app holds open. PostgreSQL allows 100 by default, so the
// app must not open one per concurrent request.
const maxOpenConns = 10

// maxIdleTime is how long an unused connection stays open before it is closed.
const maxIdleTime = 5 * time.Minute

// The tables are not created here. They are defined by the SQL migrations in migrations/,
// which the compose migrate service applies before the app starts. The app only expects them
// to exist.

// initDB connects to the PostgreSQL database in DATABASE_URL and loads the seed pages. It is
// called once from main() before the server starts handling requests.

// Go doesn't use try/catch, instead it uses if err != nil to check for errors.
// := initialize both conn and err, so they are available in the if block.
// If err is not nil, it logs a fatal error and exits the program.
// This ensures that the database connection is established successfully before proceeding.
func initDB() *sql.DB {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is not set. For local development run `docker compose up migrate` and put " +
			"DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:15432/postgres?sslmode=disable in backend/.env")
	}

	conn, err := sql.Open("pgx", dsn)
	if err != nil { // function returns nil for its error if it succeeds.
		log.Fatalf("failed to open database: %v", err)
	}
	configurePool(conn)

	// The error never includes the password, so it is safe to log
	if err := conn.PingContext(context.Background()); err != nil {
		log.Fatalf("failed to connect to database: %v", err)
	}

	if err := seedPages(context.Background(), conn); err != nil {
		log.Fatalf("failed to seed pages (have the migrations been applied?): %v", err)
	}

	fmt.Println("Database ready")
	return conn
}

// configurePool sets how many connections the app keeps open to PostgreSQL, and for how long.
func configurePool(conn *sql.DB) {
	conn.SetMaxOpenConns(maxOpenConns)
	// Keep every open connection for the next request. Go keeps only 2 idle by default, so under
	// load it closes the others after each request and opens new ones for the next: each new
	// connection needs a DNS lookup of db and a new PostgreSQL process. In the load test on
	// 2026-12-15 one such lookup timed out while the VM's disk was busy, and a search failed.
	conn.SetMaxIdleConns(maxOpenConns)
	// Close connections that have been idle for 5 minutes, so a quiet night does not keep ten
	// PostgreSQL processes in the VM's memory
	conn.SetConnMaxIdleTime(maxIdleTime)
}

// seedPagesJSON holds the legacy app's 51 searchable pages (archived Wikipedia articles),
// exported from its old database. go:embed packs the file into the binary at build time,
// so every environment (local, CI, the VM) gets the same pages without copying any files.
//
//go:embed seed/pages.json
var seedPagesJSON []byte

// seedPage is one row of seed/pages.json.
type seedPage struct {
	Title    string `json:"title"`
	URL      string `json:"url"`
	Language string `json:"language"`
	Content  string `json:"content"`
}

// seedPages inserts the legacy pages. ON CONFLICT DO NOTHING skips pages whose title or url
// already exists, so it is safe to run on every startup.
func seedPages(ctx context.Context, conn *sql.DB) error {
	var pages []seedPage
	if err := json.Unmarshal(seedPagesJSON, &pages); err != nil {
		return fmt.Errorf("parse seed pages: %w", err)
	}

	// One transaction, so the pages are written together instead of one commit each
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	for _, p := range pages {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO pages (title, url, content, language) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
			p.Title, p.URL, p.Content, p.Language,
		)
		if err != nil {
			return fmt.Errorf("insert seed page %q: %w", p.Title, err)
		}
	}
	return tx.Commit()
}
