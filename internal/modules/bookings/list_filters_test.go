package bookings

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"go.uber.org/zap"

	"welloresto-api/internal/models"
)

func TestParseListDateBounds(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	cases := []struct {
		name, from, to, wantFrom, wantBefore string
	}{
		{"un seul jour, compris en entier (hiver)", "2026-12-25", "2026-12-25", "2026-12-24 23:00:00", "2026-12-25 23:00:00"},
		{"un seul jour (été)", "2026-07-10", "2026-07-10", "2026-07-09 22:00:00", "2026-07-10 22:00:00"},
		{"passage à l'heure d'été : jour de 23 heures", "2026-03-29", "2026-03-29", "2026-03-28 23:00:00", "2026-03-29 22:00:00"},
		{"format de la caisse", "2026-12-25 00:00:00", "2026-12-25 23:59:59", "2026-12-24 23:00:00", "2026-12-25 23:00:00"},
		{"début seul", "2026-12-25", "", "2026-12-24 23:00:00", ""},
		{"fin seule", "", "2026-12-25", "", "2026-12-25 23:00:00"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			from, before, err := parseListDateBounds(tc.from, tc.to, paris)
			if err != nil || from != tc.wantFrom || before != tc.wantBefore {
				t.Fatalf("parseListDateBounds(%q, %q) = (%q, %q, %v), want (%q, %q)", tc.from, tc.to, from, before, err, tc.wantFrom, tc.wantBefore)
			}
		})
	}
	if _, _, err := parseListDateBounds("25/12/2026", "", paris); !errors.Is(err, models.ErrInvalidInput) {
		t.Fatalf("date illisible : err = %v, want ErrInvalidInput", err)
	}
}

func TestListBookingsBackOffice_DayAndSearch(t *testing.T) {
	db, mock, capture := newCapturingMockDB(t)
	defer db.Close()
	repo := NewBookingsRepository(db, zap.NewNop())

	day, search := "2026-12-25", " DuPont "
	args := []string{"m_1", "2026-12-24 23:00:00", "2026-12-25 23:00:00", "%dupont%", "%dupont%", "%dupont%"}
	mock.ExpectQuery("anything").WithArgs("m_1").
		WillReturnRows(sqlmock.NewRows([]string{"timezone"}).AddRow("Europe/Paris"))
	mock.ExpectQuery("anything").WithArgs(args[0], args[1], args[2], args[3], args[4], args[5]).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("anything").WithArgs(args[0], args[1], args[2], args[3], args[4], args[5], 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{"booking_id"}))

	if _, _, err := repo.ListBookingsBackOffice(context.Background(), "m_1", BookingListFilters{
		DateFrom: &day, DateTo: &day, Search: &search, Page: 1, Limit: 20,
	}); err != nil {
		t.Fatalf("ListBookingsBackOffice() error = %v", err)
	}
	for _, fragment := range []string{"b.booking_date_from >= ?", "b.booking_date_from < ?", "LOWER(c.customer_name) LIKE ?"} {
		if !strings.Contains(capture.lastSQL, fragment) {
			t.Fatalf("expected query to contain %q, got: %s", fragment, capture.lastSQL)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}
