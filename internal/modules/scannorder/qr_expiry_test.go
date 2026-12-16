package scannorder

import (
	"testing"
	"time"

	"welloresto-api/internal/models"
)

func TestQRCodeExpired(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	old := now.Add(-3 * time.Hour)
	recent := now.Add(-time.Hour)
	table, server := "12", "u-1"

	cases := []struct {
		name string
		row  *models.MerchantRow
		want bool
	}{
		{"QR principal créé il y a 3 h : permanent", &models.MerchantRow{CreationDate: &old}, false},
		{"QR principal sans date", &models.MerchantRow{}, false},
		{"QR de table périmé", &models.MerchantRow{CreationDate: &old, LocationID: &table}, true},
		{"QR de serveur périmé", &models.MerchantRow{CreationDate: &old, UserID: &server}, true},
		{"QR de table encore valide", &models.MerchantRow{CreationDate: &recent, LocationID: &table}, false},
		{"QR de table sans date", &models.MerchantRow{LocationID: &table}, false},
		{"marchand inconnu", nil, false},
	}
	for _, c := range cases {
		if got := qrCodeExpired(c.row, now); got != c.want {
			t.Errorf("%s : qrCodeExpired = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestQRCodeExpired_TableOrdering(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	table, order := "12", "345"

	cases := []struct {
		name string
		row  *models.MerchantRow
		want bool
	}{
		{"QR imprimé d'il y a un mois : permanent",
			&models.MerchantRow{CreationDate: &old, LocationID: &table, QRLocationID: &table, QRPrinted: true}, false},
		{"QR de caisse lié à une note : vit avec la note",
			&models.MerchantRow{CreationDate: &old, LocationID: &table, QRLocationID: &table, QROrderID: &order}, false},
		{"ancien QR de table : 2 h, inchangé",
			&models.MerchantRow{CreationDate: &old, LocationID: &table, QRLocationID: &table}, true},
		{"flyer (ni table ni serveur) : permanent",
			&models.MerchantRow{CreationDate: &old}, false},
		{"flyer carte seule : permanent",
			&models.MerchantRow{CreationDate: &old, MenuOnly: true}, false},
	}
	for _, c := range cases {
		if got := qrCodeExpired(c.row, now); got != c.want {
			t.Errorf("%s : qrCodeExpired = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTableUnavailable(t *testing.T) {
	table, order := "12", "345"
	cases := []struct {
		name string
		row  *models.MerchantRow
		want bool
	}{
		{"QR principal / flyer : jamais concerné", &models.MerchantRow{}, false},
		{"QR imprimé, table au plan", &models.MerchantRow{QRLocationID: &table, LocationID: &table, LocationEnabled: true, QRPrinted: true}, false},
		{"QR imprimé révoqué", &models.MerchantRow{QRLocationID: &table, LocationID: &table, LocationEnabled: true, QRPrinted: true, QRDeleted: true}, true},
		{"table retirée du plan", &models.MerchantRow{QRLocationID: &table, LocationID: &table, LocationEnabled: false, QRPrinted: true}, true},
		{"table supprimée", &models.MerchantRow{QRLocationID: &table, QRPrinted: true}, true},
		{"QR de caisse, note ouverte", &models.MerchantRow{QRLocationID: &table, LocationID: &table, LocationEnabled: true, QROrderID: &order, QROrderOpen: true}, false},
		{"QR de caisse, note close", &models.MerchantRow{QRLocationID: &table, LocationID: &table, LocationEnabled: true, QROrderID: &order}, true},
		{"ancien QR de table non imprimé, supprimé logiquement : comportement inchangé",
			&models.MerchantRow{QRLocationID: &table, LocationID: &table, LocationEnabled: true, QRDeleted: true}, false},
	}
	for _, c := range cases {
		if got := tableUnavailable(c.row); got != c.want {
			t.Errorf("%s : tableUnavailable = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNewMerchantTable_CallButtons(t *testing.T) {
	loc, name := "12", "4"
	row := &models.MerchantRow{
		LocationID: &loc, LocationName: &name, QRPrinted: true,
		TableWaiterCallEnabled: true, TableBillRequestEnabled: false,
	}
	got := newMerchantTable(row)
	if got.LocationID != "12" || got.Name != "4" || !got.Printed || !got.WaiterCall || got.BillRequest {
		t.Fatalf("unexpected table: %+v", got)
	}
}
