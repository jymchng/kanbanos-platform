-- Every update raises the version, so a save based on an old one can be refused.
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE board_definitions ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1;
