-- Suppression du réglage automatically_add_customer_rewards
-- (docs/fidelite-parcours-et-cadeaux.md, décision D3) : la caisse et
-- ScanNOrder appliquent toujours les récompenses du client, chargées par le
-- serveur au calcul du prix. Aucune interface ne lisait ni n'envoyait ce
-- réglage ; il valait true par défaut.
--
-- ORDRE DE DÉPLOIEMENT : migration APRÈS le code (l'ancien code lit la
-- colonne dans les réglages de la caisse et dans ScanNOrder). Rejouable.
ALTER TABLE merchant_parameters DROP COLUMN IF EXISTS automatically_add_customer_rewards;
