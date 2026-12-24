package reservation

import (
	"strings"
	"time"

	"welloresto-api/internal/modules/bookingcore"
)

// publicBookingDiff : écarts d'une modification en ligne, pour le journal
// (docs/reservation-tables-v2.md §2) : {"from": …, "to": …} par champ, la note
// seulement signalée modifiée (son texte peut contenir des données
// personnelles).
func publicBookingDiff(before, after *BookingData) map[string]interface{} {
	out := map[string]interface{}{}
	if before == nil || after == nil {
		return out
	}
	if b, a := eventTime(before.StartDate), eventTime(after.StartDate); b != a {
		out["booking_date_from"] = map[string]interface{}{"from": b, "to": a}
	}
	if b, a := eventTime(before.EndDate), eventTime(after.EndDate); b != a {
		out["booking_date_to"] = map[string]interface{}{"from": b, "to": a}
	}
	if before.PartySize != after.PartySize {
		out["party_size"] = map[string]interface{}{"from": before.PartySize, "to": after.PartySize}
	}
	if strings.TrimSpace(derefString(before.Comment)) != strings.TrimSpace(derefString(after.Comment)) {
		out["comment_changed"] = true
	}
	if b, a := bookingcore.NormalizeLegacyStatus(before.Status), bookingcore.NormalizeLegacyStatus(after.Status); b != a {
		out["status"] = map[string]interface{}{"from": b, "to": a}
	}
	return out
}

// eventTime : date lue en base (UTC), au format RFC 3339 du journal.
func eventTime(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05.999999999Z07:00"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return raw
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
