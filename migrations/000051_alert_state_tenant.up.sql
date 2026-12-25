-- An alert state belongs to the tenant of its automation. Rows stored under
-- another tenant are returned to it, and a snooze they carry is dropped: the
-- owner could not see it. Failure counters are kept. Safe to run again.
UPDATE automation_alert_state s
SET tenant_id = d.tenant_id, muted_until = NULL, mute_reason = '', updated_at = now()
FROM automation_definitions d
WHERE d.id = s.automation_id AND d.tenant_id <> s.tenant_id;
