DROP TABLE IF EXISTS ops_alerts_sent;
DROP INDEX IF EXISTS idx_diagnostic_events_to_alert;
ALTER TABLE diagnostic_events DROP COLUMN IF EXISTS alerted_at;
