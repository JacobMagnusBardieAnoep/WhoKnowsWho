package main

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"
)

// loggedSearch is one row of search_log, without its id and time.
type loggedSearch struct {
	query, language, source string
	resultCount             int
}

// TestSearchesAreLogged checks that the search page and the API each write one row per
// answered search, with the result count, and that a rejected request writes none.
func TestSearchesAreLogged(t *testing.T) {
	conn := newTestDB(t)
	if err := seedPages(t.Context(), conn); err != nil {
		t.Fatalf("seed pages: %v", err)
	}
	site := newTestSite(t)

	site.page(t, "/?q=javascript")
	site.page(t, "/?q=zqxvwk")
	site.expectStatus(t, http.MethodGet, "/api/search?q=python&language=en", nil, http.StatusOK)
	site.expectStatus(t, http.MethodGet, "/api/search?q=python&language="+strings.Repeat("x", 40), nil, http.StatusOK)
	// Rejected (no q): not an answered search, so nothing is logged
	site.expectStatus(t, http.MethodGet, "/api/search", nil, http.StatusUnprocessableEntity)
	// A plain visit to the frontpage is not a search
	site.page(t, "/")

	got := readSearchLog(t, conn)
	want := []loggedSearch{
		{query: "javascript", language: "en", source: searchSourcePage},
		{query: "zqxvwk", language: "en", source: searchSourcePage, resultCount: 0},
		{query: "python", language: "en", source: searchSourceAPI},
		{query: "python", language: strings.Repeat("x", maxLoggedLanguageLen), source: searchSourceAPI, resultCount: 0},
	}
	if len(got) != len(want) {
		t.Fatalf("search_log has %d rows, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.query != w.query || g.language != w.language || g.source != w.source {
			t.Errorf("row %d = %+v, want query %q, language %q, source %q", i, g, w.query, w.language, w.source)
		}
	}
	// The seed pages have JavaScript and Python pages; the other two searches find nothing
	if got[0].resultCount == 0 || got[2].resultCount == 0 {
		t.Errorf("searches that find pages are logged with 0 results: %+v", got)
	}
	if got[1].resultCount != 0 || got[3].resultCount != 0 {
		t.Errorf("searches that find nothing are logged with results: %+v", got)
	}
}

func readSearchLog(t *testing.T, conn *sql.DB) []loggedSearch {
	t.Helper()
	rows, err := conn.QueryContext(t.Context(),
		`SELECT query, language, source, result_count FROM search_log ORDER BY id`)
	if err != nil {
		t.Fatalf("read search_log: %v", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Errorf("close search_log rows: %v", err)
		}
	}()
	var logged []loggedSearch
	for rows.Next() {
		var s loggedSearch
		if err := rows.Scan(&s.query, &s.language, &s.source, &s.resultCount); err != nil {
			t.Fatalf("scan search_log: %v", err)
		}
		logged = append(logged, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read search_log: %v", err)
	}
	return logged
}
