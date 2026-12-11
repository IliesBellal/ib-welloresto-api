package tasks

import (
	"strconv"
	"testing"
	"time"

	"welloresto-api/internal/infrastructure/mailer"
)

func TestPlanOpsAlert(t *testing.T) {
	now := time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC)
	at := func(minAgo int) time.Time { return now.Add(-time.Duration(minAgo) * time.Minute) }
	events := []opsAlertEvent{
		{ID: 1, CreatedAt: now.Add(-25 * time.Hour), Kind: "panic_recovered"}, // arriéré
		{ID: 2, CreatedAt: at(30), Kind: "email_send_failed", MerchantID: "12"},
		{ID: 3, CreatedAt: at(20), Kind: "stripe_async_failed", MerchantID: "7"},
		{ID: 4, CreatedAt: at(10), Kind: "email_send_failed", MerchantID: "12"},
		{ID: 5, CreatedAt: at(9), Kind: "sms_send_failed", MerchantID: "5"}, // déjà signalé
		{ID: 6, CreatedAt: at(8), Kind: "stripe_async_failed", MerchantID: "7"},
		{ID: 7, CreatedAt: at(5), Kind: "stripe_async_failed", MerchantID: "7"},
		{ID: 8, CreatedAt: at(4), Kind: "email_send_failed", MerchantID: "13"}, // autre établissement
	}
	recent := map[opsAlertKey]bool{{Kind: "sms_send_failed", MerchantID: "5"}: true}

	plan := planOpsAlert(events, recent, now)

	if got := plan.QuietIDs; len(got) != 2 || got[0] != 1 || got[1] != 5 {
		t.Fatalf("QuietIDs = %v, attendu [1 5]", got)
	}
	if len(plan.Groups) != 3 {
		t.Fatalf("%d groupes, attendu 3", len(plan.Groups))
	}
	first := plan.Groups[0]
	if first.Kind != "stripe_async_failed" || first.MerchantID != "7" || len(first.IDs) != 3 {
		t.Fatalf("premier groupe = %+v, attendu stripe_async_failed/7 × 3", first.opsAlertKey)
	}
	if !first.FirstAt.Equal(at(20)) || !first.LastAt.Equal(at(5)) || first.Sample.ID != 3 {
		t.Errorf("dates/exemple = %v %v #%d", first.FirstAt, first.LastAt, first.Sample.ID)
	}
	if g := plan.Groups[1]; g.Kind != "email_send_failed" || g.MerchantID != "12" || len(g.IDs) != 2 {
		t.Errorf("deuxième groupe = %+v × %d", g.opsAlertKey, len(g.IDs))
	}
}

func TestPlanOpsAlert_OnlyBacklog(t *testing.T) {
	now := time.Now()
	plan := planOpsAlert([]opsAlertEvent{{ID: 9, CreatedAt: now.Add(-48 * time.Hour), Kind: "x"}}, nil, now)
	if len(plan.Groups) != 0 || len(plan.QuietIDs) != 1 {
		t.Fatalf("plan = %+v : un arriéré seul se marque sans e-mail", plan)
	}
}

func TestOpsAlertData_LimitsGroups(t *testing.T) {
	tm := &TasksManager{OpsAlerts: OpsAlertsConfig{Env: "staging"}}
	var groups []*opsAlertGroup
	for i := 0; i < opsAlertsMaxGroups+5; i++ {
		groups = append(groups, &opsAlertGroup{
			opsAlertKey: opsAlertKey{Kind: "kind_" + strconv.Itoa(i)},
			IDs:         []int64{int64(i), int64(i + 1000)},
			Sample:      opsAlertEvent{Data: `{"long":"` + string(make([]byte, 2000)) + `"}`},
		})
	}
	data := tm.opsAlertData(t.Context(), groups)
	if len(data.Groups) != opsAlertsMaxGroups || data.HiddenGroups != 5 || data.HiddenEvents != 10 {
		t.Fatalf("détaillés %d, cachés %d/%d", len(data.Groups), data.HiddenGroups, data.HiddenEvents)
	}
	if data.Total() != 2*(opsAlertsMaxGroups+5) {
		t.Errorf("Total() = %d", data.Total())
	}
	if n := len(data.Groups[0].Sample); n > opsAlertsSampleBytes+len("…") {
		t.Errorf("exemple de %d octets, attendu au plus %d", n, opsAlertsSampleBytes)
	}
	if _, err := mailer.RenderTemplate("ops_alert.html", data); err != nil {
		t.Fatalf("rendu : %v", err)
	}
}

func TestRunOpsAlerts_NoRecipientIsANoOp(t *testing.T) {
	// Ni base ni expéditeur : la tâche doit rendre la main sans paniquer.
	(&TasksManager{}).RunOpsAlerts()
	(&TasksManager{OpsAlerts: OpsAlertsConfig{Recipients: []string{"ops@example.com"}}}).RunOpsAlerts()
}
