package haccp

import (
	"testing"
	"time"

	"welloresto-api/internal/modules/openinghours"
)

func mustParisLocation(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("load Europe/Paris: %v", err)
	}
	return loc
}

func formatReminders(reminders []time.Time, loc *time.Location) []string {
	out := make([]string, 0, len(reminders))
	for _, r := range reminders {
		out = append(out, r.In(loc).Format("2006-01-02 15:04"))
	}
	return out
}

func assertReminders(t *testing.T, got []time.Time, loc *time.Location, want []string) {
	t.Helper()
	gotLabels := formatReminders(got, loc)
	if len(gotLabels) != len(want) {
		t.Fatalf("reminders = %v, want %v", gotLabels, want)
	}
	for i := range want {
		if gotLabels[i] != want[i] {
			t.Fatalf("reminders = %v, want %v", gotLabels, want)
		}
	}
}

// Service midi + soir du lundi au samedi, fermé le dimanche.
var lunchAndDinnerSlots = []openinghours.Slot{
	{DayOfWeekFrom: 1, DayOfWeekTo: 6, HourFrom: "11:30:00", HourTo: "14:30:00"},
	{DayOfWeekFrom: 1, DayOfWeekTo: 6, HourFrom: "19:00:00", HourTo: "23:00:00"},
}

func TestComputeTemperatureReminders_FirstSlotOfEachOpenDay(t *testing.T) {
	loc := mustParisLocation(t)
	// Lundi 7 décembre 2026, 8h.
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, loc)

	got := computeTemperatureReminders(lunchAndDinnerSlots, now, loc, false)

	// 30 min avant l'ouverture et 30 min avant la fin du premier créneau,
	// rien le dimanche (fermé), jamais le service du soir.
	assertReminders(t, got, loc, []string{
		"2026-12-07 11:00", "2026-12-07 14:00",
		"2026-12-08 11:00", "2026-12-08 14:00",
		"2026-12-09 11:00", "2026-12-09 14:00",
		"2026-12-10 11:00", "2026-12-10 14:00",
		"2026-12-11 11:00", "2026-12-11 14:00",
		"2026-12-12 11:00", "2026-12-12 14:00",
	})
}

func TestComputeTemperatureReminders_DoneTodaySkipsToday(t *testing.T) {
	loc := mustParisLocation(t)
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, loc)

	got := computeTemperatureReminders(lunchAndDinnerSlots, now, loc, true)

	if len(got) != 10 {
		t.Fatalf("got %d reminders, want 10 (today skipped): %v", len(got), formatReminders(got, loc))
	}
	if first := formatReminders(got, loc)[0]; first != "2026-12-08 11:00" {
		t.Fatalf("first reminder = %s, want 2026-12-08 11:00", first)
	}
}

func TestComputeTemperatureReminders_PastRemindersDropped(t *testing.T) {
	loc := mustParisLocation(t)
	// Lundi midi : le rappel de 11h est passé, celui de 14h reste.
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, loc)

	got := computeTemperatureReminders(lunchAndDinnerSlots, now, loc, false)

	labels := formatReminders(got, loc)
	if labels[0] != "2026-12-07 14:00" || labels[1] != "2026-12-08 11:00" {
		t.Fatalf("reminders start with %v, want [2026-12-07 14:00 2026-12-08 11:00 ...]", labels[:2])
	}
}

func TestComputeTemperatureReminders_SlotFromPreviousEveningIsNotAnOpening(t *testing.T) {
	loc := mustParisLocation(t)
	now := time.Date(2026, 12, 7, 0, 30, 0, 0, loc)
	// Bar ouvert tous les jours de 19h à 2h : la fin de nuit (0h-2h) vient
	// du créneau de la veille, la première ouverture du jour reste 19h.
	slots := []openinghours.Slot{{DayOfWeekFrom: 1, DayOfWeekTo: 7, HourFrom: "19:00:00", HourTo: "02:00:00"}}

	got := computeTemperatureReminders(slots, now, loc, false)

	labels := formatReminders(got, loc)
	if labels[0] != "2026-12-07 18:30" || labels[1] != "2026-12-08 01:30" {
		t.Fatalf("reminders start with %v, want [2026-12-07 18:30 2026-12-08 01:30 ...]", labels[:2])
	}
}

func TestComputeTemperatureReminders_NoOpeningHoursNoReminder(t *testing.T) {
	loc := mustParisLocation(t)
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, loc)

	if got := computeTemperatureReminders(nil, now, loc, false); len(got) != 0 {
		t.Fatalf("got %v, want no reminder without opening hours", formatReminders(got, loc))
	}
}
