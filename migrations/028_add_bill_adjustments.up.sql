SET lock_timeout = '5s';

-- Discounts, charges and taxes, each with the lines of the bill that it applies to.
ALTER TABLE expenses ADD COLUMN adjustments JSONB;
-- They refer to lines by position, and people expect the order of the bill.
ALTER TABLE receipt_items ADD COLUMN position INT NOT NULL DEFAULT 0;
