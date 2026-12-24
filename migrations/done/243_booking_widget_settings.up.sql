-- Widget de réservation à coller sur le site du restaurant (lot F,
-- docs/reservation-widget.md §6.1). Réglages du back-office (Réservations ›
-- Widget) ; absence de ligne = valeurs par défaut, widget actif dès que la
-- réservation en ligne l'est : coller le code suffit.
--
-- Sans elle, l'API sert les valeurs par défaut (widget actif) et refuse
-- seulement l'enregistrement des réglages (503). Rejouable.
CREATE TABLE IF NOT EXISTS booking_widget_settings (
    merchant_id        varchar(64)  PRIMARY KEY,
    enabled            boolean      NOT NULL DEFAULT true,
    color              varchar(7)   NULL,
    button_text        varchar(40)  NULL,
    position           varchar(12)  NOT NULL DEFAULT 'bottom-right',
    show_button        boolean      NOT NULL DEFAULT true,
    auto_open_seconds  integer      NOT NULL DEFAULT 0,
    updated_at         timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT chk_bws_position CHECK (position IN ('bottom-right', 'bottom-left')),
    CONSTRAINT chk_bws_color    CHECK (color IS NULL OR color ~ '^#[0-9A-Fa-f]{6}$'),
    CONSTRAINT chk_bws_auto     CHECK (auto_open_seconds BETWEEN 0 AND 120)
);
COMMENT ON TABLE booking_widget_settings IS 'Réglages du widget de réservation à coller sur le site du restaurant (docs/reservation-widget.md). Absence de ligne = valeurs par défaut.';
COMMENT ON COLUMN booking_widget_settings.color IS '#RRGGBB ; NULL = couleur de l''établissement (merchant_parameters.primary_color).';
COMMENT ON COLUMN booking_widget_settings.button_text IS 'NULL = texte par défaut de la langue.';
