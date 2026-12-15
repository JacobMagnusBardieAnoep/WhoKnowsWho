package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"testing"
)

// localTestDatabaseURL is the compose db service (`docker compose up -d db`). Tests use it
// unless TEST_DATABASE_URL points somewhere else, as it does in CI.
const localTestDatabaseURL = "postgresql://postgres:postgres@127.0.0.1:15432/postgres?sslmode=disable" //nolint:gosec // G101: default password of the local compose db, not a secret

// migrationsDir holds the SQL migrations that define the tables in every environment.
const migrationsDir = "../../../migrations"

// newTestDB gives one test an empty database with the app's tables. It follows
// backend/helpers_test.go: a throwaway PostgreSQL schema, created from the real migration
// files and dropped afterwards, so the data in the public schema is never touched.
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	baseURL := os.Getenv("TEST_DATABASE_URL")
	if baseURL == "" {
		baseURL = localTestDatabaseURL
	}

	admin, err := sql.Open("pgx", baseURL)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() {
		if err := admin.Close(); err != nil {
			t.Errorf("close admin connection: %v", err)
		}
	})
	if err := admin.PingContext(t.Context()); err != nil {
		t.Fatalf("connect to test database: %v\nStart it with `docker compose up -d db`, or set TEST_DATABASE_URL", err)
	}

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("random schema name: %v", err)
	}
	schemaName := "test_" + hex.EncodeToString(suffix)
	if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() {
		// t.Context() is already cancelled during cleanup
		if _, err := admin.ExecContext(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE"); err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	})

	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL must be a postgresql:// URL: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	conn, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open test schema: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})

	// Every migration file in name order, as migrations/apply.sh does
	migrations := os.DirFS(migrationsDir)
	files, err := fs.Glob(migrations, "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found in %s: %v", migrationsDir, err)
	}
	slices.Sort(files)
	for _, f := range files {
		sqlText, err := fs.ReadFile(migrations, f)
		if err != nil {
			t.Fatalf("read migration: %v", err)
		}
		if _, err := conn.ExecContext(t.Context(), string(sqlText)); err != nil {
			t.Fatalf("apply migration %s: %v", f, err)
		}
	}
	return conn
}

func TestSQLStore(t *testing.T) {
	conn := newTestDB(t)
	store := &sqlStore{db: conn}
	ctx := t.Context()

	first := &page{URL: "https://example.org/wiki/Go", Title: "Go", Language: "en", Content: "first version of the text"}
	if oc, err := store.save(ctx, first); err != nil || oc != outcomeInserted {
		t.Fatalf("first save = %q, %v; want inserted", oc, err)
	}

	// Same URL again: the row is refreshed, not duplicated
	second := &page{URL: first.URL, Title: "Go language", Language: "da", Content: "second version of the text"}
	if oc, err := store.save(ctx, second); err != nil || oc != outcomeUpdated {
		t.Fatalf("second save = %q, %v; want updated", oc, err)
	}
	var count int
	var title, language, content string
	if err := conn.QueryRowContext(ctx, `SELECT count(*), min(title), min(language), min(content) FROM pages`).Scan(&count, &title, &language, &content); err != nil {
		t.Fatal(err)
	}
	if count != 1 || title != second.Title || language != "da" || content != second.Content {
		t.Errorf("table holds %d rows, first = %q %q %q; want one row with the second version", count, title, language, content)
	}

	// A different URL with a title that is already used is skipped, and nothing is changed
	clash := &page{URL: "https://example.org/wiki/Other", Title: second.Title, Language: "en", Content: "other text"}
	_, err := store.save(ctx, clash)
	var skip *skipError
	if !errors.As(err, &skip) || skip.reason != reasonTitleTaken {
		t.Fatalf("clashing title: err = %v, want skip %q", err, reasonTitleTaken)
	}
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM pages`).Scan(&count); err != nil || count != 1 {
		t.Errorf("rows after the skipped page = %d, %v; want 1", count, err)
	}

	// Updating a page so that its title clashes with another page is skipped as well
	other := &page{URL: "https://example.org/wiki/Third", Title: "Third", Language: "en", Content: "third text"}
	if _, err := store.save(ctx, other); err != nil {
		t.Fatal(err)
	}
	other.Title = second.Title
	if _, err := store.save(ctx, other); !errors.As(err, &skip) || skip.reason != reasonTitleTaken {
		t.Errorf("update to a clashing title: err = %v, want skip %q", err, reasonTitleTaken)
	}

	// Other database errors are not skips
	bad := &page{URL: "https://example.org/wiki/Bad", Title: "Bad", Language: "xx", Content: "text"}
	if _, err := store.save(ctx, bad); err == nil || errors.As(err, &skip) {
		t.Errorf("unsupported language in the database: err = %v, want a plain error", err)
	}
}

func TestStoredPageIsSearchable(t *testing.T) {
	conn := newTestDB(t)
	store := &sqlStore{db: conn}
	p := &page{URL: "https://example.org/wiki/Cryptography", Title: "Cryptography", Language: "en", Content: "Encryption protects messages."}
	if _, err := store.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	var found int
	err := conn.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pages WHERE search_vector @@ websearch_to_tsquery('english', 'encrypted')`).Scan(&found)
	if err != nil || found != 1 {
		t.Errorf("full-text search found %d pages, %v; want 1", found, err)
	}
}
