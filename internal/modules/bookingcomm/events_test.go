package bookingcomm

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"welloresto-api/internal/modules/bookingevents"
)

type recordedEvents struct{ events []bookingevents.Event }

func (r *recordedEvents) Log(_ context.Context, e bookingevents.Event) error {
	r.events = append(r.events, e)
	return nil
}

// Chaque message remis au prestataire est noté dans le journal de la
// réservation, sans l'adresse ni le numéro du client
// (docs/reservation-tables-v2.md §2).
func TestBookingMessages_AreLoggedWithoutContactData(t *testing.T) {
	mail := &mockMailer{nextMessageID: "mail-1"}
	txt := &mockSMS{nextMessageID: "sms-1"}
	svc := New(mail, txt, "https://rsv.welloresto.fr", nil, nil)
	rec := &recordedEvents{}
	svc.SetEventLog(rec)

	m := baseMessage(true)
	m.MerchantID = "m_1"
	svc.SendModification(context.Background(), m)

	if len(rec.events) != 2 {
		t.Fatalf("expected 2 events (email + sms), got %d: %+v", len(rec.events), rec.events)
	}
	channels := map[string]string{}
	for _, e := range rec.events {
		if e.EventType != bookingevents.TypeBookingMessageSent || e.BookingID != "book-123" || e.MerchantID != "m_1" || e.Source != bookingevents.SourceSystem {
			t.Fatalf("unexpected event: %+v", e)
		}
		if e.Metadata["kind"] != "modification" {
			t.Fatalf("kind = %v", e.Metadata["kind"])
		}
		channels[e.Metadata["channel"].(string)] = e.Metadata["provider_message_id"].(string)
		raw, _ := json.Marshal(e.Metadata)
		for _, pii := range []string{m.CustomerEmail, "612345678", m.CustomerName} {
			if strings.Contains(string(raw), pii) {
				t.Fatalf("contact data %q in event metadata %s", pii, raw)
			}
		}
	}
	if channels["email"] != "mail-1" || channels["sms"] != "sms-1" {
		t.Fatalf("channels = %v", channels)
	}
}

// Sans réservation (liste d'attente) ou sans journal branché : rien.
func TestBookingMessages_NoBookingNoEvent(t *testing.T) {
	svc := New(&mockMailer{}, &mockSMS{}, "", nil, nil)
	rec := &recordedEvents{}
	svc.SetEventLog(rec)
	m := baseMessage(false)
	m.MerchantID = "m_1"
	m.BookingID = ""
	svc.SendConfirmation(context.Background(), m)
	if len(rec.events) != 0 {
		t.Fatalf("expected no event without booking id, got %+v", rec.events)
	}
}
