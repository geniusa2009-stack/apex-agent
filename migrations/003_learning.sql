-- Phase 2: trust levels, semantic retrieval metadata, structured learning, long-running execution.

ALTER TABLE solutions ADD COLUMN trust_level TEXT NOT NULL DEFAULT 'unverified'; -- unverified|tested_locally|verified_externally|rejected|superseded
ALTER TABLE solutions ADD COLUMN normalized_intent TEXT NOT NULL DEFAULT '';
ALTER TABLE solutions ADD COLUMN key_terms TEXT NOT NULL DEFAULT '';
ALTER TABLE solutions ADD COLUMN superseded_by INTEGER;
ALTER TABLE solutions ADD COLUMN reuse_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE solutions ADD COLUMN reuse_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE solutions ADD COLUMN error_signature TEXT NOT NULL DEFAULT '';
UPDATE solutions SET trust_level = CASE WHEN invalidated = 1 THEN 'rejected' WHEN verified = 1 THEN 'tested_locally' ELSE 'unverified' END;
CREATE INDEX IF NOT EXISTS idx_solutions_trust ON solutions(trust_level);

ALTER TABLE tasks ADD COLUMN heartbeat_at TEXT;
ALTER TABLE tasks ADD COLUMN deadline_at TEXT;

ALTER TABLE provider_health ADD COLUMN task_type TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS repair_events (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id         TEXT,
    category        TEXT NOT NULL,
    error_class     TEXT NOT NULL,
    error_signature TEXT NOT NULL DEFAULT '',
    strategy        TEXT NOT NULL,
    diagnosis       TEXT NOT NULL DEFAULT '',
    success         INTEGER NOT NULL,
    provider        TEXT NOT NULL DEFAULT '',
    model           TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_repair_sig ON repair_events(error_signature);

CREATE TABLE IF NOT EXISTS browser_strategies (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    domain      TEXT NOT NULL,
    level       TEXT NOT NULL,   -- heuristic|dialog|search|extract|visual|llm|approved
    action      TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    success     INTEGER NOT NULL,
    duration_ms REAL NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bstrat_domain ON browser_strategies(domain);

CREATE TABLE IF NOT EXISTS failures (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     TEXT,
    step_id     TEXT NOT NULL DEFAULT '',
    tool        TEXT NOT NULL DEFAULT '',
    class       TEXT NOT NULL,   -- see internal/agent/failures.go
    message     TEXT NOT NULL,
    recovery    TEXT NOT NULL DEFAULT '',
    recovered   INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_failures_class ON failures(class);

CREATE TABLE IF NOT EXISTS provider_settings (
    provider    TEXT PRIMARY KEY,
    enabled     INTEGER NOT NULL DEFAULT 1,
    updated_at  TEXT NOT NULL
);
