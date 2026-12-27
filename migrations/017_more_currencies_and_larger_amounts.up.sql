-- Give up quickly instead of queueing every request behind a lock. Safe to run again.
SET lock_timeout = '5s';

INSERT INTO currencies (code, name, symbol) VALUES
    ('VND', 'Vietnamese Dong', '₫'),
    ('IDR', 'Indonesian Rupiah', 'Rp'),
    ('MYR', 'Malaysian Ringgit', 'RM'),
    ('PHP', 'Philippine Peso', '₱'),
    ('KHR', 'Cambodian Riel', '៛'),
    ('LAK', 'Lao Kip', '₭'),
    ('MMK', 'Myanmar Kyat', 'K'),
    ('KRW', 'South Korean Won', '₩'),
    ('HKD', 'Hong Kong Dollar', 'HK$'),
    ('TWD', 'New Taiwan Dollar', 'NT$'),
    ('NZD', 'New Zealand Dollar', 'NZ$'),
    ('AED', 'UAE Dirham', 'AED'),
    ('CHF', 'Swiss Franc', 'CHF'),
    ('LKR', 'Sri Lankan Rupee', 'Rs'),
    ('NPR', 'Nepalese Rupee', 'NRs');

-- DECIMAL(10, 2) stops below 100 million, which is only a few thousand dollars in rupiah or dong.
ALTER TABLE expenses
    ALTER COLUMN total_amount TYPE DECIMAL(15, 2),
    ALTER COLUMN tax TYPE DECIMAL(15, 2),
    ALTER COLUMN cgst TYPE DECIMAL(15, 2),
    ALTER COLUMN sgst TYPE DECIMAL(15, 2),
    ALTER COLUMN service_charge TYPE DECIMAL(15, 2);
ALTER TABLE expense_payers ALTER COLUMN amount_paid TYPE DECIMAL(15, 2);
ALTER TABLE expense_splits ALTER COLUMN amount TYPE DECIMAL(15, 2);
ALTER TABLE receipt_items ALTER COLUMN price TYPE DECIMAL(15, 2);
