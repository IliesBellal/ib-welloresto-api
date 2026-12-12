package order_life_cycle

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"welloresto-api/internal/models"

	"github.com/DATA-DOG/go-sqlmock"
)

func noShowFee() models.OrderFee {
	rate := 10.0
	tvaID := -2
	return models.OrderFee{Type: models.OrderFeeTypeNoShow, Label: "Frais de non-présentation", Amount: 3000, TVAID: &tvaID, TVARate: &rate}
}

func TestValidateServerOrderFee(t *testing.T) {
	zero := 0.0
	cases := []struct {
		name   string
		mutate func(*models.OrderFee)
		want   error
	}{
		{"valide", func(*models.OrderFee) {}, nil},
		{"taux 0 accepté (figé)", func(f *models.OrderFee) { f.TVARate = &zero }, nil},
		{"livraison refusée", func(f *models.OrderFee) { f.Type = models.OrderFeeTypeDelivery }, ErrOrderFeeType},
		{"type inconnu", func(f *models.OrderFee) { f.Type = "service" }, ErrOrderFeeType},
		{"montant nul", func(f *models.OrderFee) { f.Amount = 0 }, ErrOrderFeeAmount},
		{"montant négatif", func(f *models.OrderFee) { f.Amount = -1 }, ErrOrderFeeAmount},
		{"taux non figé", func(f *models.OrderFee) { f.TVARate = nil }, ErrOrderFeeRate},
		{"libellé vide", func(f *models.OrderFee) { f.Label = "  " }, ErrOrderFeeLabel},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fee := noShowFee()
			c.mutate(&fee)
			err := validateServerOrderFee(fee)
			if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("validateServerOrderFee() = %v, want %v", err, c.want)
			}
		})
	}
}

func TestInsertOrderFee(t *testing.T) {
	// ? ou $n : la requête est réécrite pour Postgres quand DB_DIALECT=postgres.
	lockQuery := `SELECT COALESCE\(state, ''\) FROM orders\s+WHERE order_id = (\?|\$1) AND merchant_id = (\?|\$2)\s+FOR UPDATE`

	t.Run("commande ouverte : ligne insérée", func(t *testing.T) {
		db, mock, _ := sqlmock.New()
		defer db.Close()
		mock.ExpectQuery(lockQuery).WithArgs("42", "m1").WillReturnRows(sqlmock.NewRows([]string{"state"}).AddRow("OPEN"))
		mock.ExpectQuery(`INSERT INTO order_fees`).
			WithArgs("42", "m1", models.OrderFeeTypeNoShow, "Frais de non-présentation", int64(3000), sqlmock.AnyArg(), 10.0).
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
		id, err := (&OrdersLifeCycleRepository{database: db}).InsertOrderFee(context.Background(), "42", "m1", noShowFee())
		if err != nil || id != 7 {
			t.Fatalf("InsertOrderFee() = %d, %v, want 7, nil", id, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("commande close : refusée", func(t *testing.T) {
		db, mock, _ := sqlmock.New()
		defer db.Close()
		mock.ExpectQuery(lockQuery).WithArgs("42", "m1").WillReturnRows(sqlmock.NewRows([]string{"state"}).AddRow("CLOSED"))
		_, err := (&OrdersLifeCycleRepository{database: db}).InsertOrderFee(context.Background(), "42", "m1", noShowFee())
		if !errors.Is(err, models.ErrOrderClosed) {
			t.Fatalf("InsertOrderFee() error = %v, want ErrOrderClosed", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("commande d'un autre établissement : introuvable", func(t *testing.T) {
		db, mock, _ := sqlmock.New()
		defer db.Close()
		mock.ExpectQuery(lockQuery).WithArgs("42", "m2").WillReturnRows(sqlmock.NewRows([]string{"state"}))
		_, err := (&OrdersLifeCycleRepository{database: db}).InsertOrderFee(context.Background(), "42", "m2", noShowFee())
		if !errors.Is(err, models.ErrNotFound) {
			t.Fatalf("InsertOrderFee() error = %v, want ErrNotFound", err)
		}
	})

	t.Run("ligne invalide : aucune requête", func(t *testing.T) {
		db, mock, _ := sqlmock.New()
		defer db.Close()
		fee := noShowFee()
		fee.Type = models.OrderFeeTypeDelivery
		if _, err := (&OrdersLifeCycleRepository{database: db}).InsertOrderFee(context.Background(), "42", "m1", fee); !errors.Is(err, ErrOrderFeeType) {
			t.Fatalf("InsertOrderFee() error = %v, want ErrOrderFeeType", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestOrderRequest_FeesFromClientIgnored(t *testing.T) {
	var req models.RequestObject
	body := `{"order":{"delivery_fees":250,"fees":[{"type":"no_show","amount":5000}]}}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	if req.Order.DeliveryFees != 250 || len(req.Order.IgnoredFees) == 0 {
		t.Fatalf("decode: delivery_fees %d, fees %q", req.Order.DeliveryFees, req.Order.IgnoredFees)
	}
	// Ne panique pas, ne bloque rien (simple avertissement).
	warnIgnoredFees(context.Background(), &req)
	warnIgnoredFees(context.Background(), nil)
}
