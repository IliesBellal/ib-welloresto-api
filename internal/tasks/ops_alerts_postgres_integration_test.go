//go:build postgres_integration

package tasks

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"welloresto-api/internal/database/dbx/pgtest"
	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/utils/dbutils"
)

// Tout se passe dans une transaction annulée en fin de test : la base de dev
// (copie de données réelles) n'est pas modifiée, même pour ses propres
// événements en attente, que la tâche lit aussi. Les vérifications ne portent
// que sur les types itest_ops_*.
//
// Prérequis : migration 236_ops_alerts jouée sur la base de test.

type fakeOpsSender struct {
	calls []mailer.OpsAlertData
	err   error
}

func (f *fakeOpsSender) SendOpsAlert(_ []string, data mailer.OpsAlertData) error {
	f.calls = append(f.calls, data)
	return f.err
}

func opsAlertsTx(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	db := pgtest.Open(t)
	var ok bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_name = 'diagnostic_events' AND column_name = 'alerted_at')`).Scan(&ok); err != nil || !ok {
		t.Skip("migration 236_ops_alerts pas jouée sur la base de test")
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	ctx := dbutils.InjectTx(context.Background(), tx)

	for _, q := range []string{
		`INSERT INTO diagnostic_events (kind, severity, merchant_id, subject_type, subject_id, data)
			VALUES ('itest_ops_a', 'error', 'itest-1', 'order', '1', '{"n":1}'),
			       ('itest_ops_a', 'error', 'itest-1', 'order', '2', '{"n":2}'),
			       ('itest_ops_quiet', 'error', NULL, NULL, NULL, '{}'),
			       ('itest_ops_warn', 'warn', NULL, NULL, NULL, '{}')`,
		`INSERT INTO diagnostic_events (created_at, kind, severity, data)
			VALUES (now() - interval '25 hours', 'itest_ops_old', 'error', '{}')`,
		`INSERT INTO ops_alerts_sent (sent_at, kind, merchant_id, occurrences, first_at, last_at)
			VALUES (now() - interval '1 hour', 'itest_ops_quiet', NULL, 1, now(), now())`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	return db, ctx
}

func pendingItestKinds(t *testing.T, ctx context.Context) map[string]int {
	t.Helper()
	rows, err := dbutils.ExtractTx(ctx).QueryContext(ctx, `SELECT kind, count(*) FROM diagnostic_events
		WHERE kind LIKE 'itest_ops_%' AND alerted_at IS NULL GROUP BY kind`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			t.Fatal(err)
		}
		out[k] = n
	}
	return out
}

func TestRunOpsAlerts_SendsGroupsAndMarks_Postgres(t *testing.T) {
	db, ctx := opsAlertsTx(t)
	sender := &fakeOpsSender{}
	tm := &TasksManager{DB: db, OpsAlerts: OpsAlertsConfig{Recipients: []string{"ops@example.com"}, Env: "test", Sender: sender}}

	if _, err := tm.runOpsAlerts(ctx, time.Now()); err != nil {
		t.Fatalf("runOpsAlerts: %v", err)
	}
	if len(sender.calls) != 1 {
		t.Fatalf("%d e-mails, attendu 1", len(sender.calls))
	}
	seen := map[string]int{}
	for _, g := range sender.calls[0].Groups {
		seen[g.Kind] = g.Occurrences
	}
	if seen["itest_ops_a"] != 2 {
		t.Errorf("itest_ops_a : %d occurrences, attendu 2", seen["itest_ops_a"])
	}
	for _, k := range []string{"itest_ops_old", "itest_ops_quiet", "itest_ops_warn"} {
		if _, ok := seen[k]; ok {
			t.Errorf("%s ne devait pas être envoyé", k)
		}
	}

	// Seul l'avertissement (warn) reste en attente : il n'alerte jamais.
	if got := pendingItestKinds(t, ctx); len(got) != 1 || got["itest_ops_warn"] != 1 {
		t.Errorf("en attente après envoi : %v, attendu seulement itest_ops_warn", got)
	}
	var sent int
	if err := dbutils.ExtractTx(ctx).QueryRowContext(ctx, `SELECT count(*) FROM ops_alerts_sent
		WHERE kind = 'itest_ops_a' AND merchant_id = 'itest-1' AND occurrences = 2`).Scan(&sent); err != nil || sent != 1 {
		t.Errorf("ops_alerts_sent itest_ops_a : %d ligne(s), err %v", sent, err)
	}

	// Second passage : plus rien à envoyer pour ces types.
	sender.calls = nil
	if _, err := tm.runOpsAlerts(ctx, time.Now()); err != nil {
		t.Fatalf("second passage : %v", err)
	}
	for _, call := range sender.calls {
		for _, g := range call.Groups {
			if g.Kind == "itest_ops_a" {
				t.Error("itest_ops_a renvoyé au second passage")
			}
		}
	}
}

func TestRunOpsAlerts_SendFailureMarksNothing_Postgres(t *testing.T) {
	db, ctx := opsAlertsTx(t)
	sender := &fakeOpsSender{err: errors.New("brevo indisponible")}
	tm := &TasksManager{DB: db, OpsAlerts: OpsAlertsConfig{Recipients: []string{"ops@example.com"}, Sender: sender}}

	if _, err := tm.runOpsAlerts(ctx, time.Now()); err == nil {
		t.Fatal("erreur attendue quand l'envoi échoue")
	}
	got := pendingItestKinds(t, ctx)
	if got["itest_ops_a"] != 2 || got["itest_ops_old"] != 1 || got["itest_ops_quiet"] != 1 {
		t.Errorf("en attente après échec : %v, attendu tout (rien de marqué)", got)
	}
}
