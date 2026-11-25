-- Repair steps are inserted mid-plan, which renumbers later steps; seq must not be UNIQUE.
CREATE TABLE task_steps_new (
    id              TEXT PRIMARY KEY,
    task_id         TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    seq             INTEGER NOT NULL,
    tool            TEXT NOT NULL,
    args            TEXT NOT NULL DEFAULT '{}',
    purpose         TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    idempotency_key TEXT NOT NULL,
    output          TEXT NOT NULL DEFAULT '{}',
    verification    TEXT NOT NULL DEFAULT '{}',
    error           TEXT NOT NULL DEFAULT '',
    started_at      TEXT,
    finished_at     TEXT
);
INSERT INTO task_steps_new SELECT id, task_id, seq, tool, args, purpose, status, attempts, idempotency_key, output, verification, error, started_at, finished_at FROM task_steps;
DROP TABLE task_steps;
ALTER TABLE task_steps_new RENAME TO task_steps;
CREATE INDEX IF NOT EXISTS idx_steps_task ON task_steps(task_id, seq);
