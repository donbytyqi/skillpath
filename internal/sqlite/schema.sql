CREATE TABLE IF NOT EXISTS skills (
    id        INTEGER PRIMARY KEY,
    name      TEXT NOT NULL,
    norm_name TEXT NOT NULL UNIQUE,
    parent_id INTEGER REFERENCES skills (id),
    origin    TEXT NOT NULL CHECK (origin IN ('taxonomy', 'ai', 'user'))
);

CREATE TABLE IF NOT EXISTS users (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    background TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS profile_skills (
    user_id  INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    skill_id INTEGER NOT NULL REFERENCES skills (id),
    level    INTEGER NOT NULL CHECK (level BETWEEN 1 AND 4),
    years    REAL NOT NULL DEFAULT 0 CHECK (years >= 0),
    PRIMARY KEY (user_id, skill_id)
);

-- A user has at most one active plan and one draft.
CREATE TABLE IF NOT EXISTS plans (
    id        INTEGER PRIMARY KEY,
    user_id   INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    status    TEXT NOT NULL CHECK (status IN ('draft', 'active')),
    goal_kind TEXT NOT NULL CHECK (goal_kind IN ('role', 'project', 'stack')),
    goal_text TEXT NOT NULL,
    interpretation TEXT NOT NULL DEFAULT '',
    source    TEXT NOT NULL CHECK (source IN ('ai', 'manual')),
    UNIQUE (user_id, status)
);

CREATE TABLE IF NOT EXISTS requirements (
    plan_id       INTEGER NOT NULL REFERENCES plans (id) ON DELETE CASCADE,
    skill_id      INTEGER NOT NULL REFERENCES skills (id),
    position      INTEGER NOT NULL,
    target_level  INTEGER NOT NULL CHECK (target_level BETWEEN 1 AND 4),
    reason        TEXT NOT NULL DEFAULT '',
    transfer_note TEXT NOT NULL DEFAULT '',
    -- JSON array of the milestones the plan describes, lowest level first.
    milestones    TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (plan_id, skill_id)
);
