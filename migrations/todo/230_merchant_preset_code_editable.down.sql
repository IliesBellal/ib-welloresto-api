-- Reverts 230_merchant_preset_code_editable.up.sql (commentaires de 125).

COMMENT ON COLUMN merchant.preset_code IS 'Archétype appliqué à la création (merchant_presets.code). NULL pour un marchand créé avant ce chantier ou créé sans preset.';
COMMENT ON COLUMN merchant.preset_version IS 'Version figée de l''archétype au moment de la création (merchant_presets.version) — jamais mise à jour rétroactivement si l''archétype évolue.';
