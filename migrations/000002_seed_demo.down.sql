-- Remove demo seed data. Foreign key cascades remove dependent rows.
BEGIN;
DELETE FROM tenants WHERE id IN ('a0000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000002');
COMMIT;
