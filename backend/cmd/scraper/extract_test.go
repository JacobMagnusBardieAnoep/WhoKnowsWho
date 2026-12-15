package main

import (
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// wikiPage is a small page shaped like a Wikipedia article.
const wikiPage = `<!DOCTYPE html>
<html class="client-nojs" lang="en" dir="ltr">
<head><title>Go (programming language) - Wikipedia</title><style>.x{color:red}</style></head>
<body>
<nav><ul><li>Navigation item that must not appear</li></ul></nav>
<h1 id="firstHeading" class="firstHeading"><span class="mw-page-title-main">Go (programming language)</span></h1>
<div id="mw-content-text" class="mw-body-content">
<div class="mw-parser-output">
<div class="navbox"><p>Navbox text that must not appear</p></div>
<p>Go is a statically typed, compiled language designed at Google.<sup class="reference"><a href="#cite_note-1">[1]</a></sup>
It is <b>syntactically</b> similar to C, but with memory safety, garbage collection and structural typing.</p>
<script>var tracking = "script text that must not appear";</script>
<h2>History <span class="mw-editsection">[<a href="/w/index.php?action=edit">edit</a>]</span></h2>
<p>Go was designed by Robert Griesemer, Rob Pike and Ken Thompson. The language was announced in November 2009 and version 1.0 was released in March 2012.</p>
<table><tr><td>Table cell that must not appear</td></tr></table>
<ul><li>First list item with a link to <a href="/wiki/Rust_(programming_language)?oldid=1#Syntax">Rust</a></li><li>Second item</li></ul>
<div class="reflist"><ol class="references"><li>Reference list entry that must not appear</li></ol></div>
<p>See <a href="/wiki/File:Go_logo.svg">the logo</a>, <a href="/wiki/Help:Contents">help</a>, <a href="https://other.example.org/wiki/X">elsewhere</a>,
<a href="mailto:a@b.c">mail</a>, <a href="/wiki/Rust_(programming_language)">Rust again</a>, <a href="../wiki/Python#History">Python</a>,
<a href="#top">top</a> and <a href="/wiki/Disney%2B">Disney</a>.</p>
</div>
</div>
<footer><p>Footer text that must not appear</p></footer>
</body></html>`

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestExtractPage(t *testing.T) {
	pageURL := mustURL(t, "https://en.wikipedia.org/wiki/Go_(programming_language)")
	p, err := extractPage([]byte(wikiPage), pageURL)
	if err != nil {
		t.Fatalf("extractPage: %v", err)
	}
	if p.Title != "Go (programming language)" {
		t.Errorf("title = %q", p.Title)
	}
	if p.Language != "en" {
		t.Errorf("language = %q", p.Language)
	}
	if p.URL != pageURL.String() {
		t.Errorf("url = %q", p.URL)
	}

	wantParagraphs := []string{
		"Go is a statically typed, compiled language designed at Google. It is syntactically similar to C, but with memory safety, garbage collection and structural typing.",
		"History",
		"Go was designed by Robert Griesemer, Rob Pike and Ken Thompson. The language was announced in November 2009 and version 1.0 was released in March 2012.",
		"First list item with a link to Rust",
		"Second item",
		"See the logo, help, elsewhere, mail, Rust again, Python, top and Disney.",
	}
	if got := strings.Split(p.Content, "\n"); !reflect.DeepEqual(got, wantParagraphs) {
		t.Errorf("content paragraphs =\n%q\nwant\n%q", got, wantParagraphs)
	}
	for _, unwanted := range []string{"script text", "Navbox", "Table cell", "Footer", "Navigation", "Reference list", "[1]", "edit"} {
		if strings.Contains(p.Content, unwanted) {
			t.Errorf("content contains %q", unwanted)
		}
	}

	wantLinks := []string{
		"https://en.wikipedia.org/wiki/Rust_(programming_language)",
		"https://en.wikipedia.org/wiki/Python",
		"https://en.wikipedia.org/wiki/Disney%2B",
	}
	if !reflect.DeepEqual(p.Links, wantLinks) {
		t.Errorf("links =\n%q\nwant\n%q", p.Links, wantLinks)
	}
}

// filler is enough text to pass the minimum length.
var filler = strings.Repeat("Some words that make a sentence. ", 10)

func TestExtractTitleLanguageAndRoot(t *testing.T) {
	tests := []struct {
		name      string
		html      string
		wantTitle string
		wantLang  string
		wantText  string // must be in the content
		notText   string // must not be
	}{
		{
			name:      "danish with region, h1 beats title",
			html:      `<html lang="da-DK"><head><title>Tab title</title></head><body><h1>Sygdom</h1><p>` + filler + `</p></body></html>`,
			wantTitle: "Sygdom", wantLang: "da", wantText: "Some words",
		},
		{
			name:      "title element when there is no h1",
			html:      `<html lang="EN"><head><title>Only a title</title></head><body><p>` + filler + `</p></body></html>`,
			wantTitle: "Only a title", wantLang: "en", wantText: "Some words",
		},
		{
			name:      "main beats body",
			html:      `<html lang="en"><body><h1>T</h1><p>Outside main text.</p><main><p>` + filler + `</p></main></body></html>`,
			wantTitle: "T", wantLang: "en", wantText: "Some words", notText: "Outside main",
		},
		{
			name:      "article beats body when there is no main",
			html:      `<html lang="en"><body><h1>T</h1><p>Outside article text.</p><article><p>` + filler + `</p></article></body></html>`,
			wantTitle: "T", wantLang: "en", wantText: "Some words", notText: "Outside article",
		},
		{
			name:      "nul bytes and invalid utf-8 are removed",
			html:      "<html lang=\"en\"><body><h1>T</h1><p>a\x00b \xff\xfe " + filler + "</p></body></html>",
			wantTitle: "T", wantLang: "en", wantText: "ab ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := extractPage([]byte(tt.html), mustURL(t, "https://example.org/x"))
			if err != nil {
				t.Fatalf("extractPage: %v", err)
			}
			checkExtracted(t, p, tt.wantTitle, tt.wantLang, tt.wantText, tt.notText)
		})
	}
}

// checkExtracted checks the title, language and content of an extracted page. The content must
// contain wantText, must not contain notText (unless it is empty) and must be storable text.
func checkExtracted(t *testing.T, p *page, wantTitle, wantLang, wantText, notText string) {
	t.Helper()
	if p.Title != wantTitle || p.Language != wantLang {
		t.Errorf("title, language = %q, %q; want %q, %q", p.Title, p.Language, wantTitle, wantLang)
	}
	if !strings.Contains(p.Content, wantText) {
		t.Errorf("content lacks %q", wantText)
	}
	if notText != "" && strings.Contains(p.Content, notText) {
		t.Errorf("content has %q", notText)
	}
	if !utf8.ValidString(p.Content) || strings.ContainsRune(p.Content, 0) {
		t.Error("content is not storable text")
	}
}

func TestExtractSkipsDisambiguationPages(t *testing.T) {
	// The marker MediaWiki puts on a disambiguation page (seen on en.wikipedia.org/wiki/Stadion)
	html := `<html lang="en"><head><title>Stadion</title><meta property="mw:PageProp/disambiguation"></head>` +
		`<body><h1>Stadion</h1><p>Stadion may refer to: ` + filler + `</p></body></html>`
	_, err := extractPage([]byte(html), mustURL(t, "https://en.wikipedia.org/wiki/Stadion"))
	var skip *skipError
	if !errors.As(err, &skip) || skip.reason != reasonDisambig {
		t.Errorf("err = %v, want a skip with reason %q", err, reasonDisambig)
	}
}

func TestExtractSkips(t *testing.T) {
	tests := []struct {
		name       string
		html       string
		wantReason string
	}{
		{"short page", `<html lang="en"><body><h1>T</h1><p>Too short.</p></body></html>`, reasonTooLittle},
		{"text only in skipped elements", `<html lang="en"><body><h1>T</h1><table><tr><td><p>` + filler + `</p></td></tr></table></body></html>`, reasonTooLittle},
		{"french", `<html lang="fr"><body><h1>T</h1><p>` + filler + `</p></body></html>`, reasonLanguage},
		{"no lang", `<html><body><h1>T</h1><p>` + filler + `</p></body></html>`, reasonLanguage},
		{"no title", `<html lang="en"><body><p>` + filler + `</p></body></html>`, reasonNoTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := extractPage([]byte(tt.html), mustURL(t, "https://example.org/x"))
			var skip *skipError
			if !errors.As(err, &skip) || skip.reason != tt.wantReason {
				t.Errorf("err = %v, want skip %q", err, tt.wantReason)
			}
		})
	}
}

func TestExtractCapsContent(t *testing.T) {
	paragraph := "<p>" + strings.Repeat("é", 1000) + "</p>"
	doc := `<html lang="en"><body><h1>T</h1>` + strings.Repeat(paragraph, 400) + `</body></html>`
	p, err := extractPage([]byte(doc), mustURL(t, "https://example.org/x"))
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(p.Content); n != maxContentRunes {
		t.Errorf("content has %d characters, want %d", n, maxContentRunes)
	}
}
