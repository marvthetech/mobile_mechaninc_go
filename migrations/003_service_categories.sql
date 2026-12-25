-- Categories added with the service description pages. Brakes and tune-ups keep
-- their original codes. Older codes stay, because saved requests may use them.
ALTER TYPE public.service_code ADD VALUE IF NOT EXISTS 'suspension_steering';
ALTER TYPE public.service_code ADD VALUE IF NOT EXISTS 'fluids_maintenance';
ALTER TYPE public.service_code ADD VALUE IF NOT EXISTS 'starting_electrical';
ALTER TYPE public.service_code ADD VALUE IF NOT EXISTS 'inspection_diagnostics';
