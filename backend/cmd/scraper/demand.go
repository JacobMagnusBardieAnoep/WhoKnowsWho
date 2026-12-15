package main

// The automatic mode: the scraper decides what to fetch from the search log (search_log, see
// Docs/search/search_logging.md). It takes the searches that found nothing and fetches the
// English Wikipedia article whose title is the search.

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// wikipediaArticleBase is where English Wikipedia's articles are. robots.txt allows /wiki/;
	// its search (/w/ and /api/) is closed to crawlers, so the scraper guesses titles instead.
	wikipediaArticleBase = "https://en.wikipedia.org/wiki/"

	// maxTitleWords is the longest search that is guessed as a title. Article titles are short;
	// longer searches are questions or sentences, and guessing them only costs a request.
	maxTitleWords = 4
)

// emptySearch is a search from the log that found nothing, and how often it was made.
type emptySearch struct {
	query    string
	searches int
}

// emptySearchesSQL returns the English searches of the last $1 days that found nothing, made at
// least $2 times, most frequent first. A search that now matches an English page (because the
// scraper or anyone else added one since) is left out, so the same search is not fetched again.
// Only English: the simulator never sends a language, so it only ever sees English pages.
const emptySearchesSQL = `
WITH empty AS (
	SELECT lower(btrim(query)) AS q, count(*) AS searches
	  FROM search_log
	 WHERE searched_at > now() - make_interval(days => $1)
	   AND language = 'en'
	   AND result_count = 0
	   AND btrim(query) <> ''
	 GROUP BY lower(btrim(query))
	HAVING count(*) >= $2
)
SELECT q, searches
  FROM empty
 WHERE NOT EXISTS (SELECT 1
                     FROM pages
                    WHERE pages.language = 'en'
                      AND pages.search_vector @@ plainto_tsquery('english', empty.q))
 ORDER BY searches DESC, q`

// emptySearches reads the searches that found nothing from the search log.
func emptySearches(ctx context.Context, db *sql.DB, days, minSearches int) ([]emptySearch, error) {
	rows, err := db.QueryContext(ctx, emptySearchesSQL, days, minSearches)
	if err != nil {
		return nil, fmt.Errorf("read the search log: %w", err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err below reports any error

	var result []emptySearch
	for rows.Next() {
		var s emptySearch
		if err := rows.Scan(&s.query, &s.searches); err != nil {
			return nil, fmt.Errorf("read the search log: %w", err)
		}
		result = append(result, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the search log: %w", err)
	}
	return result, nil
}

// articleURL guesses the English Wikipedia article for a search: the words with a capital first
// letter, joined by underscores ("premier league" → .../wiki/Premier_League). Wikipedia
// redirects other spellings of a title, such as "Disney_Plus" to "Disney+". ok is false for a
// search that is unlikely to be a title: more than maxTitleWords words, no letters at all, a
// question, or a character that would lead outside the articles (":" names another namespace,
// such as Talk:).
func articleURL(query string) (u string, ok bool) {
	if strings.ContainsAny(query, "?:/#%[]{}|<>") {
		return "", false
	}
	words := strings.Fields(query)
	if len(words) == 0 || len(words) > maxTitleWords || strings.IndexFunc(query, unicode.IsLetter) < 0 {
		return "", false
	}
	for i, w := range words {
		r, size := utf8.DecodeRuneInString(w)
		words[i] = string(unicode.ToUpper(r)) + w[size:]
	}
	return wikipediaArticleBase + url.PathEscape(strings.Join(words, "_")), true
}

// guessedArticle is one search and the article URL guessed for it.
type guessedArticle struct {
	search emptySearch
	url    string
}

// guessArticles turns searches into article URLs, at most limit of them, in the order given.
// Searches that cannot be a title are left out, and so are searches that lead to a URL already
// in the list.
func guessArticles(searches []emptySearch, limit int) []guessedArticle {
	var guesses []guessedArticle
	seen := map[string]bool{}
	for _, s := range searches {
		if len(guesses) == limit {
			break
		}
		u, ok := articleURL(s.query)
		if !ok || seen[u] {
			continue
		}
		seen[u] = true
		guesses = append(guesses, guessedArticle{search: s, url: u})
	}
	return guesses
}
