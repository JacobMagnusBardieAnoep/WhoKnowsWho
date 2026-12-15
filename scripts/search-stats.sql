-- What users search for, read from search_log (#128). Read-only.
-- Docs/search/search_logging.md explains how to run it, locally and on the VM.
--
-- Looks at the last 7 days unless told otherwise: psql -v days=30 ...

\if :{?days}
\else
\set days 7
\endif

\echo 'Searches, and how many found nothing'
SELECT count(*) AS searches,
       count(*) FILTER (WHERE result_count = 0) AS found_nothing,
       round(100.0 * count(*) FILTER (WHERE result_count = 0) / nullif(count(*), 0)) AS percent_nothing,
       min(searched_at)::date AS since
  FROM search_log
 WHERE searched_at > now() - make_interval(days => :days);

\echo 'Most frequent searches'
SELECT lower(query) AS query, count(*) AS times, max(result_count) AS results
  FROM search_log
 WHERE searched_at > now() - make_interval(days => :days)
 GROUP BY lower(query)
 ORDER BY times DESC, query
 LIMIT 20;

\echo 'Most frequent searches that found nothing: what to scrape next'
SELECT lower(query) AS query, count(*) AS times
  FROM search_log
 WHERE searched_at > now() - make_interval(days => :days)
   AND result_count = 0
 GROUP BY lower(query)
 ORDER BY times DESC, query
 LIMIT 20;
