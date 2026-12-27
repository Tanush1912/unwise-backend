SET lock_timeout = '5s';

-- Secret codes for the links people share. Whoever has a group's code can look at the group and
-- join it. Empty until someone asks for a link.
ALTER TABLE groups ADD COLUMN link_code TEXT UNIQUE;
ALTER TABLE users ADD COLUMN friend_code TEXT UNIQUE;

-- Bills proposed by people who follow the group's link without signing in. They change nothing
-- until a member adds them as a real expense, which then gets the same ID.
CREATE TABLE suggestions (
    id VARCHAR(255) PRIMARY KEY,
    group_id VARCHAR(255) NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    suggested_by VARCHAR(255) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    paid_by VARCHAR(255) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    description TEXT NOT NULL,
    amount DECIMAL(15, 2) NOT NULL,
    currency VARCHAR(3) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_suggestions_group_id ON suggestions(group_id);
ALTER TABLE suggestions ENABLE ROW LEVEL SECURITY;

-- The dates of a story that someone showed to the whole group. Empty dates mean everything.
ALTER TABLE groups ADD COLUMN story_from TEXT;
ALTER TABLE groups ADD COLUMN story_to TEXT;
ALTER TABLE groups ADD COLUMN story_shown_at TIMESTAMPTZ;
