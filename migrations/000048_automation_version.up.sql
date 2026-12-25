-- Raised by every update, so that an edit based on an older read is refused.
ALTER TABLE automation_definitions ADD COLUMN IF NOT EXISTS version INT NOT NULL DEFAULT 1;
