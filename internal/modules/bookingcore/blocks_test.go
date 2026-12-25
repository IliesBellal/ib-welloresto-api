package bookingcore

import (
	"strings"
	"testing"
	"time"
)

// Créneaux d'un samedi soir 19:00–23:00 (repas de 90 min, pas de 30 min),
// heure de Paris, avec les blocages donnés. « 20:00 » = réservable,
// « 20:00x » = affiché complet, absent = retiré.
func blockedEvening(t *testing.T, blocks []Block, party int, occupation map[string]int) string {
	t.Helper()
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	const day = "2027-01-09"
	settings := DefaultBookingSettings()
	settings.SlotIntervalMinutes = 30
	settings.LastBookingOffsetMinutes = 60
	slots := ComputeSlots(
		SlotParams{RequestedDate: day, PartySize: party, BookingSettings: settings, Loc: paris, Blocks: BlocksOn(blocks, day, paris)},
		[]SlotRange{slotRangeForLocalDay(t, day, paris, "19:00:00", "23:00:00", 40)},
		occupation, time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC))
	var out []string
	for _, s := range ConvertComputedSlotsFromUTC(slots, paris) {
		label := s.DateFrom[11:16]
		if !s.Available {
			label += "x"
		}
		out = append(out, label)
	}
	return strings.Join(out, " ")
}

func TestComputeSlots_Blocks(t *testing.T) {
	day := func(b Block) Block { b.From, b.To = "2027-01-09", "2027-01-09"; return b }
	for _, c := range []struct {
		name   string
		blocks []Block
		want   string
	}{
		{"aucun blocage", nil, "19:00 19:30 20:00 20:30 21:00 21:30"},
		{"un autre jour", []Block{{From: "2027-01-10", To: "2027-01-10", Kind: BlockFull}}, "19:00 19:30 20:00 20:30 21:00 21:30"},
		{"complet toute la journée", []Block{day(Block{Kind: BlockFull})}, "19:00x 19:30x 20:00x 20:30x 21:00x 21:30x"},
		{"complet de 20 h à 21 h, 21 h reste réservable", []Block{day(Block{Kind: BlockFull, TimeFrom: "20:00", TimeTo: "21:00"})}, "19:00 19:30 20:00x 20:30x 21:00 21:30"},
		{"fermé de 20 h à 21 h", []Block{day(Block{Kind: BlockClosed, TimeFrom: "20:00", TimeTo: "21:00"})}, "19:00 19:30 21:00 21:30"},
		{"période, bornes comprises", []Block{{From: "2027-01-01", To: "2027-01-09", Kind: BlockClosed}}, ""},
		{"fermé l'emporte sur complet", []Block{day(Block{Kind: BlockFull}), day(Block{Kind: BlockClosed, TimeFrom: "19:00", TimeTo: "21:00"})}, "21:00x 21:30x"},
	} {
		if got := blockedEvening(t, c.blocks, 2, nil); got != c.want {
			t.Errorf("%s : %q, attendu %q", c.name, got, c.want)
		}
	}
}

func TestComputeSlots_BlockLimit(t *testing.T) {
	limit := func(max int, from, to string) Block {
		return Block{From: "2027-01-09", To: "2027-01-09", Kind: BlockLimit, MaxCovers: max, TimeFrom: from, TimeTo: to}
	}
	// 8 couverts déjà présents de 19:00 à 20:30 (18:00–19:30 UTC).
	occupation := map[string]int{"18:00:00": 8, "18:30:00": 8, "19:00:00": 8}

	if got, want := blockedEvening(t, []Block{limit(10, "", "")}, 2, occupation), "19:00 19:30 20:00 20:30 21:00 21:30"; got != want {
		t.Errorf("2 couverts sous le plafond : %q, attendu %q", got, want)
	}
	if got, want := blockedEvening(t, []Block{limit(10, "", "")}, 4, occupation), "19:00x 19:30x 20:00x 20:30 21:00 21:30"; got != want {
		t.Errorf("4 couverts au-dessus du plafond : %q, attendu %q", got, want)
	}
	// Le plus petit plafond gagne.
	if got, want := blockedEvening(t, []Block{limit(30, "", ""), limit(9, "", "")}, 2, occupation), "19:00x 19:30x 20:00x 20:30 21:00 21:30"; got != want {
		t.Errorf("deux plafonds : %q, attendu %q", got, want)
	}
	// Plafond de 21 h à 22 h : une arrivée à 20 h y est encore présente.
	if got, want := blockedEvening(t, []Block{limit(3, "21:00", "22:00")}, 4, nil), "19:00 19:30 20:00x 20:30x 21:00x 21:30x"; got != want {
		t.Errorf("plafond sur une heure : %q, attendu %q", got, want)
	}
	// Un plafond au-dessus de la capacité n'ajoute pas de places.
	if got := blockedEvening(t, []Block{limit(500, "", "")}, 2, map[string]int{"18:00:00": 40}); !strings.HasPrefix(got, "19:00x 19:30 ") {
		t.Errorf("plafond au-dessus de la capacité : %q", got)
	}
}
