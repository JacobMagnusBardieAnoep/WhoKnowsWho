-- Every search the site answers, so we can see what users look for and which searches find
-- nothing (#128). That decides which pages the scraper fetches (#129).
-- Nothing about who searched is stored: no IP address, user or session.
CREATE TABLE search_log (
  id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  searched_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  query        TEXT NOT NULL,
  language     TEXT NOT NULL,
  result_count INTEGER NOT NULL,
  -- 'page': the search page (GET /?q=), 'api': GET /api/search
  source       TEXT NOT NULL CHECK (source IN ('page', 'api'))
);

-- scripts/search-stats.sh only reads the last few days
CREATE INDEX search_log_searched_at_idx ON search_log (searched_at);
