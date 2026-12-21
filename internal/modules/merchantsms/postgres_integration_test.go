//go:build postgres_integration

package merchantsms

import (
	"context"
	"testing"

	"welloresto-api/internal/database/dbx/pgtest"
)

func TestMarketingRepository_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const merchantID = "itest-msg-m1"
	const newMerchantID = "itest-msg-m2"
	cleanup := func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_sms_monthly WHERE merchant_id = $1`, merchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_marketing_settings WHERE merchant_id IN ($1, $2)`, merchantID, newMerchantID)
		_, _ = db.ExecContext(ctx, `DELETE FROM qrcodes WHERE merchant_id = $1`, merchantID)
	}
	cleanup()
	t.Cleanup(cleanup)

	_, err := db.ExecContext(ctx, `
		INSERT INTO merchant_marketing_settings (merchant_id, sms_enabled, sms_unit_price, tracking_template)
		VALUES ($1, TRUE, 7, 'template {tracking_url}')`, merchantID)
	if err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO qrcodes (merchant_id, menu_only, enabled, code, creation_date)
		VALUES ($1, FALSE, TRUE, 'itest-qr-code', NULL)`, merchantID)
	if err != nil {
		t.Fatalf("seed qrcodes: %v", err)
	}

	repo := NewMarketingRepository(db)

	settings, err := repo.GetMarketingSettings(ctx, merchantID)
	if err != nil {
		t.Fatalf("GetMarketingSettings failed against postgres: %v", err)
	}
	if !settings.SMSEnabled || settings.QRCode != "itest-qr-code" || settings.SMSUnitPrice != 7 {
		t.Fatalf("unexpected settings: %+v", settings)
	}

	deliveryRepo := NewDeliverySMSRepository(db)
	row, err := deliveryRepo.GetDeliverySMS(ctx, merchantID)
	if err != nil || row == nil || row.Enabled || row.SMSUnitPrice != 7 || row.Template != "template {tracking_url}" {
		t.Fatalf("GetDeliverySMS = (%+v, %v)", row, err)
	}
	if err := deliveryRepo.SetDeliverySMSEnabled(ctx, merchantID, true); err != nil {
		t.Fatalf("SetDeliverySMSEnabled (update): %v", err)
	}
	row, err = deliveryRepo.GetDeliverySMS(ctx, merchantID)
	if err != nil || row == nil || !row.Enabled || row.Template != "template {tracking_url}" {
		t.Fatalf("GetDeliverySMS after update = (%+v, %v)", row, err)
	}
	if row, err := deliveryRepo.GetDeliverySMS(ctx, newMerchantID); err != nil || row != nil {
		t.Fatalf("GetDeliverySMS (no settings) = (%+v, %v), want nothing", row, err)
	}
	if err := deliveryRepo.SetDeliverySMSEnabled(ctx, newMerchantID, true); err != nil {
		t.Fatalf("SetDeliverySMSEnabled (insert): %v", err)
	}
	row, err = deliveryRepo.GetDeliverySMS(ctx, newMerchantID)
	if err != nil || row == nil || !row.Enabled {
		t.Fatalf("GetDeliverySMS after insert = (%+v, %v)", row, err)
	}

	unitPrice, err := repo.GetSMSUnitPrice(ctx, merchantID)
	if err != nil || unitPrice != 7 {
		t.Fatalf("GetSMSUnitPrice = (%v, %v), want 7", unitPrice, err)
	}
	if unitPrice, err := repo.GetSMSUnitPrice(ctx, "itest-msg-unknown"); err != nil || unitPrice != defaultSMSUnitPrice {
		t.Fatalf("GetSMSUnitPrice(unknown merchant) = (%v, %v), want the default price", unitPrice, err)
	}

	// Premier enregistrement : INSERT, puis second : branche DO UPDATE (upsert).
	// Un SMS de 3 segments puis un de 2, à 7 c le segment.
	if err := repo.RecordSMSCost(ctx, merchantID, 3, 7); err != nil {
		t.Fatalf("RecordSMSCost (insert) failed against postgres: %v", err)
	}
	if err := repo.RecordSMSCost(ctx, merchantID, 2, 7); err != nil {
		t.Fatalf("RecordSMSCost (upsert) failed against postgres: %v", err)
	}

	var smsCount, segmentCount, totalCost int
	err = db.QueryRowContext(ctx, `
		SELECT sms_count, segment_count, total_cost FROM merchant_sms_monthly
		WHERE merchant_id = $1`, merchantID).Scan(&smsCount, &segmentCount, &totalCost)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if smsCount != 2 || segmentCount != 5 || totalCost != 35 {
		t.Fatalf("expected 2 sms / 5 segments / cost 35, got %d / %d / %d", smsCount, segmentCount, totalCost)
	}
}
