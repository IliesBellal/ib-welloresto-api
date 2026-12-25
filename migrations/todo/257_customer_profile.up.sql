-- Note de l'équipe et repère VIP d'un client, affichés avec ses réservations
-- (docs/reservation-backoffice.md §5).
--
-- La note a sa propre colonne : customer_additional_info reçoit le complément
-- d'adresse de la caisse, réécrit à chaque commande.
--
-- Sans la migration, l'API marche comme avant et le back-office ne propose ni
-- la note ni le repère. Ordre indifférent. Rejouable.

ALTER TABLE customer
    ADD COLUMN IF NOT EXISTS vip boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS team_note varchar(255);
