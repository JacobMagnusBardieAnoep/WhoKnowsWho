package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestArticleURL(t *testing.T) {
	tests := []struct {
		query string
		want  string // "" when no guess should be made
	}{
		{"premier league", wikipediaArticleBase + "Premier_League"},
		{"python", wikipediaArticleBase + "Python"},
		{"  anders   holch povlsen ", wikipediaArticleBase + "Anders_Holch_Povlsen"},
		{"ødegaard", wikipediaArticleBase + "%C3%98degaard"},
		{"disney+", wikipediaArticleBase + "Disney+"},
		{"b.t.", wikipediaArticleBase + "B.t."},
		{"lyngby - fc nordsjælland", wikipediaArticleBase + "Lyngby_-_Fc_Nordsj%C3%A6lland"},
		{"what is the best programming language for iot?", ""}, // a question
		{"how to manage dependencies in docker", ""},           // more than four words
		{"talk:python", ""}, // another namespace
		{"special:random", ""},
		{"a/b", ""},
		{"100%", ""},
		{"   ", ""},
		{"!=!=!=", ""}, // no letters
		{"======", ""},
	}
	for _, tt := range tests {
		got, ok := articleURL(tt.query)
		if ok != (tt.want != "") || got != tt.want {
			t.Errorf("articleURL(%q) = %q, %v; want %q", tt.query, got, ok, tt.want)
		}
	}
}

func TestGuessArticles(t *testing.T) {
	searches := []emptySearch{
		{"premier league", 36},
		{"what is the best programming language for iot?", 10}, // no guess
		{"Premier League", 5},                                  // same URL as the first
		{"la liga", 39},
		{"yorick", 4},
	}
	var got []string
	for _, g := range guessArticles(searches, 2) {
		got = append(got, g.url)
	}
	want := []string{wikipediaArticleBase + "Premier_League", wikipediaArticleBase + "La_Liga"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("guesses = %v, want %v", got, want)
	}
}

func TestEmptySearches(t *testing.T) {
	db := newTestDB(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	logSearch := func(query, language string, results, times int, daysAgo int) {
		t.Helper()
		for range times {
			exec(`INSERT INTO search_log (searched_at, query, language, result_count, source)
			      VALUES (now() - make_interval(days => $1), $2, $3, $4, 'api')`, daysAgo, query, language, results)
		}
	}
	logSearch("premier league", "en", 0, 3, 1)
	logSearch("Premier League", "en", 0, 1, 2) // counted with the line above: 4 in all
	logSearch("la liga", "en", 0, 2, 3)
	logSearch("python", "en", 5, 9, 1)       // found something
	logSearch("sygdom", "da", 0, 6, 1)       // not English
	logSearch("tottenham", "en", 0, 1, 1)    // made only once
	logSearch("aston villa", "en", 0, 5, 40) // too long ago
	logSearch("simone biles", "en", 0, 3, 1)
	logSearch("   ", "en", 0, 4, 1) // empty
	// A page that now answers "simone biles", so it must not be fetched again
	exec(`INSERT INTO pages (title, url, language, content) VALUES ($1, $2, 'en', $3)`,
		"Simone Biles", "https://en.wikipedia.org/wiki/Simone_Biles",
		"Simone Biles is an American artistic gymnast. "+strings.Repeat("More text. ", 20))

	got, err := emptySearches(ctx, db, 30, 2)
	if err != nil {
		t.Fatalf("emptySearches: %v", err)
	}
	want := []emptySearch{{"premier league", 4}, {"la liga", 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("emptySearches = %v, want %v", got, want)
	}
}
