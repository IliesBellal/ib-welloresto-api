-- Type d'établissement modifiable depuis le back-office (Paramètres >
-- Établissement, info.establishment_type de PATCH /pos/settings).
-- Commentaires seulement : aucune donnée ni structure ne change, et le code
-- n'en dépend pas (ordre de déploiement indifférent).

COMMENT ON COLUMN merchant.preset_code IS 'Type d''établissement (merchant_presets.code) : choisi à l''inscription, où il applique le préréglage correspondant, puis modifiable dans Paramètres > Établissement sans réappliquer le préréglage. NULL pour un établissement créé avant le parcours d''inscription et jamais renseigné depuis.';
COMMENT ON COLUMN merchant.preset_version IS 'Version du préréglage appliqué à l''inscription (merchant_presets.version), jamais mise à jour : après un changement de type, elle se rapporte au type choisi à l''inscription, pas forcément à preset_code.';
