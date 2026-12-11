-- Retour aux neuf types de la migration 194. À jouer APRÈS être revenu à un
-- code qui n'accepte plus reservation_click : les clics déjà mesurés sont
-- supprimés avant de reposer la contrainte.
DO $$
BEGIN
    IF to_regclass('public.sno_events') IS NULL THEN
        RETURN;
    END IF;

    ALTER TABLE public.sno_events DROP CONSTRAINT IF EXISTS sno_events_type_check;

    DELETE FROM public.sno_events WHERE event_type = 'reservation_click';

    ALTER TABLE public.sno_events
        ADD CONSTRAINT sno_events_type_check CHECK (event_type IN (
            'hub_view', 'hub_order_click', 'hub_reservation_click',
            'menu_view', 'product_view', 'add_to_cart', 'checkout_start', 'payment_redirect', 'order_created'
        ));
END
$$;
