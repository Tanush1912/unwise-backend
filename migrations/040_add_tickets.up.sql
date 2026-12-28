SET lock_timeout = '5s';

-- Boarding passes, bookings and other things to show at a door. The pages are pictures in a
-- private bucket of their own.
CREATE TABLE tickets (
    id VARCHAR(255) PRIMARY KEY,
    group_id VARCHAR(255) NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    -- Who added it.
    user_id VARCHAR(255) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    day DATE,
    pages INTEGER NOT NULL,
    -- Who can see it, besides the one who added it. NULL is everyone in the group.
    people TEXT[],
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_tickets_group ON tickets(group_id);
ALTER TABLE tickets ENABLE ROW LEVEL SECURITY;
