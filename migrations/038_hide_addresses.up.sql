SET lock_timeout = '5s';

-- People without a name used to get their email address as one, and payments had it in their text.
UPDATE users SET name = SPLIT_PART(name, '@', 1) WHERE name LIKE '%_@_%';
UPDATE expenses SET description = REGEXP_REPLACE(description, '([^[:space:]@]+)@[^[:space:]@]+', '\1', 'g')
WHERE category IN ('PAYMENT', 'REPAYMENT') AND description LIKE '%_@_%';
-- The history shows those texts too, and brings them back with a payment that was deleted.
UPDATE expense_history SET
    before = CASE WHEN before->>'category' IN ('PAYMENT', 'REPAYMENT') THEN JSONB_SET(before, '{description}', TO_JSONB(REGEXP_REPLACE(before->>'description', '([^[:space:]@]+)@[^[:space:]@]+', '\1', 'g'))) ELSE before END,
    after = CASE WHEN after->>'category' IN ('PAYMENT', 'REPAYMENT') THEN JSONB_SET(after, '{description}', TO_JSONB(REGEXP_REPLACE(after->>'description', '([^[:space:]@]+)@[^[:space:]@]+', '\1', 'g'))) ELSE after END
WHERE before->>'description' LIKE '%_@_%' OR after->>'description' LIKE '%_@_%';
