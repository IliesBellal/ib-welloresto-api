package bookings

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingevents"
)

// logStaffEvent journalise une action du personnel (caisse ou back-office,
// d'après X-App-Source). Best-effort.
func (s *BookingsService) logStaffEvent(ctx context.Context, merchantID, bookingID, actor, eventType string, metadata map[string]interface{}) {
	s.logEvent(ctx, bookingevents.Event{
		MerchantID: merchantID,
		BookingID:  bookingID,
		EventType:  eventType,
		Source:     bookingevents.StaffSource(ctx),
		Actor:      actor,
		Metadata:   metadata,
	})
}

// bookingDiff : écarts entre deux états d'une réservation, pour le journal
// (docs/reservation-tables-v2.md §2). Chaque champ modifié donne
// {"from": …, "to": …} ; la note donne seulement comment_changed (son texte
// peut contenir des données personnelles). Vide si rien n'a changé.
func bookingDiff(before, after *Booking) map[string]interface{} {
	out := map[string]interface{}{}
	if before == nil || after == nil {
		return out
	}
	if before.BookingDateFrom != after.BookingDateFrom {
		out["booking_date_from"] = fromTo(unixUTC(before.BookingDateFrom), unixUTC(after.BookingDateFrom))
	}
	if before.BookingDateTo != after.BookingDateTo {
		out["booking_date_to"] = fromTo(unixUTC(before.BookingDateTo), unixUTC(after.BookingDateTo))
	}
	if before.PartySize != after.PartySize {
		out["party_size"] = fromTo(before.PartySize, after.PartySize)
	}
	if strings.TrimSpace(deref(before.Comment)) != strings.TrimSpace(deref(after.Comment)) {
		out["comment_changed"] = true
	}
	if b, a := deref(before.Customer.CustomerID), deref(after.Customer.CustomerID); b != a {
		out["customer_id"] = fromTo(b, a)
	}
	if before.Status != after.Status {
		out["status"] = fromTo(before.Status, after.Status)
	}
	if b, a := bookingLocationIDs(before), bookingLocationIDs(after); !sameIDs(b, a) {
		out["location_ids"] = fromTo(b, a)
	}
	return out
}

func fromTo(from, to interface{}) map[string]interface{} {
	return map[string]interface{}{"from": from, "to": to}
}

func unixUTC(sec int64) string {
	if sec == 0 {
		return ""
	}
	return time.Unix(sec, 0).UTC().Format(time.RFC3339)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// bookingLocationIDs : tables de la réservation, triées.
func bookingLocationIDs(b *Booking) []string {
	ids := make([]string, 0, len(b.Locations))
	for _, l := range b.Locations {
		ids = append(ids, l.LocationID)
	}
	sort.Strings(ids)
	return ids
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// BookingHistoryEvent : une ligne de l'historique d'une réservation
// (GET /bookings/{booking_id}/history). ActorName est le nom du membre du
// personnel qui a agi, vide pour le client et les actions automatiques.
type BookingHistoryEvent struct {
	ID        string                 `json:"id"`
	EventType string                 `json:"event_type"`
	Source    string                 `json:"source"`
	ActorID   string                 `json:"actor_id,omitempty"`
	ActorName string                 `json:"actor_name,omitempty"`
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
	CreatedAt time.Time              `json:"created_at"`
}

// BookingHistory : tous les événements de la réservation, du plus ancien au
// plus récent. ErrNotFound si la réservation n'est pas celle du marchand.
func (s *BookingsService) BookingHistory(ctx context.Context, bookingID string) ([]BookingHistoryEvent, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListBookingEvents(ctx, user.MerchantID, bookingID)
}

// ListBookingEvents lit booking_events pour une réservation du marchand,
// avec le nom du membre du personnel auteur de chaque action.
func (r *BookingsRepository) ListBookingEvents(ctx context.Context, merchantID, bookingID string) ([]BookingHistoryEvent, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(bookingID), 10, 64)
	if err != nil {
		return nil, models.ErrNotFound
	}
	db := dbx.GetDB(ctx, r.database)
	var exists bool
	if err := db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM bookings WHERE booking_id = ? AND merchant_id = ?)`,
		id, merchantID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, models.ErrNotFound
	}
	rows, err := db.QueryContext(ctx, `
		SELECT e.id, e.event_type, COALESCE(e.source, ''), COALESCE(e.actor, ''),
		       COALESCE(NULLIF(TRIM(CONCAT(u.first_name, ' ', u.last_name)), ''), u.name, ''),
		       COALESCE(CAST(e.metadata AS TEXT), ''), e.created_at
		FROM booking_events e
		LEFT JOIN users u ON u.user_id = e.actor
		WHERE e.merchant_id = ? AND e.booking_id = ?
		ORDER BY e.created_at, e.id`, merchantID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BookingHistoryEvent{}
	for rows.Next() {
		var ev BookingHistoryEvent
		var raw string
		if err := rows.Scan(&ev.ID, &ev.EventType, &ev.Source, &ev.ActorID, &ev.ActorName, &raw, &ev.CreatedAt); err != nil {
			return nil, err
		}
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &ev.Metadata)
		}
		// Acteur technique (« SYSTEM ») : pas un membre du personnel.
		if ev.ActorName == "" && strings.EqualFold(ev.ActorID, "SYSTEM") {
			ev.ActorID = ""
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
