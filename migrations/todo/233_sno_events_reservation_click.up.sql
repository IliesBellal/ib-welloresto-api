-- Nouvel événement d'audience ScanNOrder : reservation_click, clic sur
-- « Réserver une table » de la page restaurant (le hub a déjà
-- hub_reservation_click). Rattaché à l'établissement, sans franchise.
-- Voir docs/mesure-audience.md (D35).
--
-- Remplace la contrainte sno_events_type_check posée par la migration 194 par
-- une version à dix types. Rejouable.
--
-- ORDRE DE DÉPLOIEMENT : migration AVANT le code (l'insertion d'un lot
-- contenant le nouveau type échouerait sinon, et tout le lot serait perdu).

DO $$
BEGIN
    IF to_regclass('public.sno_events') IS NULL THEN
        RAISE NOTICE 'sno_events absente : rien à faire';
        RETURN;
    END IF;

    ALTER TABLE public.sno_events DROP CONSTRAINT IF EXISTS sno_events_type_check;

    ALTER TABLE public.sno_events
        ADD CONSTRAINT sno_events_type_check CHECK (event_type IN (
            'hub_view', 'hub_order_click', 'hub_reservation_click',
            'menu_view', 'product_view', 'add_to_cart', 'checkout_start', 'payment_redirect', 'order_created',
            'reservation_click'
        ));
END
$$;
