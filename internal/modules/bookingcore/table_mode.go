package bookingcore

import (
	"time"

	"welloresto-api/internal/modules/bookingcore/tables"
)

// Mode « tables » (lot E, docs/reservation-tables.md §5 à §7) : un créneau
// n'est proposé que si une table (ou une combinaison) est libre, et une
// réservation confirmée est placée automatiquement. Tout ce qui suit retombe
// sur le mode « couverts » au moindre doute : réglage illisible, plan
// inutilisable, erreur, panique ou calcul trop long.

const (
	TableModeCovers = "covers"
	TableModeTables = "tables"

	// engineBudget : au-delà, le calcul est abandonné et la demande traitée
	// en mode couverts (§7).
	engineBudget = 2 * time.Second

	// slotLayout : format des créneaux de ComputeSlots (UTC).
	slotLayout = "2006-01-02 15:04:05"
)

// TableSnapshot : tables, combinaisons et occupations d'un établissement,
// chargées une fois par appel (pas une requête par créneau, §5.2).
type TableSnapshot struct {
	Tables []tables.Table
	Combos []tables.Combination
	Busy   []tables.Busy
}

// FilterSlotsByTables retire les créneaux sans table libre pour party.
// overbooking : surréservation réglée, le plafond en couverts suffit (§5.2,
// étape 3) et les créneaux sont rendus tels quels. fellBack = true : erreur
// ou calcul trop long, créneaux rendus tels quels (mode couverts) ; à
// signaler par l'appelant.
func FilterSlotsByTables(slots []ComputedSlot, snap *TableSnapshot, party int, online, overbooking bool) (out []ComputedSlot, fellBack bool) {
	if snap == nil || overbooking || len(slots) == 0 {
		return slots, false
	}
	defer func() {
		if recover() != nil {
			out, fellBack = slots, true
		}
	}()

	deadline := time.Now().Add(engineBudget)
	out = make([]ComputedSlot, len(slots))
	copy(out, slots)
	for i := range out {
		if !out[i].Available {
			continue
		}
		if time.Now().After(deadline) {
			return slots, true
		}
		start, err1 := time.ParseInLocation(slotLayout, out[i].DateFrom, time.UTC)
		end, err2 := time.ParseInLocation(slotLayout, out[i].DateTo, time.UTC)
		if err1 != nil || err2 != nil {
			continue
		}
		if _, ok := tables.Place(snap.Tables, snap.Combos, snap.Busy, tables.Request{
			Party: party, Start: start, End: end, Online: online,
		}); !ok {
			out[i].Available = false
		}
	}
	return out, false
}

// SafePlace : tables.Place protégé (panique, durée). fellBack = true :
// résultat inutilisable, à traiter en mode couverts.
func SafePlace(snap *TableSnapshot, req tables.Request) (p tables.Placement, ok, fellBack bool) {
	if snap == nil {
		return tables.Placement{}, false, true
	}
	defer func() {
		if recover() != nil {
			p, ok, fellBack = tables.Placement{}, false, true
		}
	}()
	started := time.Now()
	p, ok = tables.Place(snap.Tables, snap.Combos, snap.Busy, req)
	if time.Since(started) > engineBudget {
		return tables.Placement{}, false, true
	}
	return p, ok, false
}

// tablesFit : les tables ids (déjà attribuées) conviennent encore pour req :
// toutes actives, assez de places, aucune occupée sur le créneau.
func tablesFit(snap *TableSnapshot, ids []string, req tables.Request) bool {
	if snap == nil || len(ids) == 0 {
		return false
	}
	seats := map[string]int{}
	for _, t := range snap.Tables {
		seats[t.ID] = t.Seats
	}
	busy := map[string]bool{}
	for _, b := range snap.Busy {
		if b.Start.Before(req.End) && req.Start.Before(b.End) {
			for _, id := range b.TableIDs {
				busy[id] = true
			}
		}
	}
	total := 0
	for _, id := range ids {
		s, ok := seats[id]
		if !ok || busy[id] {
			return false
		}
		total += s
	}
	return total >= req.Party
}
