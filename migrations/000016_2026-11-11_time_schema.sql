CREATE TABLE IF NOT EXISTS timeActivity (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    userId INTEGER NOT NULL,
    name TEXT NOT NULL,
    color TEXT NOT NULL,
    isArchived BOOLEAN NOT NULL DEFAULT 0,
    createdAt TEXT NOT NULL,
    updatedAt TEXT NOT NULL,
    FOREIGN KEY (userId) REFERENCES users(id) ON DELETE CASCADE
);

-- A background variant (isBackground = 1) can also run alongside another entry, e.g. Youtube
-- while gaming: it is still a variant of its own activity, so its time counts there in stats.
CREATE TABLE IF NOT EXISTS timeVariant (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    userId INTEGER NOT NULL,
    activityId INTEGER NOT NULL,
    name TEXT NOT NULL,
    isBackground BOOLEAN NOT NULL DEFAULT 0,
    isArchived BOOLEAN NOT NULL DEFAULT 0,
    createdAt TEXT NOT NULL,
    updatedAt TEXT NOT NULL,
    FOREIGN KEY (userId) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY (activityId) REFERENCES timeActivity(id) ON DELETE RESTRICT
);

-- An entry is one variant (its activity only groups and colors it), plus an optional background.
CREATE TABLE IF NOT EXISTS timeEntry (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    userId INTEGER NOT NULL,
    variantId INTEGER NOT NULL,
    backgroundVariantId INTEGER,
    startAt TEXT NOT NULL,
    endAt TEXT NOT NULL,
    createdAt TEXT NOT NULL,
    updatedAt TEXT NOT NULL,
    FOREIGN KEY (userId) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY (variantId) REFERENCES timeVariant(id) ON DELETE RESTRICT,
    FOREIGN KEY (backgroundVariantId) REFERENCES timeVariant(id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS idx_timeEntry_userId_startAt ON timeEntry (userId, startAt);
