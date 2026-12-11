-- À ne passer qu'après être revenu à un code qui ne lit pas la colonne.
ALTER TABLE printers DROP COLUMN IF EXISTS label_format;
