package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

// pgUniqueViolation is the PostgreSQL error code for a broken UNIQUE constraint.
const pgUniqueViolation = "23505"

// errUserExists is returned by createUser when the username or email is already registered.
var errUserExists = errors.New("username or email already taken")

// getUserByUsername looks up a single user by username. It returns (nil, nil)
// when no such user exists, so callers can distinguish "not found" from a
// real query error without checking sql.ErrNoRows themselves.
// The query runs in the request's context, so it stops when the client gives up instead of
// waiting on a stalled database.
func getUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	err := db.QueryRowContext(
		ctx,
		`SELECT id, username, password, must_change_password FROM users WHERE username = $1`,
		username,
	).Scan(&u.ID, &u.Username, &u.Password, &u.MustChangePassword)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// createUser inserts a new user with an already hashed password. It relies on the
// UNIQUE constraints on username and email instead of checking first, so two
// simultaneous registrations for the same name can't both succeed. It returns the new
// user's id, so the caller can log the user in straight away.
func createUser(ctx context.Context, username, email string, hashedPassword []byte) (int, error) {
	// PostgreSQL has no LastInsertId, so the INSERT returns the new id itself
	var id int
	err := db.QueryRowContext(
		ctx,
		`INSERT INTO users (username, email, password) VALUES ($1, $2, $3) RETURNING id`,
		username, email, string(hashedPassword),
	).Scan(&id)

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return 0, errUserExists
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// updatePassword stores a new, already hashed password for a user and clears the
// must_change_password flag in the same statement, so a user can't end up with the new password
// and still be flagged, or unflagged with the old one.
func updatePassword(ctx context.Context, userID int, hashedPassword []byte) error {
	_, err := db.ExecContext(
		ctx,
		`UPDATE users SET password = $1, must_change_password = 0 WHERE id = $2`,
		string(hashedPassword), userID,
	)
	return err
}

const (
	maxSearchResults  = 50   // hard cap until real pagination exists
	descriptionMaxLen = 200  // characters of content shown as a preview
	maxQueryLen       = 1000 // characters of a search that are used; the rest is cut off
	maxPrefixLen      = 64   // longer "words" are not tried as the start of a word
)

// searchConfig returns the PostgreSQL text search configuration for a page language. It decides
// how words are split, which stop words are dropped and how words are reduced to their stem.
// It must match the CASE in the search_vector column (see migrations/), otherwise the query and
// the stored words are normalised differently and stop matching.
func searchConfig(language string) string {
	if language == "da" {
		return "danish"
	}
	return "english"
}

// cleanQuery removes what PostgreSQL refuses in a search: NUL bytes and invalid UTF-8 make it
// reject the parameter, and a query of many thousands of words runs into its stack depth limit.
// Without this, such a search would be an error instead of a result.
func cleanQuery(q string) string {
	q = strings.ToValidUTF8(strings.ReplaceAll(q, "\x00", ""), "")
	if runes := []rune(q); len(runes) > maxQueryLen {
		cutInsideWord := !unicode.IsSpace(runes[maxQueryLen])
		q = string(runes[:maxQueryLen])
		// Half a word at the end would be searched for as a word of its own and match nothing
		if i := strings.LastIndexFunc(q, unicode.IsSpace); cutInsideWord && i >= 0 {
			q = q[:i]
		}
	}
	return strings.TrimSpace(q)
}

// searchPages returns the pages in the given language that match q, best match first. It tries,
// in this order, until one finds something:
//
//  1. pages with all the words (matchingPages)
//  2. pages with words that start with the typed words (matchingPages)
//  3. pages with any of the words (anyWordPages), unless the search uses quotes, a minus or `or`:
//     those ask for something precise, and loosening it would return what the user excluded.
//
// A dash between spaces, as in "lyngby - fc nordsjælland", is dropped first: it separates two
// names, and websearch_to_tsquery would otherwise read it as "without the next word".
func searchPages(ctx context.Context, q, language string) ([]SearchResult, error) {
	q = dropLoneDashes(cleanQuery(q))
	results, err := matchingPages(ctx, q, language)
	if err != nil || len(results) > 0 || q == "" || usesSearchSyntax(q) {
		return results, err
	}
	return anyWordPages(ctx, q, language)
}

// matchingPages returns the pages in the given language that match q, best match first.
//
// It uses PostgreSQL full-text search: the words of every page are stored in normalised form in
// pages.search_vector, with a GIN index from each word to its pages, so a search looks the
// words up instead of reading every page. Matching is on whole words and their stem ("languages"
// finds "language"). When no page has the words, they are tried as the start of a word ("lang").
//
// websearch_to_tsquery reads q like a search engine does and never fails on odd input: all
// words must match, "quoted words" must follow each other, `or` gives either word and -word
// excludes a word.
func matchingPages(ctx context.Context, q, language string) ([]SearchResult, error) {
	q = cleanQuery(q)
	if q == "" {
		// Nothing to match on (the frontpage's Search button with an empty box): list the
		// pages in the order they were added
		return queryPages(ctx,
			`SELECT title, url, substr(content, 1, $1) FROM pages
			 WHERE language = $2
			 ORDER BY id
			 LIMIT $3`,
			descriptionMaxLen, language, maxSearchResults,
		)
	}

	// ts_rank scores a page by how often the words occur, and a word in the title (weight A)
	// counts more than one in the text (weight B). id breaks ties, so the order is stable.
	results, err := queryPages(ctx,
		`SELECT title, url, substr(content, 1, $1)
		 FROM pages, websearch_to_tsquery($2::regconfig, $3) AS query
		 WHERE language = $4 AND search_vector @@ query
		 ORDER BY ts_rank(search_vector, query) DESC, id
		 LIMIT $5`,
		descriptionMaxLen, searchConfig(language), q, language, maxSearchResults,
	)
	if err != nil || len(results) > 0 {
		return results, err
	}

	// No page has these words. Try them as the start of a word, so that "lang" finds
	// "language". Only as a second attempt: done for every search, "go" would also return the
	// pages with "good" and "google" in them.
	prefixes := prefixQuery(q)
	if prefixes == "" {
		return results, nil
	}
	return queryPages(ctx,
		`SELECT title, url, substr(content, 1, $1)
		 FROM pages, to_tsquery($2::regconfig, $3) AS query
		 WHERE language = $4 AND search_vector @@ query
		 ORDER BY ts_rank(search_vector, query) DESC, id
		 LIMIT $5`,
		descriptionMaxLen, searchConfig(language), prefixes, language, maxSearchResults,
	)
}

// Where a logged search came from, stored in search_log.source
const (
	searchSourcePage = "page" // the search page, GET /?q=
	searchSourceAPI  = "api"  // GET /api/search
)

const (
	maxLoggedLanguageLen = 16              // the language parameter is free text; longer values are cut
	searchLogTimeout     = 2 * time.Second // a slow database must not hold up the search response long
)

// logSearch stores one answered search in search_log: what was searched, in which language,
// where from and how many results it found, but nothing about who searched. Searches that
// failed are not logged, as their result count would say "nothing found" when the search
// never ran. Writing the row can fail without failing the search: the error is only logged.
func logSearch(ctx context.Context, q, language, source string, resultCount int) {
	// The row is written even if the user has already closed the page
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchLogTimeout)
	defer cancel()

	language = cleanQuery(language)
	if runes := []rune(language); len(runes) > maxLoggedLanguageLen {
		language = string(runes[:maxLoggedLanguageLen])
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO search_log (query, language, result_count, source) VALUES ($1, $2, $3, $4)`,
		cleanQuery(q), language, resultCount, source,
	); err != nil {
		log.Printf("log search: %v", err)
	}
}

// prefixQuery turns "comp lang" into "comp:* & lang:*", a to_tsquery that matches pages with a
// word starting with each of the typed words. It returns "" when the search should not be
// tried that way: when it uses quotes, a minus or `or`, which mean something else than "starts
// with", or has other characters that to_tsquery would read as syntax.
func prefixQuery(q string) string {
	words := strings.Fields(q)
	for i, word := range words {
		if strings.EqualFold(word, "or") || utf8.RuneCountInString(word) > maxPrefixLen {
			return ""
		}
		for _, r := range word {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				return ""
			}
		}
		words[i] = word + ":*"
	}
	return strings.Join(words, " & ")
}

// queryPages runs a query that selects title, url and description, and returns the rows. The
// result is never nil, so that it encodes to JSON as [] and not as null.
func queryPages(ctx context.Context, query string, args ...any) (results []SearchResult, err error) {
	results = []SearchResult{}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		closeErr := rows.Close()
		if err == nil && closeErr != nil {
			err = closeErr
		}
	}()

	for rows.Next() {
		var r SearchResult
		if scanErr := rows.Scan(&r.Title, &r.URL, &r.Description); scanErr != nil {
			return nil, scanErr
		}
		results = append(results, r)
	}
	return results, rows.Err()
}

// anyWordPages returns the pages in the given language that have at least one of the words in q,
// the pages with the most of them first. plainto_tsquery normalises the words exactly like
// the other attempts and joins them with & (and); swapping that for | (or) gives "any of the
// words". It keeps a token such as "b.t." whole, where splitting the text on punctuation would
// search for the single letters b and t, which match almost every page.
func anyWordPages(ctx context.Context, q, language string) ([]SearchResult, error) {
	return queryPages(ctx,
		`SELECT title, url, substr(content, 1, $1)
		 FROM pages,
		      CAST(replace(CAST(plainto_tsquery($2::regconfig, $3) AS text), ' & ', ' | ') AS tsquery) AS query
		 WHERE language = $4 AND search_vector @@ query
		 ORDER BY ts_rank(search_vector, query) DESC, id
		 LIMIT $5`,
		descriptionMaxLen, searchConfig(language), q, language, maxSearchResults,
	)
}

// dropLoneDashes removes words that are only dashes ("lyngby - fc nordsjælland" becomes "lyngby
// fc nordsjælland"). A dash right before a word, as in "java -applet", is kept: that one asks to
// leave the word out.
func dropLoneDashes(q string) string {
	words := strings.Fields(q)
	kept := words[:0]
	for _, word := range words {
		if strings.Trim(word, "-") != "" {
			kept = append(kept, word)
		}
	}
	return strings.Join(kept, " ")
}

// usesSearchSyntax reports whether q uses quotes, a minus before a word or `or`, the parts of
// websearch_to_tsquery's syntax that ask for something more precise than "these words".
func usesSearchSyntax(q string) bool {
	if strings.Contains(q, `"`) {
		return true
	}
	for _, word := range strings.Fields(q) {
		if strings.HasPrefix(word, "-") || strings.EqualFold(word, "or") {
			return true
		}
	}
	return false
}
