SET lock_timeout = '5s';

-- People without a name used to get their email address as one, and payments had it in their text.
UPDATE users SET name = SPLIT_PART(name, '@', 1) WHERE name LIKE '%_@_%';
UPDATE expenses SET description = REGEXP_REPLACE(description, '([^[:space:]@]+)@[^[:space:]@]+', '\1', 'g')
WHERE category IN ('PAYMENT', 'REPAYMENT') AND description LIKE '%_@_%';
