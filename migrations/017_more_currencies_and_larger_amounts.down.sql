-- Fails if any expense or group still uses one of these currencies, or an amount no longer fits.
DELETE FROM currencies WHERE code IN
    ('VND', 'IDR', 'MYR', 'PHP', 'KHR', 'LAK', 'MMK', 'KRW', 'HKD', 'TWD', 'NZD', 'AED', 'CHF', 'LKR', 'NPR');

ALTER TABLE expenses
    ALTER COLUMN total_amount TYPE DECIMAL(10, 2),
    ALTER COLUMN tax TYPE DECIMAL(10, 2),
    ALTER COLUMN cgst TYPE DECIMAL(10, 2),
    ALTER COLUMN sgst TYPE DECIMAL(10, 2),
    ALTER COLUMN service_charge TYPE DECIMAL(10, 2);
ALTER TABLE expense_payers ALTER COLUMN amount_paid TYPE DECIMAL(10, 2);
ALTER TABLE expense_splits ALTER COLUMN amount TYPE DECIMAL(10, 2);
ALTER TABLE receipt_items ALTER COLUMN price TYPE DECIMAL(10, 2);
