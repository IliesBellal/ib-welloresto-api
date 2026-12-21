package bookings

import (
	"context"
	"testing"
	"time"

	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingevents"
)

func TestBookingDiff(t *testing.T) {
	note := "allergie"
	other := "allergie arachide"
	c1, c2 := "c1", "c2"
	from := time.Date(2026, 12, 24, 19, 0, 0, 0, time.UTC)
	before := &Booking{
		Status: "confirmed", PartySize: 2, Comment: &note,
		BookingDateFrom: from.Unix(), BookingDateTo: from.Add(90 * time.Minute).Unix(),
		Locations: []BookingLocation{{LocationID: "12"}, {LocationID: "3"}},
	}
	before.Customer.CustomerID = &c1

	same := *before
	same.Locations = []BookingLocation{{LocationID: "3"}, {LocationID: "12"}}
	if d := bookingDiff(before, &same); len(d) != 0 {
		t.Fatalf("no change expected (tables in another order), got %v", d)
	}

	after := *before
	after.PartySize = 4
	after.Comment = &other
	after.BookingDateFrom = from.Add(time.Hour).Unix()
	after.Customer.CustomerID = &c2
	after.Locations = []BookingLocation{{LocationID: "7"}}
	d := bookingDiff(before, &after)
	if ps := d["party_size"].(map[string]interface{}); ps["from"] != 2 || ps["to"] != 4 {
		t.Fatalf("party_size = %v", d["party_size"])
	}
	if d["comment_changed"] != true {
		t.Fatalf("comment_changed = %v", d["comment_changed"])
	}
	for k, v := range d {
		if v == note || v == other {
			t.Fatalf("comment text leaked in %s", k)
		}
	}
	if df := d["booking_date_from"].(map[string]interface{}); df["from"] != "2026-12-24T19:00:00Z" || df["to"] != "2026-12-24T20:00:00Z" {
		t.Fatalf("booking_date_from = %v", df)
	}
	if _, ok := d["booking_date_to"]; ok {
		t.Fatalf("booking_date_to unchanged, got %v", d["booking_date_to"])
	}
	if cu := d["customer_id"].(map[string]interface{}); cu["from"] != "c1" || cu["to"] != "c2" {
		t.Fatalf("customer_id = %v", cu)
	}
	if loc := d["location_ids"].(map[string]interface{}); len(loc["from"].([]string)) != 2 || loc["to"].([]string)[0] != "7" {
		t.Fatalf("location_ids = %v", loc)
	}
}

func TestStaffSource(t *testing.T) {
	ctx := context.Background()
	if got := bookingevents.StaffSource(ctx); got != bookingevents.SourcePOS {
		t.Fatalf("no header: %q", got)
	}
	if got := bookingevents.StaffSource(context.WithValue(ctx, models.ContextAppSource, "backoffice")); got != bookingevents.SourceBackoffice {
		t.Fatalf("backoffice: %q", got)
	}
	if got := bookingevents.StaffSource(context.WithValue(ctx, models.ContextAppSource, "kiosk")); got != bookingevents.SourcePOS {
		t.Fatalf("other: %q", got)
	}
}
