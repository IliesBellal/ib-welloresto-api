package bookings

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
)

// Fermeture rapide depuis la caisse (docs/reservation-tables-v2.md §6.3) :
// l'équipe sélectionne des créneaux d'un jour, puis les ferme, réduit leur
// capacité ou les rouvre. Le dernier geste l'emporte : ce qui couvrait déjà
// ces créneaux ce jour-là est retiré, le reste des blocages est gardé.

// blockOpen : rouvrir les créneaux (aucun blocage posé).
const blockOpen = "open"

// endOfDay : fin d'un blocage qui va jusqu'au bout de la journée (la fin n'est
// pas comprise, mais aucun créneau ne commence à 23:59).
const endOfDay = "23:59"

// maxSlotRanges : au-delà, la demande n'est pas une journée de créneaux.
const maxSlotRanges = 1440

var errBlockNoSlot = &TableModeError{http.StatusBadRequest, "block_no_slot",
	"Sélectionnez au moins un créneau."}

// TimeRangeHM : plage horaire locale « HH:MM », fin non comprise.
type TimeRangeHM struct {
	TimeFrom string `json:"time_from"`
	TimeTo   string `json:"time_to"`
}

// SetBlockSlotsRequest : PUT /bookings/blocks/slots. State : full (fermer),
// limit (MaxCovers couverts présents au plus) ou open (rouvrir).
type SetBlockSlotsRequest struct {
	Date      string        `json:"date"`
	Slots     []TimeRangeHM `json:"slots"`
	State     string        `json:"state"`
	MaxCovers int           `json:"max_covers"`
}

// mergeRanges contrôle les plages, les trie et réunit celles qui se touchent.
func mergeRanges(slots []TimeRangeHM) ([]TimeRangeHM, error) {
	if len(slots) == 0 || len(slots) > maxSlotRanges {
		return nil, errBlockNoSlot
	}
	ranges := make([]TimeRangeHM, 0, len(slots))
	for _, s := range slots {
		from, errFrom := time.Parse("15:04", strings.TrimSpace(s.TimeFrom))
		to, errTo := time.Parse("15:04", strings.TrimSpace(s.TimeTo))
		if errFrom != nil || errTo != nil || !to.After(from) {
			return nil, errBlockTimes
		}
		ranges = append(ranges, TimeRangeHM{from.Format("15:04"), to.Format("15:04")})
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].TimeFrom < ranges[j].TimeFrom })
	merged := ranges[:1]
	for _, r := range ranges[1:] {
		last := &merged[len(merged)-1]
		if r.TimeFrom > last.TimeTo {
			merged = append(merged, r)
		} else if r.TimeTo > last.TimeTo {
			last.TimeTo = r.TimeTo
		}
	}
	return merged, nil
}

// carveBlock retire de b les plages ranges (triées, disjointes) le jour day.
// touched = false : b ne les couvrait pas et reste tel quel ; sinon rest est ce
// qu'il en reste (autres jours, autres heures).
func carveBlock(b bookingcore.Block, day string, ranges []TimeRangeHM) (rest []bookingcore.Block, touched bool) {
	if day < b.From || day > b.To {
		return nil, false
	}
	from, to := b.TimeFrom, b.TimeTo
	if from == "" || to == "" {
		from, to = "00:00", endOfDay
	}
	onDay := func(timeFrom, timeTo string) {
		part := b
		part.From, part.To, part.TimeFrom, part.TimeTo = day, day, timeFrom, timeTo
		rest = append(rest, part)
	}
	cursor := from
	for _, r := range ranges {
		if r.TimeTo <= from || r.TimeFrom >= to {
			continue
		}
		touched = true
		if r.TimeFrom > cursor {
			onDay(cursor, r.TimeFrom)
		}
		cursor = r.TimeTo
	}
	if !touched {
		return nil, false
	}
	if cursor < to {
		onDay(cursor, to)
	}
	date, err := time.Parse(dateLayout, day)
	if err != nil {
		return nil, false
	}
	if b.From < day {
		before := b
		before.To = date.AddDate(0, 0, -1).Format(dateLayout)
		rest = append(rest, before)
	}
	if b.To > day {
		after := b
		after.From = date.AddDate(0, 0, 1).Format(dateLayout)
		rest = append(rest, after)
	}
	return rest, true
}

// SetBlockSlots ferme, réduit ou rouvre des créneaux d'un jour, en une fois et
// sous le verrou de capacité. Renvoie les blocages en cours ou à venir.
func (s *BookingsService) SetBlockSlots(ctx context.Context, req *SetBlockSlotsRequest) ([]BookingBlock, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, models.ErrInvalidInput
	}
	today, _, err := s.merchantToday(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	ranges, err := mergeRanges(req.Slots)
	if err != nil {
		return nil, err
	}
	state := strings.TrimSpace(req.State)
	if state == bookingcore.BlockClosed {
		return nil, models.ErrInvalidInput
	}
	kind := state
	if state == blockOpen {
		kind = bookingcore.BlockFull // seule la date reste à contrôler
	}
	base, err := normalizeBlock(&CreateBlockRequest{StartsOn: req.Date, Kind: kind, MaxCovers: req.MaxCovers}, today)
	if err != nil {
		return nil, err
	}

	var out []BookingBlock
	err = bookingcore.WithCapacityLock(ctx, s.db, user.MerchantID, func(txCtx context.Context) error {
		existing, err := s.repo.listBlocks(txCtx, user.MerchantID, today)
		if err != nil {
			return err
		}
		source := bookingevents.StaffSource(ctx)
		insert := func(b bookingcore.Block) error {
			_, err := s.repo.insertBlock(txCtx, user.MerchantID, b, source, user.UserID)
			return err
		}
		for _, e := range existing {
			rest, touched := carveBlock(bookingcore.Block{From: e.StartsOn, To: e.EndsOn, TimeFrom: e.TimeFrom,
				TimeTo: e.TimeTo, Kind: e.Kind, MaxCovers: e.MaxCovers}, base.From, ranges)
			if !touched {
				continue
			}
			id, err := strconv.ParseInt(e.ID, 10, 64)
			if err != nil {
				return err
			}
			if err := s.repo.deleteBlock(txCtx, user.MerchantID, id, user.UserID); err != nil {
				return err
			}
			for _, b := range rest {
				if err := insert(b); err != nil {
					return err
				}
			}
		}
		if state != blockOpen {
			for _, r := range ranges {
				b := base
				b.TimeFrom, b.TimeTo = r.TimeFrom, r.TimeTo
				if err := insert(b); err != nil {
					return err
				}
			}
		}
		out, err = s.repo.listBlocks(txCtx, user.MerchantID, today)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	return out, nil
}

// SetBlockSlots : PUT /bookings/blocks/slots.
func (h *BookingsHandler) SetBlockSlots(w http.ResponseWriter, r *http.Request) {
	var req SetBlockSlotsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "bookings", "set_block_slots", map[string]string{"error": "invalid_request"})
		return
	}
	list, err := h.svc.SetBlockSlots(r.Context(), &req)
	if err != nil {
		if !sendTableModeError(w, "set_block_slots", err) {
			models.SendErrorJSON(w, "bookings", "set_block_slots", err)
		}
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "set_block_slots", map[string]interface{}{"status": "1", "blocks": list})
}
