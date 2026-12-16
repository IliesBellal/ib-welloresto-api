DROP TABLE IF EXISTS table_payment_sessions;
DROP TABLE IF EXISTS table_calls;
ALTER TABLE merchant_parameters DROP COLUMN IF EXISTS auto_accept_sno_table_printed_orders;
ALTER TABLE merchant_parameters DROP COLUMN IF EXISTS sno_table_waiter_call_enabled;
ALTER TABLE merchant_parameters DROP COLUMN IF EXISTS sno_table_bill_request_enabled;
DROP INDEX IF EXISTS idx_qrcodes_order_id;
DROP INDEX IF EXISTS idx_qrcodes_printed_location;
ALTER TABLE qrcodes DROP COLUMN IF EXISTS order_id;
ALTER TABLE qrcodes DROP COLUMN IF EXISTS printed;
