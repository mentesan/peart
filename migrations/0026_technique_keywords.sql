-- Task TECHNIQUE-KEYWORDS: acronyms and synonyms a technique is also known by (XSS, SQLi, IDOR),
-- absent from both its id (a category code, e.g. TECH-INPV) and its title (a spelled-out name), so
-- the cockpit's own live technique filter (task COCKPIT-TECHNIQUE-FILTER) can match what a
-- pentester actually types. Same JSON-as-TEXT convention applies_to already uses
-- (migrations/0017_execution_plane.sql's own header comment): a JSON list of strings, frozen across
-- locales exactly like applies_to, mirrored field for field through store, import and the technique
-- summary. Default '[]' means "no keyword authored for this technique yet" -- the ordinary case for
-- most techniques, whose title or id already gives the filter enough to match on.
ALTER TABLE technique ADD COLUMN keywords TEXT NOT NULL DEFAULT '[]';
