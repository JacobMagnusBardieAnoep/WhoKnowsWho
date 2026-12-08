package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gorilla/securecookie"
)

// useTestSessionKey gives the handlers a random session signing key for one test. main()
// normally sets sessionKey; register and login need it to set the session cookie.
func useTestSessionKey(t *testing.T) {
	t.Helper()
	previousKey := sessionKey
	sessionKey = securecookie.New(securecookie.GenerateRandomKey(32), nil)
	t.Cleanup(func() { sessionKey = previousKey })
}

// localTestDatabaseURL is the compose db service (`docker compose up -d db`). Tests use
// it unless TEST_DATABASE_URL points somewhere else, as it does in CI.
const localTestDatabaseURL = "postgresql://postgres:postgres@127.0.0.1:15432/postgres?sslmode=disable" //nolint:gosec // G101: default password of the local compose db, not a secret

// migrationsDir holds the SQL migrations that define the tables in every environment.
const migrationsDir = "../migrations"

// newTestDB gives one test an empty database with the app's tables, and points the global db at
// it. Every test gets its own PostgreSQL schema (a namespace inside the database), created from the
// same migration files as production and dropped afterwards. So tests never see each other's rows,
// and the data in the public schema, which `go run .` uses, is never touched.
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

	conn, err := sql.Open("pgx", withSearchPath(t, baseURL, schemaName))
	if err != nil {
		t.Fatalf("open test schema: %v", err)
	}
	previousDB := db
	db = conn
	t.Cleanup(func() {
		db = previousDB
		if err := conn.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	applyMigrations(t, conn)
	return conn
}

// withSearchPath adds search_path to a postgres:// URL, so every connection made from it creates
// and finds unqualified tables (users, pages) in the given schema instead of public.
func withSearchPath(t *testing.T, databaseURL, schemaName string) string {
	t.Helper()
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL must be a postgresql:// URL: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	return u.String()
}

// applyMigrations runs every migration file in name order, which is the order the postgres container
// applies them in on its first start, because each name starts with a timestamp.
func applyMigrations(t *testing.T, conn *sql.DB) {
	t.Helper()
	// os.DirFS can only open files inside migrationsDir, whatever name it is given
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
}

// testSite is the app running on a throwaway server, with a cookie jar that keeps the session
// cookie between requests like a browser. It does not follow redirects, so tests can check them.
type testSite struct {
	server *httptest.Server
	client *http.Client
}

func newTestSite(t *testing.T) *testSite {
	t.Helper()
	srv := httptest.NewServer(newMux())
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	return &testSite{
		server: srv,
		client: &http.Client{
			Jar:           jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// send sends one request and returns the status code, the Location header and the body.
// A nil form means no body.
func (s *testSite) send(t *testing.T, method, path string, form url.Values) (status int, location, body string) {
	t.Helper()
	var reqBody io.Reader
	if form != nil {
		reqBody = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(t.Context(), method, s.server.URL+path, reqBody)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, path, err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response of %s %s: %v", method, path, err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Errorf("close response of %s %s: %v", method, path, err)
	}
	return resp.StatusCode, resp.Header.Get("Location"), string(content)
}

// expectStatus sends one request and fails the test unless it answers with want.
func (s *testSite) expectStatus(t *testing.T, method, path string, form url.Values, want int) {
	t.Helper()
	if status, _, body := s.send(t, method, path, form); status != want {
		t.Fatalf("%s %s: status = %d, want %d: %s", method, path, status, want, body)
	}
}

// expectRedirect checks that a GET answers 303 See Other with the given Location.
func (s *testSite) expectRedirect(t *testing.T, path, wantLocation string) {
	t.Helper()
	status, location, body := s.send(t, http.MethodGet, path, nil)
	if status != http.StatusSeeOther || location != wantLocation {
		t.Fatalf("GET %s: status = %d, Location = %q, want 303 to %s: %s", path, status, location, wantLocation, body)
	}
}

// page fetches a page that must answer 200 and returns its HTML.
func (s *testSite) page(t *testing.T, path string) string {
	t.Helper()
	status, _, body := s.send(t, http.MethodGet, path, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: status = %d, want 200: %s", path, status, body)
	}
	return body
}
