package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"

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

// searchPages returns the pages in the given language that match q, best match first.
//
// It uses PostgreSQL full-text search: the words of every page are stored in normalised form in
// pages.search_vector, with a GIN index from each word to its pages, so a search looks the
// words up instead of reading every page. Matching is on whole words and their stem ("languages"
// finds "language"), not on parts of a word ("lang" finds nothing).
//
// websearch_to_tsquery reads q like a search engine does and never fails on odd input: all
// words must match, "quoted words" must follow each other, `or` gives either word and -word
// excludes a word.
func searchPages(ctx context.Context, q, language string) (results []SearchResult, err error) {
	results = []SearchResult{}

	q = cleanQuery(q)
	var rows *sql.Rows
	if q == "" {
		// Nothing to match on (the frontpage's Search button with an empty box): list the
		// pages in the order they were added
		rows, err = db.QueryContext(ctx,
			`SELECT title, url, substr(content, 1, $1) FROM pages
			 WHERE language = $2
			 ORDER BY id
			 LIMIT $3`,
			descriptionMaxLen, language, maxSearchResults,
		)
	} else {
		rows, err = db.QueryContext(ctx,
			// ts_rank scores a page by how often the words occur, and a word in the title
			// (weight A) counts more than one in the text (weight B). id breaks ties, so the
			// order is stable.
			`SELECT title, url, substr(content, 1, $1)
			 FROM pages, websearch_to_tsquery($2::regconfig, $3) AS query
			 WHERE language = $4 AND search_vector @@ query
			 ORDER BY ts_rank(search_vector, query) DESC, id
			 LIMIT $5`,
			descriptionMaxLen, searchConfig(language), q, language, maxSearchResults,
		)
	}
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
