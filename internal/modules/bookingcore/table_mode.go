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

	// reorgBudget : temps donné à la réorganisation d'une réservation
	// (docs/reservation-tables-v2.md §4) ; au-delà, comportement d'avant.
	// Pour la liste des créneaux, un budget commun à tous les créneaux.
	reorgBudget = 500 * time.Millisecond

	// slotLayout : format des créneaux de ComputeSlots (UTC).
	slotLayout = "2006-01-02 15:04:05"
)

// TableSnapshot : tables, combinaisons et occupations d'un établissement,
// chargées une fois par appel (pas une requête par créneau, §5.2). Fill :
// type de remplissage ; Closures et Loc : fermetures à la réservation, par
// date locale de l'établissement (docs/reservation-tables-v2.md §3).
type TableSnapshot struct {
	Tables   []tables.Table
	Combos   []tables.Combination
	Busy     []tables.Busy
	Fill     tables.FillMode
	Closures []Closure
	Floors   map[string]string // table → salle, pour les fermetures de salle
	Loc      *time.Location
}

// Request : demande de placement complétée par le réglage et les fermetures
// du jour de la réservation.
func (s *TableSnapshot) Request(party int, start, end time.Time, online bool) tables.Request {
	return tables.Request{Party: party, Start: start, End: end, Online: online, Fill: s.Fill, Closed: s.ClosedOn(start)}
}

// FilterSlotsByTables retire les créneaux sans table libre pour party (la
// surréservation n'existe plus : docs/reservation-tables-v2.md §3).
// fellBack = true : erreur ou calcul trop long, créneaux rendus tels quels
// (mode couverts) ; à signaler par l'appelant.
func FilterSlotsByTables(slots []ComputedSlot, snap *TableSnapshot, party int, online bool) (out []ComputedSlot, fellBack bool) {
	if snap == nil || len(slots) == 0 {
		return slots, false
	}
	defer func() {
		if recover() != nil {
			out, fellBack = slots, true
		}
	}()

	deadline := time.Now().Add(engineBudget)
	reorgDeadline := time.Now().Add(reorgBudget)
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
		req := snap.Request(party, start, end, online)
		if _, ok := tables.Place(snap.Tables, snap.Combos, snap.Busy, req); ok {
			continue
		}
		// Proposé si des réservations placées automatiquement peuvent
		// bouger ; revérifié à la création, sous le verrou.
		if time.Now().Before(reorgDeadline) {
			if _, ok := tables.Reorganize(snap.Tables, snap.Combos, snap.Busy, req, tables.ReorgLimits{Deadline: reorgDeadline}); ok {
				continue
			}
		}
		out[i].Available = false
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

// SafeReorganize : tables.Reorganize protégé (panique) et borné
// (reorgBudget). ok = false : rien trouvé, budget épuisé ou erreur.
func SafeReorganize(snap *TableSnapshot, req tables.Request) (plan tables.Plan, ok bool) {
	if snap == nil {
		return tables.Plan{}, false
	}
	defer func() {
		if recover() != nil {
			plan, ok = tables.Plan{}, false
		}
	}()
	return tables.Reorganize(snap.Tables, snap.Combos, snap.Busy, req, tables.ReorgLimits{Deadline: time.Now().Add(reorgBudget)})
}

// tablesFit : les tables ids (déjà attribuées) conviennent encore pour req :
// toutes actives, assez de places, aucune occupée sur le créneau. strict
// (tables attribuées automatiquement) : ni fermée ce jour-là, ni sous son
// minimum de couverts ; le choix du personnel n'y est pas soumis.
func tablesFit(snap *TableSnapshot, ids []string, req tables.Request, strict bool) bool {
	if snap == nil || len(ids) == 0 {
		return false
	}
	byID := map[string]tables.Table{}
	for _, t := range snap.Tables {
		byID[t.ID] = t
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
		t, ok := byID[id]
		if !ok || busy[id] {
			return false
		}
		if strict && (req.Closed[id] || req.Party < t.MinCovers) {
			return false
		}
		total += t.Seats
	}
	return total >= req.Party
}
