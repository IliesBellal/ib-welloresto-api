package bookingcore

import "time"

type IntervalBooking struct {
	PartySize       int
	StartDate       string
	EndDate         *string
	DurationMinutes *int
}

type BookingSettings struct {
	DefaultBookingDuration        int
	AutoAcceptReserveBookings     bool
	ReserveMaximumPartySize       int
	ReserveMinimumPartySize       int
	FirstBookingOffsetMinutes     int
	LastBookingOffsetMinutes      int
	CancelBookingLimitOffsetHours int
	SlotIntervalMinutes           int
	CancelableByCustomer          bool
	Enabled                       bool
	OverbookingPercent            int
	MaxBookingHorizonDays         int
	PendingExpirationHours        int
	// MinBookingNoticeMinutes : délai minimum entre maintenant et l'arrivée
	// (0 = aucun). Réglage du restaurant en ligne ; la caisse passe
	// StaffBookingNoticeMinutes.
	MinBookingNoticeMinutes int
}

// StaffBookingNoticeMinutes : délai des créneaux affichés à l'équipe, qui
// n'est pas soumise au préavis demandé aux clients.
const StaffBookingNoticeMinutes = 60

type DurationRule struct {
	MinPartySize    int
	MaxPartySize    int
	DurationMinutes int
	Enabled         bool
}

type SlotRange struct {
	ID                  string
	StartUTC            time.Time
	EndUTC              time.Time
	BookingCapacity     int
	FirstBookingTimeUTC *time.Time
	LastBookingTimeUTC  *time.Time
}

type SlotParams struct {
	RequestedDate   string
	PartySize       int
	BookingSettings BookingSettings
	DurationRules   []DurationRule
	// Loc : fuseau de l'établissement, pour savoir quel jour on est chez lui
	// (UTC si nil).
	Loc *time.Location
	// Blocks : blocages ponctuels du jour (BlocksOn). Créneaux des clients
	// seulement ; vide pour le personnel.
	Blocks []SlotBlock
}

type ComputedSlot struct {
	HourOfOperationID string
	DateFrom          string
	DateTo            string
	DurationMinutes   int
	Available         bool
	Capacity          int
	RemainingCapacity int
}

func NormalizeRequestedDate(t time.Time) string {
	return t.Format("2006-01-02")
}

func DefaultBookingSettings() BookingSettings {
	return BookingSettings{
		DefaultBookingDuration:        90,
		ReserveMaximumPartySize:       8,
		ReserveMinimumPartySize:       1,
		LastBookingOffsetMinutes:      60,
		CancelBookingLimitOffsetHours: 48,
		SlotIntervalMinutes:           15,
		CancelableByCustomer:          true,
		Enabled:                       true,
		OverbookingPercent:            0,
		MaxBookingHorizonDays:         90,
		PendingExpirationHours:        24,
		MinBookingNoticeMinutes:       60,
	}
}

func NormalizeBookingSettings(settings BookingSettings) BookingSettings {
	defaults := DefaultBookingSettings()

	if settings.DefaultBookingDuration <= 0 {
		settings.DefaultBookingDuration = defaults.DefaultBookingDuration
	}
	if settings.ReserveMaximumPartySize <= 0 {
		settings.ReserveMaximumPartySize = defaults.ReserveMaximumPartySize
	}
	if settings.ReserveMinimumPartySize <= 0 {
		settings.ReserveMinimumPartySize = defaults.ReserveMinimumPartySize
	}
	if settings.LastBookingOffsetMinutes <= 0 {
		settings.LastBookingOffsetMinutes = defaults.LastBookingOffsetMinutes
	}
	if settings.CancelBookingLimitOffsetHours <= 0 {
		settings.CancelBookingLimitOffsetHours = defaults.CancelBookingLimitOffsetHours
	}
	if settings.SlotIntervalMinutes <= 0 {
		settings.SlotIntervalMinutes = defaults.SlotIntervalMinutes
	}
	if settings.MaxBookingHorizonDays <= 0 {
		settings.MaxBookingHorizonDays = defaults.MaxBookingHorizonDays
	}
	if settings.PendingExpirationHours <= 0 {
		settings.PendingExpirationHours = defaults.PendingExpirationHours
	}
	if settings.MinBookingNoticeMinutes < 0 {
		settings.MinBookingNoticeMinutes = defaults.MinBookingNoticeMinutes
	}
	if settings.OverbookingPercent < 0 {
		settings.OverbookingPercent = defaults.OverbookingPercent
	}

	return settings
}

func ResolveDurationMinutes(partySize int, settings BookingSettings, rules []DurationRule) int {
	settings = NormalizeBookingSettings(settings)

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if partySize >= rule.MinPartySize && partySize <= rule.MaxPartySize && rule.DurationMinutes > 0 {
			return rule.DurationMinutes
		}
	}

	return settings.DefaultBookingDuration
}

// parseIntervalTime lit une date de réservation scannée en texte et la ramène
// en UTC (les clés d'occupation sont des heures UTC). database/sql la formate
// en RFC 3339 dans le fuseau du serveur : « …Z » sur Render, « …+01:00 » sur
// un poste en heure de Paris. L'ancien format figé « …Z » ignorait alors
// toutes les réservations existantes, donc la capacité.
func parseIntervalTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

func BuildOccupationByInterval(bookings []IntervalBooking, interval int, settings BookingSettings, rules []DurationRule) map[string]int {
	settings = NormalizeBookingSettings(settings)
	occ := make(map[string]int)

	for _, b := range bookings {
		start, _ := parseIntervalTime(b.StartDate)
		end := start

		if b.EndDate != nil {
			end, _ = parseIntervalTime(*b.EndDate)
		} else if b.DurationMinutes != nil && *b.DurationMinutes > 0 {
			end = start.Add(time.Duration(*b.DurationMinutes) * time.Minute)
		} else {
			end = start.Add(time.Duration(ResolveDurationMinutes(b.PartySize, settings, rules)) * time.Minute)
		}

		cur := start
		for cur.Before(end) {
			key := cur.Format("15:04:05")
			occ[key] += b.PartySize
			cur = cur.Add(time.Duration(interval) * time.Minute)
		}
	}

	return occ
}

func ComputeSlots(params SlotParams, ranges []SlotRange, occupation map[string]int, now time.Time) []ComputedSlot {
	settings := NormalizeBookingSettings(params.BookingSettings)
	if params.PartySize < settings.ReserveMinimumPartySize || params.PartySize > settings.ReserveMaximumPartySize {
		return nil
	}

	durationMinutes := ResolveDurationMinutes(params.PartySize, settings, params.DurationRules)
	requestedDate, err := time.ParseInLocation("2006-01-02", params.RequestedDate, time.UTC)
	if err != nil {
		return nil
	}

	requestedDayStart := time.Date(requestedDate.Year(), requestedDate.Month(), requestedDate.Day(), 0, 0, 0, 0, time.UTC)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if requestedDayStart.After(todayStart.AddDate(0, 0, settings.MaxBookingHorizonDays)) {
		return nil
	}

	// Préavis : vaut aussi pour les jours suivants (préavis de 24 h ou plus).
	// Les jours passés, consultés en caisse, ne changent pas.
	minBookingNoticeBoundary := now.Add(time.Duration(settings.MinBookingNoticeMinutes) * time.Minute)
	slots := []ComputedSlot{}
	loc := params.Loc
	if loc == nil {
		loc = time.UTC
	}
	nowStr := now.In(loc).Format("2006-01-02")

	for _, tr := range ranges {
		start := tr.StartUTC
		endOfService := tr.EndUTC

		if tr.FirstBookingTimeUTC != nil && tr.FirstBookingTimeUTC.After(start) {
			start = *tr.FirstBookingTimeUTC
		}

		last := endOfService.Add(-time.Duration(settings.LastBookingOffsetMinutes) * time.Minute)
		if tr.LastBookingTimeUTC != nil && tr.LastBookingTimeUTC.Before(last) {
			last = *tr.LastBookingTimeUTC
		}

		lastByDuration := endOfService.Add(-time.Duration(durationMinutes) * time.Minute)
		if lastByDuration.Before(last) {
			last = lastByDuration
		}

		for !start.After(last) {
			available := true
			switch arrivalBlock(params.Blocks, start) {
			case BlockClosed:
				start = start.Add(time.Duration(settings.SlotIntervalMinutes) * time.Minute)
				continue
			case BlockFull:
				available = false
			}
			maxOcc := 0
			startOcc := occupation[start.Format("15:04:05")]

			if params.RequestedDate >= nowStr && start.Before(minBookingNoticeBoundary) {
				available = false
			}

			newStart := start
			newEnd := start.Add(time.Duration(durationMinutes) * time.Minute)

			if newEnd.After(endOfService) {
				available = false
			}

			cur := newStart
			for cur.Before(newEnd) {
				occ := occupation[cur.Format("15:04:05")]
				if occ > maxOcc {
					maxOcc = occ
				}
				if limit, ok := coversLimit(params.Blocks, cur); ok && occ+params.PartySize > limit {
					available = false
				}
				cur = cur.Add(time.Duration(settings.SlotIntervalMinutes) * time.Minute)
			}

			// Plus de surréservation : la capacité de la plage fait foi
			// (docs/reservation-tables-v2.md §3).
			capacity := tr.BookingCapacity
			remaining := capacity - startOcc
			if capacity-maxOcc < params.PartySize {
				available = false
			}

			slot := ComputedSlot{
				HourOfOperationID: tr.ID,
				DateFrom:          start.Format("2006-01-02 15:04:05"),
				DateTo:            newEnd.Format("2006-01-02 15:04:05"),
				DurationMinutes:   durationMinutes,
				Available:         available,
				Capacity:          capacity,
				RemainingCapacity: remaining,
			}

			slots = append(slots, slot)
			start = start.Add(time.Duration(settings.SlotIntervalMinutes) * time.Minute)
		}
	}

	return slots
}

func ConvertComputedSlotsFromUTC(slots []ComputedSlot, loc *time.Location) []ComputedSlot {
	if loc == nil {
		loc = time.UTC
	}

	converted := make([]ComputedSlot, 0, len(slots))
	for _, slot := range slots {
		updated := slot

		if from, err := time.ParseInLocation("2006-01-02 15:04:05", slot.DateFrom, time.UTC); err == nil {
			updated.DateFrom = from.In(loc).Format("2006-01-02 15:04:05")
		}

		if to, err := time.ParseInLocation("2006-01-02 15:04:05", slot.DateTo, time.UTC); err == nil {
			updated.DateTo = to.In(loc).Format("2006-01-02 15:04:05")
		}

		converted = append(converted, updated)
	}

	return converted
}
