-- Retour arrière de 238_order_fees. Supprime les lignes de frais : à ne jouer
-- que tant qu'aucune commande close ne porte de ligne (l'empreinte fiscale
-- d'une commande avec frais en dépend).
DROP TABLE IF EXISTS order_fees;
