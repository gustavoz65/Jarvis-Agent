-- A question to the user pauses a run exactly as an approval does, so it is one: kind tells them apart
-- and answer holds what the user chose.
ALTER TABLE approvals ADD COLUMN kind text NOT NULL DEFAULT 'action' CHECK (kind IN ('action', 'question'));
ALTER TABLE approvals ADD COLUMN answer jsonb;
