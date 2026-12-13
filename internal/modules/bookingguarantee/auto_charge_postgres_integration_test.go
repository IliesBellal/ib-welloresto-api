//go:build postgres_integration

package bookingguarantee

import (
	"strings"
	"testing"
	"time"

	stripeclient "welloresto-api/internal/infrastructure/stripe"
)

// Prélèvement automatique (§19). Demande la migration 241 ; sans elle, le
// test vérifie seulement que les lectures ne tombent pas.
//
// Les tâches ne sont pas lancées telles quelles (elles parcourent tous les
// établissements de la base) : autoChargeRound fait le même tour, limité à
// l'établissement du test.

func hasAutoChargeSchema(e *itestEnv) bool {
	var ok bool
	if err := e.db.QueryRowContext(e.ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_name = 'booking_guarantees' AND column_name = 'auto_charge_at')`).Scan(&ok); err != nil {
		e.t.Fatal(err)
	}
	return ok
}

// autoChargeRound : runAutoCharges pour le seul établissement du test.
func (e *itestEnv) autoChargeRound(now time.Time) {
	e.t.Helper()
	e.svc.now = func() time.Time { return now }
	due, err := e.svc.repo.AutoChargesDue(e.ctx, now, 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	for i := range due {
		if due[i].MerchantID == e.merchantID {
			e.svc.autoChargeOne(e.ctx, &due[i])
		}
	}
	missed, err := e.svc.repo.AutoChargesToSchedule(e.ctx, now.Add(AutoChargeNotice+AutoChargeDeadlineGap), 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	for i := range missed {
		if missed[i].MerchantID != e.merchantID {
			continue
		}
		b, err := e.svc.repo.Booking(e.ctx, e.merchantID, missed[i].BookingID)
		if err != nil {
			e.t.Fatal(err)
		}
		e.svc.scheduleAutoCharge(e.ctx, &missed[i], b, SourceSystem, "")
	}
}

func (e *itestEnv) autoBooking(status string, start time.Time) (string, *Guarantee) {
	e.t.Helper()
	id, g := e.newBooking(status, StatusActive, start)
	e.exec(`UPDATE booking_guarantees SET auto_charge = TRUE WHERE id = $1`, g.ID)
	return id, e.guarantee(id)
}

// Sans la migration 241 : lectures et réglages comme avant, rien de prévu.
func TestGuaranteeAutoChargeWithoutSchema_Postgres(t *testing.T) {
	e := newItestEnv(t)
	if hasAutoChargeSchema(e) {
		t.Skip("migration 241 appliquée : cas couvert par TestGuaranteeAutoCharge_Postgres")
	}
	bookingID, _ := e.newBooking("no_show", StatusActive, time.Now().Add(-20*time.Hour))
	g := e.guarantee(bookingID)
	if g.AutoCharge || g.AutoChargeAt != nil {
		t.Fatalf("empreinte %+v", g)
	}
	e.svc.SyncBooking(e.ctx, e.merchantID, bookingID, SourcePOS, "42")
	if _, err := e.svc.PutSettings(e.ctx, e.merchantID, Settings{MinPartySize: 1, FreeCancellationHours: 24, AutoCharge: true}); err == nil {
		t.Fatal("activation acceptée sans la migration 241")
	}
	if _, err := e.svc.PutSettings(e.ctx, e.merchantID, Settings{MinPartySize: 2, FreeCancellationHours: 12}); err != nil {
		t.Fatalf("réglages sans l'option : %v", err)
	}
	if _, err := e.svc.repo.ToProcess(e.ctx, e.merchantID, time.Now()); err != nil {
		t.Fatalf("liste à traiter : %v", err)
	}
}

func TestGuaranteeAutoCharge_Postgres(t *testing.T) {
	e := newItestEnv(t)
	if !hasAutoChargeSchema(e) {
		t.Skip("colonnes du prélèvement automatique absentes (migration 241)")
	}
	e.exec(`UPDATE merchant SET email = 'resto.itest@example.com' WHERE id = $1::int`, e.merchantID)
	paris, _ := time.LoadLocation("Europe/Paris")

	// Réglage : enregistré, annoncé dans le texte.
	amount := 2000
	v, err := e.svc.PutSettings(e.ctx, e.merchantID, Settings{AmountPerPersonCents: &amount, MinPartySize: 1, FreeCancellationHours: 24, AutoCharge: true})
	if err != nil || !v.AutoCharge || !strings.Contains(v.PolicyPreview, "automatiquement") {
		t.Fatalf("réglages %+v, %v", v, err)
	}

	// Absence notée : prélèvement prévu à J+5 10 h, client prévenu une fois.
	start := time.Now().Add(-20 * time.Hour)
	bookingID, g := e.autoBooking("no_show", start)
	e.svc.SyncBooking(e.ctx, e.merchantID, bookingID, SourcePOS, "42")
	e.svc.SyncBooking(e.ctx, e.merchantID, bookingID, SourcePOS, "42")
	want, _ := AutoChargeTime(start, paris, g.ChargeDeadline, time.Now())
	if g = e.guarantee(bookingID); g.AutoChargeAt == nil || !g.AutoChargeAt.Equal(want) {
		t.Fatalf("prélèvement prévu %v, want %v", g.AutoChargeAt, want)
	}
	if len(e.mail.notices) != 1 || e.mail.notices[0].LateCancellation || e.mail.notices[0].Amount == "" {
		t.Fatalf("annonces %+v", e.mail.notices)
	}
	if d, _ := e.svc.Detail(e.ctx, e.merchantID, bookingID); d == nil || d.AutoChargeAt == nil || !d.CanRelease {
		t.Fatalf("fiche %+v", d)
	}
	if pv := e.svc.PublicView(e.ctx, e.merchantID, bookingID); pv == nil || !pv.AutoCharge || pv.AutoChargeAt == nil {
		t.Fatalf("vue publique %+v", pv)
	}
	if items, _ := e.svc.repo.ToProcess(e.ctx, e.merchantID, time.Now()); len(items) != 1 || items[0].AutoChargeAt == nil {
		t.Fatalf("à traiter %+v", items)
	}

	// Pas encore dû : rien. Dû : montant maximum prélevé par le système.
	e.stripe.onCharge = e.stripe.succeedWith("pi_itest_auto_" + bookingID)
	e.autoChargeRound(want.Add(-time.Minute))
	if len(e.stripe.charges) != 0 {
		t.Fatal("prélevé avant l'heure")
	}
	e.autoChargeRound(want.Add(time.Minute))
	if g = e.guarantee(bookingID); g.Status != StatusCharged || *g.ChargedAmountCents != 4000 || g.AutoChargeAt != nil {
		t.Fatalf("après le prélèvement automatique : %+v", g)
	}
	if n := e.count(`SELECT count(*) FROM booking_guarantee_attempts WHERE guarantee_id = $1 AND actor_source = 'system'`, g.ID); n != 1 {
		t.Fatalf("tentatives système %d, want 1", n)
	}
	if len(e.mail.charged) != 1 || len(e.mail.failed) != 0 {
		t.Fatalf("e-mails : ticket %d, alertes %d", len(e.mail.charged), len(e.mail.failed))
	}

	// Refus : personnel prévenu (caisse + e-mail), pas de nouvelle tentative.
	refusedID, rg := e.autoBooking("no_show", start)
	e.svc.SyncBooking(e.ctx, e.merchantID, refusedID, SourcePOS, "42")
	e.stripe.onCharge = func(stripeclient.GuaranteeCharge) (stripeclient.GuaranteeChargeResult, error) {
		return stripeclient.GuaranteeChargeResult{PaymentIntentID: "pi_itest_refused_" + refusedID,
			Status: stripeclient.GuaranteeChargeFailed, DeclineCode: "insufficient_funds"}, nil
	}
	at := *e.guarantee(refusedID).AutoChargeAt
	e.autoChargeRound(at.Add(time.Minute))
	e.autoChargeRound(at.Add(20 * time.Minute))
	if rg = e.guarantee(refusedID); rg.Status != StatusChargeFailed {
		t.Fatalf("après refus : %s", rg.Status)
	}
	if e.books.chargeFailed != 1 || len(e.mail.failed) != 1 || e.mail.failed[0] != "resto.itest@example.com" {
		t.Fatalf("alertes : caisse %d, e-mails %v", e.books.chargeFailed, e.mail.failed)
	}
	if n := e.count(`SELECT count(*) FROM booking_guarantee_attempts WHERE guarantee_id = $1`, rg.ID); n != 1 {
		t.Fatalf("tentatives %d, want 1 (pas de nouvel essai automatique)", n)
	}
	if d, _ := e.svc.Detail(e.ctx, e.merchantID, refusedID); d == nil || !d.CanSendLink || d.AutoChargeAt != nil {
		t.Fatalf("fiche après refus %+v", d)
	}

	// Client finalement venu : prélèvement retiré.
	arrivedID, _ := e.autoBooking("no_show", start)
	e.svc.SyncBooking(e.ctx, e.merchantID, arrivedID, SourcePOS, "42")
	e.exec(`UPDATE bookings SET status = 'seated' WHERE booking_id = $1::int`, arrivedID)
	e.svc.SyncBooking(e.ctx, e.merchantID, arrivedID, SourcePOS, "42")
	if ag := e.guarantee(arrivedID); ag.AutoChargeAt != nil || ag.Status != StatusActive {
		t.Fatalf("client venu : %+v", ag)
	}

	// Annulation tardive : par le client, prévue ; par le personnel, jamais.
	notices := len(e.mail.notices)
	customerID, _ := e.autoBooking("cancelled", time.Now().Add(5*time.Hour))
	e.exec(`UPDATE bookings SET late_cancellation = TRUE, cancelled_by = 'CUSTOMER' WHERE booking_id = $1::int`, customerID)
	e.svc.SyncBooking(e.ctx, e.merchantID, customerID, "public", "")
	if cg := e.guarantee(customerID); cg.AutoChargeAt == nil || len(e.mail.notices) != notices+1 || !e.mail.notices[notices].LateCancellation {
		t.Fatalf("annulation tardive du client : %+v", cg)
	}
	staffID, _ := e.autoBooking("cancelled", time.Now().Add(5*time.Hour))
	e.exec(`UPDATE bookings SET late_cancellation = TRUE, cancelled_by = '42' WHERE booking_id = $1::int`, staffID)
	e.svc.SyncBooking(e.ctx, e.merchantID, staffID, SourcePOS, "42")
	if sg := e.guarantee(staffID); sg.AutoChargeAt != nil {
		t.Fatalf("annulation tardive par le personnel prévue : %+v", sg)
	}

	// Empreinte prise avant l'activation : jamais automatique.
	oldID, _ := e.newBooking("no_show", StatusActive, start)
	e.svc.SyncBooking(e.ctx, e.merchantID, oldID, SourcePOS, "42")
	if og := e.guarantee(oldID); og.AutoChargeAt != nil {
		t.Fatalf("empreinte sans annonce prévue : %+v", og)
	}

	// Annulé par le personnel en libérant la carte : plus rien n'est prélevé.
	releasedID, _ := e.autoBooking("no_show", start)
	e.svc.SyncBooking(e.ctx, e.merchantID, releasedID, SourcePOS, "42")
	if _, err := e.svc.Release(e.ctx, ReleaseInput{MerchantID: e.merchantID, BookingID: releasedID, ActorUserID: "42"}); err != nil {
		t.Fatal(err)
	}
	if rel := e.guarantee(releasedID); rel.AutoChargeAt != nil {
		t.Fatalf("libérée avec un prélèvement prévu : %+v", rel)
	}
	charges := len(e.stripe.charges)
	e.autoChargeRound(want.Add(time.Hour))
	if len(e.stripe.charges) != charges {
		t.Fatal("prélevé après libération de la carte")
	}

	// Date posée sans annonce enregistrée (e-mail en échec puis date non
	// retirée) : jamais prélevé, plus de prélèvement automatique.
	silentID, sg := e.autoBooking("no_show", start)
	e.exec(`UPDATE booking_guarantees SET auto_charge_at = now() - interval '1 minute' WHERE id = $1`, sg.ID)
	charges = len(e.stripe.charges)
	e.autoChargeRound(time.Now())
	if len(e.stripe.charges) != charges {
		t.Fatal("prélèvement automatique sans annonce")
	}
	if sg = e.guarantee(silentID); sg.AutoCharge || sg.AutoChargeAt != nil || sg.Status != StatusActive {
		t.Fatalf("sans annonce : %+v", sg)
	}

	// Changement non suivi (synchronisation perdue) : rattrapé par la tâche.
	missedID, _ := e.autoBooking("no_show", start)
	e.autoChargeRound(time.Now())
	if mg := e.guarantee(missedID); mg.AutoChargeAt == nil {
		t.Fatal("absence non suivie : prélèvement non prévu par le rattrapage")
	}
}
