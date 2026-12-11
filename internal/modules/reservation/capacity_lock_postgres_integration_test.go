//go:build postgres_integration

package reservation

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
)

// Plusieurs réservations en ligne simultanées pour la dernière place :
// exactement une réussit, les autres reçoivent slot_unavailable (docs/robustesse-alertes.md, A4).
// Sans le verrou de capacité, les deux voyaient la place libre et la prenaient.
func TestCreateReservation_ConcurrentLastSeat_Postgres(t *testing.T) {
	db := pgtest.Open(t)
	ctx := context.Background()

	const code = "itest-capacity-lock"
	var merchantIntID int64
	t.Cleanup(func() {
		if merchantIntID == 0 {
			return
		}
		id := itoa(merchantIntID)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM customer WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM booking_duration_rules WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM hours_of_operation WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM bookings_settings WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant_parameters WHERE merchant_id = $1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM merchant WHERE id = $1`, merchantIntID)
	})

	if err := db.QueryRowContext(ctx, `
		INSERT INTO merchant (fullname, address, street_number, street, zip_code, city, siret, web_site, merchanttel, token, timezone)
		VALUES ('ITest Capacity Lock', 'addr', '1', 'street', '75001', 'Paris', 'siret-lock', 'https://example.com', '0600000000', 'tok-lock', 'Europe/Paris')
		RETURNING id`).Scan(&merchantIntID); err != nil {
		t.Fatalf("seed merchant: %v", err)
	}
	merchantID := itoa(merchantIntID)
	seed := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO merchant_parameters (merchant_id, last_menu_update) VALUES ($1, now())`, []any{merchantID}},
		{`INSERT INTO bookings_settings (merchant_id, code, auto_accept_reserve_bookings, enabled) VALUES ($1, $2, true, true)`, []any{merchantID, code}},
		{`INSERT INTO booking_duration_rules (rule_id, merchant_id, min_party_size, max_party_size, duration_minutes)
			VALUES ($1, $2, 1, 8, 90)`, []any{"itest-lock-rule-" + merchantID, merchantID}},
	}
	// Ouvert tous les jours de 9 h à 22 h, 2 couverts au total.
	for day := 1; day <= 7; day++ {
		seed = append(seed, struct {
			query string
			args  []any
		}{`INSERT INTO hours_of_operation (id, merchant_id, day_of_week_from, hour_from, day_of_week_to, hour_to, booking_capacity, enabled)
			VALUES ($1, $2, $3, '09:00:00', $3, '22:00:00', 2, true)`, []any{"itest-lock-hoo-" + merchantID + "-" + itoa(int64(day)), merchantID, day}})
	}
	for _, s := range seed {
		if _, err := db.ExecContext(ctx, s.query, s.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	paris, _ := time.LoadLocation("Europe/Paris")
	start := time.Now().In(paris).AddDate(0, 0, 3)
	startDate := time.Date(start.Year(), start.Month(), start.Day(), 12, 0, 0, 0, paris).Format("2006-01-02 15:04:05")

	svc := NewReservationService(NewReservationRepository(db), nil, nil, nil, nil)
	request := func(phone string) BookingRequest {
		return BookingRequest{
			Booking:  &BookingData{StartDate: startDate, PartySize: 2},
			Customer: &CustomerData{CustomerFirstName: "Test", CustomerLastName: phone, CustomerTel: phone},
		}
	}

	// Contrôle : le créneau est bien proposé avant la course.
	if slots := svc.GetBookingAvailability(ctx, code, startDate[:10], 2); len(slots.Slots) == 0 {
		t.Fatalf("aucun créneau proposé le %s : seed incomplet", startDate[:10])
	}

	// Connexions ouvertes d'avance : sur une base distante, ouvrir une
	// connexion prend plus de temps qu'une réservation entière, et les
	// demandes ne se chevauchaient plus (le test passait même sans verrou).
	phones := []string{"+33611112201", "+33611112202", "+33611112203", "+33611112204"}
	db.SetMaxIdleConns(3 * len(phones))
	warm := make([]*sql.Conn, 0, 3*len(phones))
	for range cap(warm) {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("warm pool: %v", err)
		}
		warm = append(warm, c)
	}
	for _, c := range warm {
		_ = c.Close()
	}

	var wg sync.WaitGroup
	ready := make(chan struct{})
	results := make([]PublicBookingResponse, len(phones))
	for i, phone := range phones {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready
			results[i] = svc.CreateReservation(ctx, code, "", request(phone))
		}()
	}
	close(ready)
	wg.Wait()

	ok, refused := 0, 0
	for _, r := range results {
		switch r.Status {
		case "1":
			ok++
		case "slot_unavailable":
			refused++
		default:
			t.Errorf("réponse inattendue : %+v", r)
		}
	}
	if ok != 1 || refused != len(phones)-1 {
		t.Fatalf("%d réussie(s), %d refusée(s) ; attendu 1 et %d : %+v", ok, refused, len(phones)-1, results)
	}
}
