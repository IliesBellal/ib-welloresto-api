package bookings

import (
	"context"
	"strings"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
	"go.uber.org/zap"

	"welloresto-api/internal/modules/bookingcore"
)

func TestFindBookingForOrderTables_NoLocations_NoQuery(t *testing.T) {
	db, mock, _ := newCapturingMockDB(t)
	defer db.Close()

	repo := NewBookingsRepository(db, zap.NewNop())

	bookingID, status, err := repo.FindBookingForOrderTables(context.Background(), "m_1", nil)
	if err != nil || bookingID != "" || status != "" {
		t.Fatalf("FindBookingForOrderTables() = %q, %q, %v ; attendu vide", bookingID, status, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("no query expected: %v", err)
	}
}

func TestFindBookingForOrderTables_QueryShape(t *testing.T) {
	db, mock, capture := newCapturingMockDB(t)
	defer db.Close()

	repo := NewBookingsRepository(db, zap.NewNop())

	mock.ExpectQuery("anything").
		WithArgs("12", "14", "m_1", bookingcore.StatusConfirmed, bookingcore.StatusSeated).
		WillReturnRows(sqlmock.NewRows([]string{"booking_id", "status"}).AddRow("42", "seated"))

	bookingID, status, err := repo.FindBookingForOrderTables(context.Background(), "m_1", []string{"12", "14"})
	if err != nil {
		t.Fatalf("FindBookingForOrderTables() error = %v", err)
	}
	if bookingID != "42" || status != "seated" {
		t.Fatalf("got %q/%q, want 42/seated", bookingID, status)
	}
	for _, fragment := range []string{
		"bl.location_id IN (?,?)",
		"(b.status = ? OR (b.status = ? AND b.order_id IS NULL))",
		"INTERVAL '30' MINUTE",
		"LIMIT 1",
	} {
		if !strings.Contains(capture.lastSQL, fragment) {
			t.Fatalf("expected query to contain %q, got: %s", fragment, capture.lastSQL)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

// newAttachService : service réel sur sqlmock, sans notifications ni journal.
func newAttachService(t *testing.T) (*BookingsService, sqlmock.Sqlmock, func()) {
	db, mock, _ := newCapturingMockDB(t)
	repo := NewBookingsRepository(db, zap.NewNop())
	return NewBookingsService(repo, db, nil, nil, nil, nil, nil, zap.NewNop()), mock, func() { db.Close() }
}

func expectOrderHasBooking(mock sqlmock.Sqlmock, linked bool) {
	mock.ExpectQuery("anything").WithArgs("m_1", "order_1").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(linked))
}

func expectFindBooking(mock sqlmock.Sqlmock, bookingID, status string) {
	rows := sqlmock.NewRows([]string{"booking_id", "status"})
	if bookingID != "" {
		rows.AddRow(bookingID, status)
	}
	mock.ExpectQuery("anything").
		WithArgs("12", "m_1", bookingcore.StatusConfirmed, bookingcore.StatusSeated).
		WillReturnRows(rows)
}

func TestAttachOrderToBooking_AlreadyLinked_NoSearch(t *testing.T) {
	svc, mock, done := newAttachService(t)
	defer done()

	expectOrderHasBooking(mock, true)

	if err := svc.AttachOrderToBooking(context.Background(), "m_1", "order_1", []string{"12"}); err != nil {
		t.Fatalf("AttachOrderToBooking() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestAttachOrderToBooking_NoMatch_NoWrite(t *testing.T) {
	svc, mock, done := newAttachService(t)
	defer done()

	expectOrderHasBooking(mock, false)
	expectFindBooking(mock, "", "")
	// Liste d'attente : aucune entrée installée sur la table.
	mock.ExpectQuery("anything").WithArgs("m_1", bookingcore.WaitlistSeated, "12").
		WillReturnRows(sqlmock.NewRows([]string{"id", "customer_id"}))

	if err := svc.AttachOrderToBooking(context.Background(), "m_1", "order_1", []string{"12"}); err != nil {
		t.Fatalf("AttachOrderToBooking() error = %v", err)
	}
	// Un ExecContext non planifié ferait échouer le mock.
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations (no write expected): %v", err)
	}
}

func TestAttachOrderToBooking_Confirmed_SeatsAndLinksOrder(t *testing.T) {
	svc, mock, done := newAttachService(t)
	defer done()

	expectOrderHasBooking(mock, false)
	expectFindBooking(mock, "42", bookingcore.StatusConfirmed)
	mock.ExpectExec("anything").
		WithArgs(bookingcore.StatusSeated, "order_1", "42", "m_1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("anything").
		WithArgs("order_1", "m_1", "42").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := svc.AttachOrderToBooking(context.Background(), "m_1", "order_1", []string{"12"}); err != nil {
		t.Fatalf("AttachOrderToBooking() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

// Réservation installée à la main avant la commande : la commande lui est
// liée, son statut ne change pas ; la commande avait déjà un client, gardé.
func TestAttachOrderToBooking_Seated_LinksOrderAndKeepsCustomer(t *testing.T) {
	svc, mock, done := newAttachService(t)
	defer done()

	expectOrderHasBooking(mock, false)
	expectFindBooking(mock, "42", bookingcore.StatusSeated)
	mock.ExpectExec("anything").
		WithArgs("order_1", "42", "m_1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("anything").
		WithArgs("order_1", "m_1", "42").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("anything").WithArgs("order_1", "m_1").
		WillReturnRows(sqlmock.NewRows([]string{"customer_id"}).AddRow("7"))
	mock.ExpectQuery("anything").WithArgs("42", "m_1").
		WillReturnRows(sqlmock.NewRows([]string{"customer_id"}).AddRow("9"))

	if err := svc.AttachOrderToBooking(context.Background(), "m_1", "order_1", []string{"12"}); err != nil {
		t.Fatalf("AttachOrderToBooking() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

// Garder un client n'est signalé que s'il diffère de celui attendu : la caisse
// pose déjà le client de la réservation (current_booking).
func TestIsOtherCustomer(t *testing.T) {
	cases := []struct {
		order, expected string
		want            bool
	}{
		{"", "7", false},
		{"7", "7", false},
		{"7", "9", true},
		{"7", "", true},
	}
	for _, c := range cases {
		if got := isOtherCustomer(c.order, c.expected); got != c.want {
			t.Errorf("isOtherCustomer(%q, %q) = %v, want %v", c.order, c.expected, got, c.want)
		}
	}
}

func TestAttachOrderToBooking_SeatedTakenByAnotherOrder_NoCustomer(t *testing.T) {
	svc, mock, done := newAttachService(t)
	defer done()

	expectOrderHasBooking(mock, false)
	expectFindBooking(mock, "42", bookingcore.StatusSeated)
	mock.ExpectExec("anything").
		WithArgs("order_1", "42", "m_1").
		WillReturnResult(sqlmock.NewResult(0, 0))

	if err := svc.AttachOrderToBooking(context.Background(), "m_1", "order_1", []string{"12"}); err != nil {
		t.Fatalf("AttachOrderToBooking() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestAttachOrderToBooking_Waitlist_GivesCustomerOnce(t *testing.T) {
	svc, mock, done := newAttachService(t)
	defer done()

	expectOrderHasBooking(mock, false)
	expectFindBooking(mock, "", "")
	mock.ExpectQuery("anything").WithArgs("m_1", bookingcore.WaitlistSeated, "12").
		WillReturnRows(sqlmock.NewRows([]string{"id", "customer_id"}).AddRow("w_1", "7"))
	mock.ExpectExec("anything").WithArgs("order_1", "m_1", "w_1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("anything").WithArgs(int64(7), "order_1", "m_1", int64(7), "m_1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := svc.AttachOrderToBooking(context.Background(), "m_1", "order_1", []string{"12"}); err != nil {
		t.Fatalf("AttachOrderToBooking() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

// Migration 237 absente : la liste d'attente est ignorée, sans erreur.
func TestAttachOrderToBooking_WaitlistMigrationMissing_NoError(t *testing.T) {
	svc, mock, done := newAttachService(t)
	defer done()

	expectOrderHasBooking(mock, false)
	expectFindBooking(mock, "", "")
	mock.ExpectQuery("anything").WithArgs("m_1", bookingcore.WaitlistSeated, "12").
		WillReturnError(&pgconn.PgError{Code: "42703"})

	if err := svc.AttachOrderToBooking(context.Background(), "m_1", "order_1", []string{"12"}); err != nil {
		t.Fatalf("AttachOrderToBooking() error = %v, want nil", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestAutoCompleteForOrder_NoMatch_NoWrite(t *testing.T) {
	db, mock, _ := newCapturingMockDB(t)
	defer db.Close()

	repo := NewBookingsRepository(db, zap.NewNop())
	svc := NewBookingsService(repo, db, nil, nil, nil, nil, nil, zap.NewNop())

	mock.ExpectQuery("anything").
		WithArgs("m_1", "order_1", bookingcore.StatusSeated).
		WillReturnRows(sqlmock.NewRows([]string{"booking_id"}))

	if err := svc.AutoCompleteForOrder(context.Background(), "m_1", "order_1"); err != nil {
		t.Fatalf("AutoCompleteForOrder() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations (no write expected on no-match): %v", err)
	}
}

func TestAutoCompleteForOrder_Match_Completes(t *testing.T) {
	db, mock, _ := newCapturingMockDB(t)
	defer db.Close()

	repo := NewBookingsRepository(db, zap.NewNop())
	svc := NewBookingsService(repo, db, nil, nil, nil, nil, nil, zap.NewNop())

	mock.ExpectQuery("anything").
		WithArgs("m_1", "order_1", bookingcore.StatusSeated).
		WillReturnRows(sqlmock.NewRows([]string{"booking_id"}).AddRow("42"))
	mock.ExpectExec("anything").
		WithArgs(bookingcore.StatusCompleted, "42", "m_1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := svc.AutoCompleteForOrder(context.Background(), "m_1", "order_1"); err != nil {
		t.Fatalf("AutoCompleteForOrder() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}
