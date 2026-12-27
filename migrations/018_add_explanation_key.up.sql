-- Explanations are only reused while everything they were based on is unchanged. Older ones have
-- no key, so they are written again the next time someone asks.
ALTER TABLE expenses ADD COLUMN explanation_key TEXT;
