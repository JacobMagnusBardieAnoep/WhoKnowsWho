-- Full-text search on pages (issue #83).
--
-- search_vector holds the words of the title and the content in normalised form: lower case,
-- reduced to their stem ("languages" becomes "languag") and without stop words such as "the".
-- PostgreSQL fills the column in itself on every INSERT and UPDATE, so it cannot get out of
-- step with the page. Words from the title get weight A and words from the content weight B,
-- which lets a match in the title rank above a match in the text.
--
-- The text search configuration follows the page's language. searchConfig() in
-- backend/queries.go must pick the same one for the query.
--
-- Only the first 250,000 characters of the content are indexed. A tsvector cannot be larger
-- than 1 MB, and a page that goes over it would fail to be inserted at all. The largest page
-- today has 58,000 characters.
ALTER TABLE pages ADD COLUMN search_vector tsvector
  GENERATED ALWAYS AS (
    setweight(to_tsvector(CASE language WHEN 'da' THEN 'danish'::regconfig ELSE 'english'::regconfig END, title), 'A') ||
    setweight(to_tsvector(CASE language WHEN 'da' THEN 'danish'::regconfig ELSE 'english'::regconfig END, left(content, 250000)), 'B')
  ) STORED;

-- GIN index: goes from a word to the pages that contain it, so a search does not read every page
CREATE INDEX pages_search_vector_idx ON pages USING GIN (search_vector);
