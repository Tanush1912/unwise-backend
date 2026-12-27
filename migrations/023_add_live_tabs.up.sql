SET lock_timeout = '5s';

-- A live tab counts what people have while they are out. It moves no money: closing it creates
-- an ordinary expense, which gets the tab's ID.
CREATE TABLE tabs (
    id VARCHAR(255) PRIMARY KEY,
    group_id VARCHAR(255) NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    opened_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    closed_at TIMESTAMPTZ
);
-- One at a time, so that everyone at the table lands on the same one.
CREATE UNIQUE INDEX idx_tabs_open ON tabs(group_id) WHERE closed_at IS NULL;

CREATE TABLE tab_tiles (
    id VARCHAR(255) PRIMARY KEY,
    tab_id VARCHAR(255) NOT NULL REFERENCES tabs(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    emoji TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX idx_tab_tiles_tab_id ON tab_tiles(tab_id);

-- One row per thing someone had. The app makes up the ID, so sending a tap twice counts once.
CREATE TABLE tab_taps (
    id VARCHAR(255) PRIMARY KEY,
    tab_id VARCHAR(255) NOT NULL REFERENCES tabs(id) ON DELETE CASCADE,
    tile_id VARCHAR(255) NOT NULL REFERENCES tab_tiles(id) ON DELETE CASCADE,
    user_id VARCHAR(255) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX idx_tab_taps_tab_id ON tab_taps(tab_id);

ALTER TABLE tabs ENABLE ROW LEVEL SECURITY;
ALTER TABLE tab_tiles ENABLE ROW LEVEL SECURITY;
ALTER TABLE tab_taps ENABLE ROW LEVEL SECURITY;
