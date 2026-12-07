-- All times are unix seconds. metrics.minute is the unix second the minute starts.
-- id is an explicit INTEGER PRIMARY KEY so it is stable across VACUUM; the
-- FTS rows are keyed by it.
CREATE TABLE IF NOT EXISTS torrents (
  id         INTEGER PRIMARY KEY,
  infohash   BLOB NOT NULL UNIQUE,
  name       TEXT NOT NULL,
  size       INTEGER NOT NULL,
  file_count INTEGER NOT NULL,
  category   TEXT NOT NULL,
  first_seen INTEGER NOT NULL,
  last_seen  INTEGER NOT NULL,
  source     TEXT NOT NULL,
  seeders    INTEGER NOT NULL DEFAULT 0,
  leechers   INTEGER NOT NULL DEFAULT 0,
  scraped_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS torrents_last_seen  ON torrents(last_seen);
CREATE INDEX IF NOT EXISTS torrents_first_seen ON torrents(first_seen);
CREATE INDEX IF NOT EXISTS torrents_category   ON torrents(category, first_seen);
CREATE INDEX IF NOT EXISTS torrents_seeders    ON torrents(seeders);

CREATE TABLE IF NOT EXISTS files (
  infohash BLOB NOT NULL,
  idx      INTEGER NOT NULL,
  path     TEXT NOT NULL,
  size     INTEGER NOT NULL,
  PRIMARY KEY (infohash, idx)
) WITHOUT ROWID;

-- Contentless FTS keyed by torrents.id.
CREATE VIRTUAL TABLE IF NOT EXISTS torrents_fts USING fts5(
  name, paths, content='', contentless_delete=1, tokenize='unicode61'
);

CREATE TABLE IF NOT EXISTS metrics (
  minute INTEGER NOT NULL,
  key    TEXT NOT NULL,
  value  REAL NOT NULL,
  PRIMARY KEY (minute, key)
) WITHOUT ROWID;
-- Series reads one key over a time range; the primary key serves Prune.
CREATE INDEX IF NOT EXISTS metrics_key_minute ON metrics(key, minute);

CREATE TABLE IF NOT EXISTS snapshots (
  at   INTEGER PRIMARY KEY,
  data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

-- Visitor reports: fixed reason codes and counts, nothing about who reported.
CREATE TABLE IF NOT EXISTS reports (
  infohash BLOB NOT NULL,
  reason   TEXT NOT NULL,
  count    INTEGER NOT NULL,
  first_at INTEGER NOT NULL,
  last_at  INTEGER NOT NULL,
  PRIMARY KEY (infohash, reason)
) WITHOUT ROWID;

-- The first available metadata snapshot for each report survives torrent
-- pruning. Historical snapshots are explicitly marked as backfills.
CREATE TABLE IF NOT EXISTS report_snapshots (
  infohash      BLOB NOT NULL,
  reason        TEXT NOT NULL,
  name          TEXT NOT NULL,
  category      TEXT NOT NULL,
  size          INTEGER NOT NULL,
  file_count    INTEGER NOT NULL,
  files_json    TEXT NOT NULL,
  rules_version TEXT NOT NULL,
  captured_at   INTEGER NOT NULL,
  source        TEXT NOT NULL CHECK (source IN ('report', 'backfill')),
  PRIMARY KEY (infohash, reason)
) WITHOUT ROWID;

CREATE TRIGGER IF NOT EXISTS reports_delete_snapshot AFTER DELETE ON reports
BEGIN
  DELETE FROM report_snapshots WHERE infohash = old.infohash AND reason = old.reason;
END;

CREATE TABLE IF NOT EXISTS report_reviews (
  infohash BLOB NOT NULL,
  reason TEXT NOT NULL,
  action TEXT NOT NULL CHECK (action IN ('mask', 'block', 'dismiss')),
  reviewed_count INTEGER NOT NULL,
  reviewed_at INTEGER NOT NULL,
  revision INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (infohash, reason)
) WITHOUT ROWID;

CREATE TRIGGER IF NOT EXISTS reports_delete_review AFTER DELETE ON reports
BEGIN
  DELETE FROM report_reviews WHERE infohash = old.infohash AND reason = old.reason;
END;

-- Restrictions persist even after the report and its snapshot expire.
CREATE TABLE IF NOT EXISTS moderation_overrides (
  infohash BLOB PRIMARY KEY,
  action TEXT NOT NULL CHECK (action IN ('mask', 'block')),
  updated_at INTEGER NOT NULL
) WITHOUT ROWID;

-- Daily aggregate rollups kept beyond the 48-hour raw prune window.
CREATE TABLE IF NOT EXISTS daily_rollups (
  day  TEXT PRIMARY KEY,
  data TEXT NOT NULL
) WITHOUT ROWID;

-- Visitor traffic aggregates for the private /admin/traffic page. Counts only:
-- no addresses, user agents, paths or queries are stored here. Keys are
-- "c:" counters (summed), "g:" gauges (max), "h:" latency histogram counters
-- (summed) and "u:" unique-visitor estimates (replaced). Never served by the
-- public API; see internal/traffic.
CREATE TABLE IF NOT EXISTS traffic_minutes (
  minute INTEGER NOT NULL,
  key    TEXT NOT NULL,
  value  REAL NOT NULL,
  PRIMARY KEY (minute, key)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS traffic_hours (
  hour  INTEGER NOT NULL,
  key   TEXT NOT NULL,
  value REAL NOT NULL,
  PRIMARY KEY (hour, key)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS traffic_daily (
  day   TEXT NOT NULL,
  key   TEXT NOT NULL,
  value REAL NOT NULL,
  PRIMARY KEY (day, key)
) WITHOUT ROWID;
