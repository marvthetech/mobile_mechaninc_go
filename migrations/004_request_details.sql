-- The customer's own description of the problem. Optional, so it is blank for
-- older requests and for anyone who skips it.
ALTER TABLE public.repair_requests
  ADD COLUMN IF NOT EXISTS details VARCHAR(1000) NOT NULL DEFAULT '';
