package bookings

import (
	"errors"
	"strings"
	"time"
)

// Réglages de réservation d'une plage d'ouverture (docs/reservation-tables-v2.md
// §1). Les horaires d'ouverture (jours, hour_from, hour_to) appartiennent à
// l'écran Établissement › Horaires d'ouverture (module pos) ; cet écran-ci ne
// règle que ce qui concerne la réservation, sur les plages existantes.

var (
	// ErrHourNotFound : plage inconnue, d'un autre établissement ou supprimée.
	ErrHourNotFound = errors.New("hour_not_found")
	// ErrBookingWindowFormat : heure illisible (attendu HH:MM ou HH:MM:SS).
	ErrBookingWindowFormat = errors.New("invalid_booking_time")
	// ErrBookingWindowOutsideOpening : première ou dernière heure de
	// réservation hors de la plage d'ouverture.
	ErrBookingWindowOutsideOpening = errors.New("booking_time_outside_opening")
	// ErrBookingWindowOrder : première heure après la dernière.
	ErrBookingWindowOrder = errors.New("booking_time_order")
)

// BookingWindowPatch : une plage d'ouverture existante et ses réglages de
// réservation. nil = inchangé. FirstBookingTime / LastBookingTime "" = vide
// (la réservation suit la plage d'ouverture).
//
// Les champs envoyés par l'ancien écran (day_of_week_*, hour_from, hour_to,
// enabled…) sont ignorés : une ancienne version du back-office ne peut plus
// modifier les horaires d'ouverture par cet écran.
type BookingWindowPatch struct {
	ID               string  `json:"id"`
	BookingCapacity  *int    `json:"booking_capacity,omitempty"`
	FirstBookingTime *string `json:"first_booking_time,omitempty"`
	LastBookingTime  *string `json:"last_booking_time,omitempty"`
	BookingsEnabled  *bool   `json:"bookings_enabled,omitempty"`
}

// normalizeClock : "12:30" → "12:30:00" ; "" reste "". Une valeur illisible
// est rendue telle quelle (ValidateBookingWindow la refuse).
func normalizeClock(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.Format("15:04:05")
		}
	}
	return v
}

func clockMinutes(v string) (int, bool) {
	t, err := time.Parse("15:04:05", normalizeClock(v))
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// ValidateBookingWindow vérifie first et last ("" = non réglée) par rapport à
// la plage d'ouverture [hourFrom ; hourTo]. Une plage qui passe minuit
// (19:00 → 01:00) est lue comme un seul service : 00:30 vient après 23:00.
// first == last est permis (une seule heure de réservation).
func ValidateBookingWindow(hourFrom, hourTo, first, last string) error {
	from, ok1 := clockMinutes(hourFrom)
	to, ok2 := clockMinutes(hourTo)
	if !ok1 || !ok2 {
		// Plage d'ouverture illisible : on ne bloque pas l'enregistrement des
		// réglages de réservation sur une donnée qu'il ne contrôle pas.
		from, to = 0, 0
	}
	span := (to - from + 1440) % 1440
	if span == 0 {
		span = 1440
	}
	rel := func(v string) (int, error) {
		m, ok := clockMinutes(v)
		if !ok {
			return 0, ErrBookingWindowFormat
		}
		r := (m - from + 1440) % 1440
		if r > span {
			return 0, ErrBookingWindowOutsideOpening
		}
		return r, nil
	}

	var rf, rl int
	var err error
	if first != "" {
		if rf, err = rel(first); err != nil {
			return err
		}
	}
	if last != "" {
		if rl, err = rel(last); err != nil {
			return err
		}
	}
	if first != "" && last != "" && rf > rl {
		return ErrBookingWindowOrder
	}
	return nil
}
