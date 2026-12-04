package main

import (
	"context"
	"database/sql"
	_ "embed" // for the //go:embed seed file
	"encoding/json"
	"fmt"
	"log"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" PostgreSQL driver for database/sql
)

// db is the shared database handle, initialized by initDB() at startup.
var db *sql.DB

// maxOpenConns caps the connections the app holds open. Supabase's connection pooler only allows
// a limited number per project, so the app must not open one per concurrent request.
const maxOpenConns = 10

// The tables are not created here. They are defined by the SQL migrations in
// supabase/migrations/, which the Supabase CLI applies: `supabase start` / `supabase db reset`
// locally, `supabase db push --remote` for production. The app only expects them to exist.

// initDB connects to the PostgreSQL database in DATABASE_URL and loads the seed pages. It is
// called once from main() before the server starts handling requests.

// Go doesn't use try/catch, instead it uses if err != nil to check for errors.
// := initialize both conn and err, so they are available in the if block.
// If err is not nil, it logs a fatal error and exits the program.
// This ensures that the database connection is established successfully before proceeding.
func initDB() *sql.DB {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is not set. For local development run `supabase start` and put " +
			"DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:54322/postgres in backend/.env")
	}

	conn, err := sql.Open("pgx", dsn)
	if err != nil { // function returns nil for its error if it succeeds.
		log.Fatalf("failed to open database: %v", err)
	}
	conn.SetMaxOpenConns(maxOpenConns)

	// The error never includes the password, so it is safe to log
	if err := conn.Ping(); err != nil {
		log.Fatalf("failed to connect to database: %v", err)
	}

	if err := seedPages(context.Background(), conn); err != nil {
		log.Fatalf("failed to seed pages (have the migrations been applied?): %v", err)
	}

	fmt.Println("Database ready")
	return conn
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
