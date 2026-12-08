package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"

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
	maxSearchResults  = 50  // hard cap until real pagination exists
	descriptionMaxLen = 200 // characters of content shown as a preview
)

// escapeLikePattern escapes LIKE wildcards (% and _) in a user-supplied
// search string, so a literal search for e.g. "50%" doesn't get interpreted
// as a wildcard pattern. The escape character itself (\) must also be
// escaped first, so it isn't mistaken for an escape sequence.
func escapeLikePattern(s string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	)
	return replacer.Replace(s)
}

func searchPages(ctx context.Context, q, language string) (results []SearchResult, err error) {
	results = []SearchResult{}

	pattern := "%" + escapeLikePattern(q) + "%"
	var rows *sql.Rows
	rows, err = db.QueryContext(ctx,
		// ILIKE ignores case like SQLite's LIKE did; PostgreSQL's LIKE is case sensitive.
		// ORDER BY id keeps the results in a stable order (the order the pages were added).
		`SELECT title, url, substr(content, 1, $1) FROM pages
		 WHERE language = $2 AND (title ILIKE $3 ESCAPE '\' OR content ILIKE $3 ESCAPE '\')
		 ORDER BY id
		 LIMIT $4`,
		descriptionMaxLen, language, pattern, maxSearchResults,
	)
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
