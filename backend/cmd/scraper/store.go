package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// outcome says what happened to a page that was not skipped.
type outcome string

const (
	outcomeInserted  outcome = "inserted"
	outcomeUpdated   outcome = "updated"
	outcomeExtracted outcome = "extracted" // dry run: nothing was written
)

const (
	pgUniqueViolation = "23505"
	// titleConstraint is the unique constraint on pages.title, named by PostgreSQL after the table and column
	titleConstraint = "pages_title_key"
)

// pageStore saves pages. A title that another URL already uses comes back as a *skipError.
type pageStore interface {
	save(ctx context.Context, p *page) (outcome, error)
}

// sqlStore writes to the pages table.
type sqlStore struct {
	db *sql.DB
}

// save inserts the page, or updates the row with the same URL, so running the scraper again
// refreshes pages instead of duplicating them. xmax is 0 on a freshly inserted row and holds
// the updating transaction's id after an ON CONFLICT update.
func (s *sqlStore) save(ctx context.Context, p *page) (outcome, error) {
	var inserted bool
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO pages (title, url, content, language) VALUES ($1, $2, $3, $4)
		ON CONFLICT (url) DO UPDATE
		SET title = EXCLUDED.title, content = EXCLUDED.content, language = EXCLUDED.language
		RETURNING (xmax = 0)`,
		p.Title, p.URL, p.Content, p.Language,
	).Scan(&inserted)
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation && pgErr.ConstraintName == titleConstraint:
		// Another URL has this title, for example one of the legacy seed pages
		return "", &skipError{reason: reasonTitleTaken, detail: p.Title}
	case err != nil:
		return "", fmt.Errorf("save %s: %w", p.URL, err)
	case inserted:
		return outcomeInserted, nil
	}
	return outcomeUpdated, nil
}

// dryRunStore stores nothing.
type dryRunStore struct{}

func (dryRunStore) save(context.Context, *page) (outcome, error) { return outcomeExtracted, nil }
