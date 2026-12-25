-- Track the alert email for each request, so a failed send is retried.
-- Requests that predate this migration are marked as handled; otherwise an
-- imported database would email its whole history at once.
DO $$ BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_schema = 'public' AND table_name = 'repair_requests' AND column_name = 'notified_at'
  ) THEN
    -- The temporary default fills existing rows only.
    ALTER TABLE public.repair_requests ADD COLUMN notified_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP;
    ALTER TABLE public.repair_requests ALTER COLUMN notified_at DROP DEFAULT;
  END IF;
END $$;

ALTER TABLE public.repair_requests
  ADD COLUMN IF NOT EXISTS notify_attempts INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS notify_after TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP;

CREATE INDEX IF NOT EXISTS repair_requests_pending_notification
  ON public.repair_requests (notify_after) WHERE notified_at IS NULL;

-- The web role may update delivery tracking, but never customer details.
DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'repair_web') THEN
    GRANT UPDATE (notified_at, notify_attempts, notify_after)
      ON TABLE public.repair_requests TO repair_web;
  END IF;
END $$;
