package main

import (
	"bytes"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	minContentRunes = 200
	maxContentRunes = 250_000 // the full-text index only reads this much of a page anyway
)

// page is what the scraper stores for one web page, plus the links found on it.
type page struct {
	URL      string
	Title    string
	Language string
	Content  string
	Links    []string
}

// extractPage turns an HTML document into a page. It returns a *skipError for a page that
// should not be stored: unsupported language, no title, or too little text.
func extractPage(body []byte, pageURL *url.URL) (*page, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, &skipError{reason: reasonParseFailure, detail: err.Error()}
	}

	language := ""
	if root := findFirst(doc, func(n *html.Node) bool { return n.DataAtom == atom.Html }); root != nil {
		language = languageOf(attr(root, "lang"))
	}
	if language == "" {
		return nil, &skipError{reason: reasonLanguage}
	}

	if isDisambiguation(doc) {
		return nil, &skipError{reason: reasonDisambig}
	}

	title := pageTitle(doc)
	if title == "" {
		return nil, &skipError{reason: reasonNoTitle}
	}

	root := contentRoot(doc)
	var content contentBuilder
	collectBlocks(root, &content)
	text := content.String()
	if utf8.RuneCountInString(text) < minContentRunes {
		return nil, &skipError{reason: reasonTooLittle}
	}

	return &page{
		URL:      pageURL.String(),
		Title:    title,
		Language: language,
		Content:  text,
		Links:    pageLinks(root, pageURL),
	}, nil
}

// isDisambiguation reports whether the page is a MediaWiki disambiguation page ("Python may
// refer to: ..."). It lists other pages instead of answering anything, so it is not stored.
// MediaWiki marks one with <meta property="mw:PageProp/disambiguation">.
func isDisambiguation(doc *html.Node) bool {
	return findFirst(doc, func(n *html.Node) bool {
		return n.DataAtom == atom.Meta && attr(n, "property") == "mw:PageProp/disambiguation"
	}) != nil
}

// languageOf maps an <html lang> value to a language the database accepts, or "".
func languageOf(lang string) string {
	primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(lang)), "-")
	switch primary {
	case "da", "en":
		return primary
	}
	return ""
}

// pageTitle prefers Wikipedia's #firstHeading, then the first <h1>, then <title>.
func pageTitle(doc *html.Node) string {
	candidates := []func(n *html.Node) bool{
		func(n *html.Node) bool { return n.DataAtom == atom.H1 && attr(n, "id") == "firstHeading" },
		func(n *html.Node) bool { return n.DataAtom == atom.H1 },
		func(n *html.Node) bool { return n.DataAtom == atom.Title },
	}
	for _, match := range candidates {
		if n := findFirst(doc, match); n != nil {
			if title := nodeText(n); title != "" {
				return title
			}
		}
	}
	return ""
}

// contentRoot is the element whose text is the article: Wikipedia's #mw-content-text, else
// <main>, <article> or <body>.
func contentRoot(doc *html.Node) *html.Node {
	candidates := []func(n *html.Node) bool{
		func(n *html.Node) bool { return attr(n, "id") == "mw-content-text" },
		func(n *html.Node) bool { return n.DataAtom == atom.Main },
		func(n *html.Node) bool { return n.DataAtom == atom.Article },
		func(n *html.Node) bool { return n.DataAtom == atom.Body },
	}
	for _, match := range candidates {
		if n := findFirst(doc, match); n != nil {
			return n
		}
	}
	return doc
}

// isSkipped reports whether the text under an element is left out: scripts and page furniture,
// tables, footnote markers, reference lists and navigation boxes.
func isSkipped(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Nav, atom.Footer, atom.Table, atom.Sup:
		return true
	}
	class := attr(n, "class")
	return strings.Contains(class, "reference") || strings.Contains(class, "navbox") ||
		strings.Contains(class, "mw-editsection") // the "[edit]" links next to headings
}

func isBlock(n *html.Node) bool {
	switch n.DataAtom {
	case atom.P, atom.H2, atom.H3, atom.Li:
		return true
	}
	return false
}

// contentBuilder collects paragraphs, one per block element, up to maxContentRunes.
type contentBuilder struct {
	parts []string
	runes int
}

func (b *contentBuilder) full() bool { return b.runes >= maxContentRunes }

func (b *contentBuilder) add(text string) {
	if text == "" || b.full() {
		return
	}
	if b.runes > 0 {
		b.runes++ // the newline between paragraphs
	}
	if room := maxContentRunes - b.runes; utf8.RuneCountInString(text) > room {
		text = string([]rune(text)[:room])
	}
	b.runes += utf8.RuneCountInString(text)
	b.parts = append(b.parts, text)
}

func (b *contentBuilder) String() string { return strings.Join(b.parts, "\n") }

// collectBlocks walks the tree under n and adds the text of every paragraph, h2, h3 and list
// item that is not inside a skipped element. A list item's text includes its nested lists, so
// blocks are not searched again inside a block.
func collectBlocks(n *html.Node, b *contentBuilder) {
	for c := n.FirstChild; c != nil && !b.full(); c = c.NextSibling {
		if c.Type != html.ElementNode || isSkipped(c) {
			continue
		}
		if isBlock(c) {
			b.add(nodeText(c))
			continue
		}
		collectBlocks(c, b)
	}
}

// nodeText is the text under n with skipped elements left out and whitespace collapsed.
func nodeText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				sb.WriteString(c.Data)
			case c.Type == html.ElementNode && !isSkipped(c):
				walk(c)
			}
		}
	}
	if n.Type == html.TextNode {
		return cleanText(n.Data)
	}
	walk(n)
	return cleanText(sb.String())
}

// cleanText collapses whitespace and removes what PostgreSQL cannot store in a text column:
// NUL characters and invalid UTF-8.
func cleanText(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "�")
	return strings.Join(strings.Fields(s), " ")
}

// pageLinks returns the same-host http(s) links under root, resolved against the page URL,
// without query and fragment, deduplicated, in document order, and not the page itself. Paths with a colon are left
// out: on Wikipedia those are the File:, Special: and Help: namespaces.
func pageLinks(root *html.Node, base *url.URL) []string {
	var links []string
	self := *base
	self.Fragment, self.RawFragment, self.RawQuery = "", "", ""
	seen := map[string]bool{self.String(): true} // a link to the page itself is no new page
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if strings.Contains(attr(n, "class"), "mw-editsection") {
			return // "[edit]" links lead to the edit form, not to another article
		}
		if n.DataAtom == atom.A {
			if link, ok := normalizeLink(attr(n, "href"), base); ok && !seen[link] {
				seen[link] = true
				links = append(links, link)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return links
}

func normalizeLink(href string, base *url.URL) (string, bool) {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil || href == "" {
		return "", false
	}
	u := base.ResolveReference(ref)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host != base.Host {
		return "", false
	}
	u.Fragment, u.RawFragment = "", ""
	u.RawQuery, u.ForceQuery = "", false
	u.User = nil
	if strings.Contains(u.Path, ":") {
		return "", false
	}
	return u.String(), true
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// findFirst returns the first element under n (depth first, document order) that match accepts.
func findFirst(n *html.Node, match func(*html.Node) bool) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && match(c) {
			return c
		}
		if found := findFirst(c, match); found != nil {
			return found
		}
	}
	return nil
}
