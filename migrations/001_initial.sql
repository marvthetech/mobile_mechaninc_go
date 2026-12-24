DO $$ BEGIN
  CREATE TYPE public.service_code AS ENUM (
    'brake_service', 'tune_up', 'basic_engine_repair', 'pre_purchase_inspection'
  );
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

CREATE TABLE IF NOT EXISTS public.repair_requests (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  submission_id UUID NOT NULL,
  service_code public.service_code NOT NULL,
  full_name VARCHAR(100) NOT NULL,
  email VARCHAR(254) NOT NULL,
  vehicle VARCHAR(120) NOT NULL,
  city VARCHAR(100) NOT NULL,
  created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

ALTER TABLE public.repair_requests ADD COLUMN IF NOT EXISTS phone VARCHAR(32);
CREATE UNIQUE INDEX IF NOT EXISTS repair_requests_submission_id_key
  ON public.repair_requests (submission_id);

DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'repair_web') THEN
    GRANT USAGE ON SCHEMA public TO repair_web;
    GRANT USAGE ON TYPE public.service_code TO repair_web;
    GRANT SELECT, INSERT ON TABLE public.repair_requests TO repair_web;
  END IF;
END $$;
