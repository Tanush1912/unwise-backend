-- The website ships a public Supabase key. Without this, that key can read and change every
-- table directly. The backend connects as the table owner, which is not affected.
DO $$ DECLARE t RECORD; BEGIN
    FOR t IN SELECT tablename FROM pg_tables WHERE schemaname = 'public' LOOP
        EXECUTE format('ALTER TABLE public.%I ENABLE ROW LEVEL SECURITY', t.tablename);
    END LOOP;
END $$;
