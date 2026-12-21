-- Revert review workflow and handoff notes (KOS-IMP-04, KOS-IMP-05).

BEGIN;

DROP TABLE IF EXISTS task_handoffs;
DROP TABLE IF EXISTS task_reviews;

COMMIT;
