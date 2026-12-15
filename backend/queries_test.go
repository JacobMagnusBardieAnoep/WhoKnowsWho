package main

import (
	"slices"
	"strings"
	"testing"
)

func TestCleanQuery(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "plain text", input: "go language", want: "go language"},
		{name: "surrounding spaces", input: "  go  ", want: "go"},
		{name: "only spaces", input: "   ", want: ""},
		{name: "NUL byte", input: "g\x00o", want: "go"},
		{name: "invalid UTF-8", input: "go\xff\xfe", want: "go"},
		{name: "non-ASCII is kept", input: "blåbærgrød", want: "blåbærgrød"},
		{name: "cut at the limit", input: strings.Repeat("æ", maxQueryLen+5), want: strings.Repeat("æ", maxQueryLen)},
		{
			name:  "cut does not leave half a word",
			input: strings.Repeat("a", maxQueryLen-3) + " language",
			want:  strings.Repeat("a", maxQueryLen-3),
		},
		{
			name:  "cut between two words keeps the last one",
			input: strings.Repeat("a", maxQueryLen-3) + " go more",
			want:  strings.Repeat("a", maxQueryLen-3) + " go",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanQuery(tt.input); got != tt.want {
				t.Errorf("cleanQuery(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestDropLoneDashes(t *testing.T) {
	tests := map[string]string{
		"lyngby - fc nordsjælland": "lyngby fc nordsjælland",
		"aston villa -- everton":   "aston villa everton",
		"java -applet":             "java -applet",
		"state-of-the-art":         "state-of-the-art",
		"-":                        "",
		"  go  ":                   "go",
	}
	for input, want := range tests {
		if got := dropLoneDashes(input); got != want {
			t.Errorf("dropLoneDashes(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestPrefixQuery(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "one word", input: "lang", want: "lang:*"},
		{name: "two words", input: "comp lang", want: "comp:* & lang:*"},
		{name: "non-ASCII letters and digits", input: "blåbær 42", want: "blåbær:* & 42:*"},
		{name: "quotes", input: `"go"`, want: ""},
		{name: "minus", input: "java -applet", want: ""},
		{name: "or", input: "java OR python", want: ""},
		{name: "tsquery syntax", input: "a & b | !c", want: ""},
		{name: "punctuation", input: "50%", want: ""},
		{name: "very long word", input: strings.Repeat("a", maxPrefixLen+1), want: ""},
		{name: "empty", input: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := prefixQuery(tt.input); got != tt.want {
				t.Errorf("prefixQuery(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestSearchPages(t *testing.T) {
	conn := newTestDB(t)

	// "Build tools" is added first and only mentions go in its text, so a search for "go" shows
	// whether the title match in "Go language" is ranked above it
	pages := []struct{ title, url, content, language string }{
		{"Build tools", "https://example.com/build", "Make runs the go command", "en"},
		{"Cooking", "https://example.com/cooking", "Good food takes time", "en"},
		{"Go language", "https://example.com/go", "Go is a compiled language", "en"},
		{"Sales report", "https://example.com/sales", "Sales grew 50% last year", "en"},
		{"User count", "https://example.com/users", "There were 500 users", "en"},
		{"Go sprog", "https://example.com/go-da", "Go er et sprog", "da"},
		{"Newspaper", "https://example.com/bt", "B.T. is a Danish newspaper", "en"},
	}
	for _, p := range pages {
		_, err := conn.ExecContext(t.Context(),
			`INSERT INTO pages (title, url, content, language) VALUES ($1, $2, $3, $4)`,
			p.title, p.url, p.content, p.language)
		if err != nil {
			t.Fatalf("seed page %q: %v", p.title, err)
		}
	}

	tests := []struct {
		name       string
		q          string
		language   string
		wantTitles []string
	}{
		{name: "matches title", q: "Go language", language: "en", wantTitles: []string{"Go language"}},
		{name: "matches content", q: "compiled", language: "en", wantTitles: []string{"Go language"}},
		{name: "case insensitive", q: "COMPILED", language: "en", wantTitles: []string{"Go language"}},
		{name: "other form of the word", q: "languages", language: "en", wantTitles: []string{"Go language"}},
		{name: "start of a word, when no page has the word", q: "lang", language: "en", wantTitles: []string{"Go language"}},
		{name: "start of two words", q: "comp lang", language: "en", wantTitles: []string{"Go language"}},
		{name: "a whole word is not widened to words starting with it", q: "go", language: "en", wantTitles: []string{"Go language", "Build tools"}},
		{name: "start of a word that only one page has", q: "goo", language: "en", wantTitles: []string{"Cooking"}},
		{name: "middle of a word does not match", q: "anguage", language: "en", wantTitles: []string{}},
		{name: "quotes are not tried as the start of a word", q: `"lang"`, language: "en", wantTitles: []string{}},
		{name: "minus is not tried as the start of a word", q: "lang -zzz", language: "en", wantTitles: []string{}},
		{name: "or is not tried as the start of a word", q: "lang or zzz", language: "en", wantTitles: []string{}},
		{name: "title match ranks first", q: "command or go", language: "en", wantTitles: []string{"Go language", "Build tools"}},
		{name: "pages with all the words come first", q: "go compiled", language: "en", wantTitles: []string{"Go language"}},
		{name: "any of the words, when no page has all", q: "go sales", language: "en", wantTitles: []string{"Go language", "Sales report", "Build tools"}},
		{name: "any of the words keeps a token with dots whole", q: "b.t. nyheder", language: "en", wantTitles: []string{"Newspaper"}},
		{name: "a dash between spaces separates words", q: "go - compiled", language: "en", wantTitles: []string{"Go language"}},
		{name: "several dashes between spaces", q: "go -- compiled", language: "en", wantTitles: []string{"Go language"}},
		{name: "minus is not loosened to any word", q: "go -compiled zzz", language: "en", wantTitles: []string{}},
		{name: "quotes are not loosened to any word", q: `"go sales"`, language: "en", wantTitles: []string{}},
		{name: "or is not loosened further", q: "zzz or yyy", language: "en", wantTitles: []string{}},
		{name: "only dashes", q: "- --", language: "en", wantTitles: []string{"Build tools", "Cooking", "Go language", "Sales report", "User count", "Newspaper"}},
		{name: "or gives either word", q: "sales or users", language: "en", wantTitles: []string{"Sales report", "User count"}},
		{name: "minus excludes a word", q: "go -compiled", language: "en", wantTitles: []string{"Build tools"}},
		{name: "quoted words must follow each other", q: `"compiled language"`, language: "en", wantTitles: []string{"Go language"}},
		{name: "quoted words in another order", q: `"language compiled"`, language: "en", wantTitles: []string{}},
		{name: "percent is literal", q: "50%", language: "en", wantTitles: []string{"Sales report"}},
		{name: "odd input is not an error", q: `"go ( & | !`, language: "en", wantTitles: []string{"Go language", "Build tools"}},
		{name: "only stop words", q: "the", language: "en", wantTitles: []string{}},
		{name: "NUL byte is dropped", q: "com\x00piled", language: "en", wantTitles: []string{"Go language"}},
		{name: "invalid UTF-8 is dropped", q: "compiled\xff", language: "en", wantTitles: []string{"Go language"}},
		{
			name: "very long query is cut, not an error", q: strings.Repeat("go ", 20000), language: "en",
			wantTitles: []string{"Go language", "Build tools"},
		},
		{name: "filters by language", q: "sprog", language: "da", wantTitles: []string{"Go sprog"}},
		{name: "danish word forms", q: "sproget", language: "da", wantTitles: []string{"Go sprog"}},
		{name: "start of a danish word", q: "spr", language: "da", wantTitles: []string{"Go sprog"}},
		{name: "other language not returned", q: "sprog", language: "en", wantTitles: []string{}},
		{name: "no match", q: "zzz", language: "en", wantTitles: []string{}},
		{
			name: "empty query lists the pages in the order they were added", q: "", language: "en",
			wantTitles: []string{"Build tools", "Cooking", "Go language", "Sales report", "User count", "Newspaper"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, err := searchPages(t.Context(), tt.q, tt.language)
			if err != nil {
				t.Fatalf("searchPages(%q, %q): %v", tt.q, tt.language, err)
			}
			if results == nil {
				t.Fatal("results is nil, want an empty slice so JSON encodes [] and not null")
			}
			gotTitles := []string{}
			for _, r := range results {
				gotTitles = append(gotTitles, r.Title)
			}
			if !slices.Equal(gotTitles, tt.wantTitles) {
				t.Errorf("titles = %q, want %q", gotTitles, tt.wantTitles)
			}
		})
	}
}

func TestSearchPagesTruncatesDescription(t *testing.T) {
	conn := newTestDB(t)

	_, err := conn.ExecContext(t.Context(),
		`INSERT INTO pages (title, url, content, language) VALUES ($1, $2, $3, $4)`,
		"Long page", "https://example.com/long", strings.Repeat("a", descriptionMaxLen+100), "en")
	if err != nil {
		t.Fatalf("seed long page: %v", err)
	}

	results, err := searchPages(t.Context(), "long", "en")
	if err != nil {
		t.Fatalf("searchPages: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if got := len(results[0].Description); got != descriptionMaxLen {
		t.Errorf("description length = %d, want %d", got, descriptionMaxLen)
	}
}
