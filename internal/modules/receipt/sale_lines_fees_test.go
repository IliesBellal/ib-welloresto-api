package receipt

import (
	"context"
	"strings"
	"testing"

	"welloresto-api/internal/models"
	"welloresto-api/internal/orderfees"

	"github.com/DATA-DOG/go-sqlmock"
)

var saleLineCols = []string{"kind", "sort_item", "sort_kind", "sort_sub", "label", "qty", "unit", "rate"}

func TestGetOrderSaleLines_OtherFeeLine(t *testing.T) {
	defer orderfees.SetForTest(true)()
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`FROM order_fees f`).
		WithArgs("42", "42", "42", "42", "42", "42").
		WillReturnRows(sqlmock.NewRows(saleLineCols).
			AddRow("X", nil, 4, 9, "Frais de non-présentation", 1, 3000, 10.0).
			AddRow("D", nil, 5, 0, "", 1, 0, 0.0))

	lines, discount, err := NewReceiptRepository(db).GetOrderSaleLines(context.Background(), "42")
	if err != nil {
		t.Fatal(err)
	}
	if discount != 0 || len(lines) != 1 {
		t.Fatalf("lines = %+v, discount = %d", lines, discount)
	}
	if l := lines[0]; l.Kind != models.SnapshotKindFee || l.UnitTTC != 3000 || l.Rate != 10 || l.Label != "Frais de non-présentation" {
		t.Fatalf("fee line = %+v", l)
	}
}

func TestGetOrderSaleLines_FeeWithoutRateRefused(t *testing.T) {
	defer orderfees.SetForTest(true)()
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`FROM order_fees f`).
		WillReturnRows(sqlmock.NewRows(saleLineCols).
			AddRow("X", nil, 4, 9, "Frais de non-présentation", 1, 3000, nil))

	_, _, err := NewReceiptRepository(db).GetOrderSaleLines(context.Background(), "42")
	if err == nil || !strings.Contains(err.Error(), "sans taux de TVA") {
		t.Fatalf("error = %v, want explicit missing-rate error", err)
	}
}

func TestGetOrderSaleLines_NoFeesTableKeepsOldQuery(t *testing.T) {
	defer orderfees.SetForTest(false)()
	db, mock, _ := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_, actual string) error {
		if strings.Contains(actual, "order_fees") {
			t.Errorf("order_fees queried without the table")
		}
		return nil
	})))
	defer db.Close()
	mock.ExpectQuery(``).
		WithArgs("42", "42", "42", "42", "42").
		WillReturnRows(sqlmock.NewRows(saleLineCols).AddRow("D", nil, 5, 0, "", 1, 0, 0.0))
	if _, _, err := NewReceiptRepository(db).GetOrderSaleLines(context.Background(), "42"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
