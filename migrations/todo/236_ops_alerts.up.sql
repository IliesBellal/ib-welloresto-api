-- Alerte e-mail à l'équipe WelloResto (docs/robustesse-alertes.md, A3) : la
-- tâche RunOpsAlerts (toutes les 15 minutes) envoie à OPS_ALERT_EMAIL les
-- événements diagnostic_events de sévérité 'error' pas encore traités,
-- regroupés par (kind, merchant_id).
--
--   diagnostic_events.alerted_at  date à laquelle la tâche a traité
--                 l'événement (envoyé, ou volontairement non renvoyé : arriéré
--                 de plus de 24 h, groupe déjà signalé depuis moins de 6 h).
--                 NULL = pas encore traité.
--   ops_alerts_sent  un groupe (kind, merchant_id) inclus dans un e-mail : sert
--                 à ne pas re-signaler le même groupe pendant 6 h.
--
-- ORDRE DE DÉPLOIEMENT : avant ou avec le code ; sans elle, la tâche journalise
-- un avertissement et n'envoie rien. Rejouable. Prérequis : migration 182
-- (diagnostic_events).
ALTER TABLE diagnostic_events ADD COLUMN IF NOT EXISTS alerted_at timestamptz NULL;

CREATE INDEX IF NOT EXISTS idx_diagnostic_events_to_alert
    ON diagnostic_events (created_at) WHERE severity = 'error' AND alerted_at IS NULL;

CREATE TABLE IF NOT EXISTS ops_alerts_sent (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sent_at     timestamptz NOT NULL DEFAULT now(),
    kind        varchar(64) NOT NULL,
    merchant_id varchar(64) NULL,
    occurrences integer     NOT NULL,
    first_at    timestamptz NOT NULL,
    last_at     timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ops_alerts_sent_group
    ON ops_alerts_sent (kind, merchant_id, sent_at DESC);

COMMENT ON COLUMN diagnostic_events.alerted_at IS 'Date à laquelle l''événement a été traité par la tâche d''alerte (envoyé ou volontairement non renvoyé). NULL = pas encore traité.';
COMMENT ON TABLE ops_alerts_sent IS 'Un groupe (type, établissement) inclus dans un e-mail d''alerte à l''équipe. Sert à ne pas re-signaler le même groupe pendant 6 h.';
