package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultSeedsAreValid(t *testing.T) {
	seeds, err := parseSeeds(defaultSeeds)
	if err != nil {
		t.Fatalf("embedded seeds.txt: %v", err)
	}
	if len(seeds) < 40 {
		t.Errorf("only %d seeds", len(seeds))
	}
	for _, s := range seeds {
		if !strings.HasPrefix(s, "https://en.wikipedia.org/") && !strings.HasPrefix(s, "https://da.wikipedia.org/") {
			t.Errorf("unexpected seed host: %s", s)
		}
	}
}

func TestBuiltinSeeds(t *testing.T) {
	seeds, err := chooseSeeds(t.Context(), options{seeds: builtinSeeds}, nil, io.Discard)
	if err != nil {
		t.Fatalf("chooseSeeds(builtin): %v", err)
	}
	want, _ := parseSeeds(defaultSeeds)
	if !reflect.DeepEqual(seeds, want) {
		t.Errorf("-seeds builtin gave %d URLs, want the %d in seeds.txt", len(seeds), len(want))
	}
}

func TestSeedsFromSearchLog(t *testing.T) {
	db := newTestDB(t)
	for range 3 {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO search_log (query, language, result_count, source)
			VALUES ('la liga', 'en', 0, 'page'), ('what is the best language for iot?', 'en', 0, 'page')`); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	seeds, err := chooseSeeds(t.Context(), options{days: 30, minSearches: 2, maxPages: 10}, db, &out)
	if err != nil {
		t.Fatalf("chooseSeeds: %v", err)
	}
	if want := []string{wikipediaArticleBase + "La_Liga"}; !reflect.DeepEqual(seeds, want) {
		t.Errorf("seeds = %v, want %v", seeds, want)
	}
	for _, want := range []string{"2 searches found nothing", "1 of them tried", `guess    "la liga" (3 searches) -> ` + wikipediaArticleBase + "La_Liga"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestParseSeeds(t *testing.T) {
	got, err := parseSeeds("# comment\n\n  https://example.org/a  \nhttps://example.org/a#frag\nhttp://example.org/b\n")
	if err != nil || len(got) != 2 || got[0] != "https://example.org/a" || got[1] != "http://example.org/b" {
		t.Errorf("parseSeeds = %v, %v", got, err)
	}

	for _, bad := range []string{"", "# only comments\n", "not a url\n", "ftp://example.org/file\n", "/relative/path\n", "https://example.org/a # trailing comment\n"} {
		if _, err := parseSeeds(bad); err == nil {
			t.Errorf("parseSeeds(%q) accepted invalid input", bad)
		}
	}
}

func TestRunExitCodes(t *testing.T) {
	site, _, _, _ := newCrawlSite(t, testRobots)
	dir := t.TempDir()
	good := filepath.Join(dir, "seeds.txt")
	if err := os.WriteFile(good, []byte("# test\n"+site.URL+"/b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(bad, []byte("nonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	noEnv := func(string) string { return "" }
	unreachable := func(string) string {
		return "postgresql://postgres:x@127.0.0.1:1/postgres?sslmode=disable&connect_timeout=2"
	}

	tests := []struct {
		name     string
		args     []string
		getenv   func(string) string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"help", []string{"-h"}, noEnv, 0, "", "-dry-run"},
		{"unknown flag", []string{"-nope"}, noEnv, 2, "", "flag provided but not defined"},
		{"dry run needs no database", []string{"-seeds", good, "-dry-run", "-delay", "1ms"}, noEnv, 0, "extracted", ""},
		{"invalid seeds file", []string{"-seeds", bad, "-dry-run"}, noEnv, 1, "", "invalid seeds"},
		{"missing seeds file", []string{"-seeds", filepath.Join(dir, "missing.txt"), "-dry-run"}, noEnv, 1, "", "read seeds"},
		{"database url missing", []string{"-seeds", good}, noEnv, 1, "", "DATABASE_URL is not set"},
		{"reading the search log needs the database, also in a dry run", []string{"-dry-run"}, noEnv, 1, "", "DATABASE_URL is not set"},
		{"days must be at least 1", []string{"-days", "0"}, noEnv, 2, "", "must be at least 1"},
		{"min-searches must be at least 1", []string{"-min-searches", "0"}, noEnv, 2, "", "must be at least 1"},
		{"database unreachable", []string{"-seeds", good}, unreachable, 1, "", "connect to database"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(t.Context(), tt.args, tt.getenv, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d\nstdout: %s\nstderr: %s", code, tt.wantCode, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), tt.wantOut) {
				t.Errorf("stdout lacks %q: %s", tt.wantOut, stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr lacks %q: %s", tt.wantErr, stderr.String())
			}
		})
	}
}
