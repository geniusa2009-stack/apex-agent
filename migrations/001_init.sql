-- APEX AGENT schema v1
-- All timestamps are RFC3339Nano UTC strings.

CREATE TABLE IF NOT EXISTS tasks (
    id              TEXT PRIMARY KEY,
    goal            TEXT NOT NULL,
    lang            TEXT NOT NULL DEFAULT 'en',
    intent          TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL,           -- queued|running|paused|resuming|completed|failed|cancelled
    state_reason    TEXT NOT NULL DEFAULT '',
    checkpoint      TEXT NOT NULL DEFAULT '{}', -- JSON: plan, cursor, attempts, action fingerprints
    result          TEXT NOT NULL DEFAULT '',   -- final answer (markdown)
    result_meta     TEXT NOT NULL DEFAULT '{}', -- JSON: verification, sources, providers
    source          TEXT NOT NULL DEFAULT 'api',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    completed_at    TEXT
);
CREATE INDEX IF NOT EXISTS idx_tasks_state ON tasks(state);
CREATE INDEX IF NOT EXISTS idx_tasks_created ON tasks(created_at);

CREATE TABLE IF NOT EXISTS task_steps (
    id              TEXT PRIMARY KEY,
    task_id         TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    seq             INTEGER NOT NULL,
    tool            TEXT NOT NULL,
    args            TEXT NOT NULL DEFAULT '{}',
    purpose         TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,           -- pending|in_progress|succeeded|failed|skipped|awaiting_approval|unknown_outcome
    attempts        INTEGER NOT NULL DEFAULT 0,
    idempotency_key TEXT NOT NULL,
    output          TEXT NOT NULL DEFAULT '{}',
    verification    TEXT NOT NULL DEFAULT '{}',
    error           TEXT NOT NULL DEFAULT '',
    started_at      TEXT,
    finished_at     TEXT,
    UNIQUE(task_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_steps_task ON task_steps(task_id);

CREATE TABLE IF NOT EXISTS observations (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    step_id     TEXT,
    stage       TEXT NOT NULL,      -- observe|understand|plan|act|verify|reflect|store
    kind        TEXT NOT NULL,      -- decision|evidence|error|recovery|info
    summary     TEXT NOT NULL,
    data        TEXT NOT NULL DEFAULT '{}',
    created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_obs_task ON observations(task_id);

CREATE TABLE IF NOT EXISTS tool_executions (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id         TEXT,
    step_id         TEXT,
    tool            TEXT NOT NULL,
    input           TEXT NOT NULL,
    output          TEXT NOT NULL DEFAULT '{}',
    ok              INTEGER NOT NULL,
    error           TEXT NOT NULL DEFAULT '',
    duration_ms     REAL NOT NULL,
    idempotency_key TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_toolexec_task ON tool_executions(task_id);
CREATE INDEX IF NOT EXISTS idx_toolexec_idem ON tool_executions(idempotency_key);

-- Solutions: verified and unverified attempts. `verified` is set ONLY with evidence.
CREATE TABLE IF NOT EXISTS solutions (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    fingerprint         TEXT NOT NULL,
    category            TEXT NOT NULL,     -- language or task category
    input_description   TEXT NOT NULL,
    solution            TEXT NOT NULL,
    outcome             TEXT NOT NULL,     -- success|failure
    verified            INTEGER NOT NULL DEFAULT 0,
    validation_result   TEXT NOT NULL DEFAULT '{}',
    evidence            TEXT NOT NULL DEFAULT '{}',
    context             TEXT NOT NULL DEFAULT '{}', -- runtime versions etc, used for revalidation
    duration_ms         REAL NOT NULL DEFAULT 0,
    provider            TEXT NOT NULL DEFAULT '',
    model               TEXT NOT NULL DEFAULT '',
    confidence          REAL NOT NULL DEFAULT 0,
    reusable            INTEGER NOT NULL DEFAULT 0,
    task_id             TEXT,
    notes               TEXT NOT NULL DEFAULT '',
    invalidated         INTEGER NOT NULL DEFAULT 0,
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_solutions_fp ON solutions(fingerprint);

CREATE TABLE IF NOT EXISTS solution_sources (
    solution_id INTEGER NOT NULL REFERENCES solutions(id) ON DELETE CASCADE,
    source_id   INTEGER NOT NULL REFERENCES source_references(id) ON DELETE CASCADE,
    PRIMARY KEY (solution_id, source_id)
);

CREATE TABLE IF NOT EXISTS knowledge_documents (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    topic       TEXT NOT NULL,
    title       TEXT NOT NULL,
    content     TEXT NOT NULL,
    confirmed   INTEGER NOT NULL DEFAULT 0,   -- 1 = backed by a fetched source
    task_id     TEXT,
    created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS source_references (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    url           TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    domain        TEXT NOT NULL DEFAULT '',
    official      INTEGER NOT NULL DEFAULT 0,
    retrieved_at  TEXT NOT NULL,
    content_hash  TEXT NOT NULL DEFAULT '',
    excerpt       TEXT NOT NULL DEFAULT '',
    knowledge_id  INTEGER REFERENCES knowledge_documents(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_sources_url ON source_references(url);

CREATE TABLE IF NOT EXISTS embedding_metadata (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_table TEXT NOT NULL,
    owner_id    INTEGER NOT NULL,
    model       TEXT NOT NULL,
    dims        INTEGER NOT NULL,
    vector      BLOB,
    created_at  TEXT NOT NULL,
    UNIQUE(owner_table, owner_id, model)
);

CREATE TABLE IF NOT EXISTS performance_metrics (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL,
    value_ms    REAL NOT NULL,
    labels      TEXT NOT NULL DEFAULT '{}',
    created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_perf_name ON performance_metrics(name, created_at);

CREATE TABLE IF NOT EXISTS provider_health (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    provider    TEXT NOT NULL,
    model       TEXT NOT NULL DEFAULT '',
    ok          INTEGER NOT NULL,
    status_code INTEGER NOT NULL DEFAULT 0,
    error_class TEXT NOT NULL DEFAULT '',
    latency_ms  REAL NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_phealth ON provider_health(provider, created_at);

-- Human learning progress is deliberately separate from automation success.
CREATE TABLE IF NOT EXISTS learning_progress (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    topic       TEXT NOT NULL UNIQUE,
    level       TEXT NOT NULL DEFAULT 'unknown',  -- self-reported by the user only
    notes       TEXT NOT NULL DEFAULT '',
    updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    actor       TEXT NOT NULL,     -- user|agent|system
    action      TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    detail      TEXT NOT NULL DEFAULT '{}',
    created_at  TEXT NOT NULL
);

-- Full-text search over solutions and knowledge.
CREATE VIRTUAL TABLE IF NOT EXISTS memory_fts USING fts5(
    owner_table UNINDEXED, owner_id UNINDEXED, category, body,
    tokenize = 'unicode61 remove_diacritics 2'
);
