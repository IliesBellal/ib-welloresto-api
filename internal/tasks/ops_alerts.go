package tasks

import (
	"context"
	"fmt"
	"sort"
	"time"
	"unicode/utf8"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/utils/dbutils"

	"go.uber.org/zap"
)

// Alerte e-mail à l'équipe WelloResto (docs/robustesse-alertes.md, A3) : toutes
// les 15 minutes, les événements diagnostic_events de sévérité error pas encore
// traités partent dans un seul e-mail à OPS_ALERT_EMAIL, regroupés par (type,
// établissement).
const (
	opsAlertsLockKey     = "ops-alerts"
	opsAlertsRunBudget   = 2 * time.Minute
	opsAlertsBatch       = 5000
	opsAlertsBacklogAge  = 24 * time.Hour // plus vieux : marqués sans e-mail
	opsAlertsQuietPeriod = 6 * time.Hour  // un groupe signalé n'est pas re-signalé avant
	opsAlertsMaxGroups   = 50             // groupes détaillés dans l'e-mail
	opsAlertsSampleBytes = 1024
)

// OpsAlertSender envoie l'alerte de façon synchrone (brevo_mailer.BrevoMailer).
type OpsAlertSender interface {
	SendOpsAlert(to []string, data mailer.OpsAlertData) error
}

// OpsAlertsConfig : destinataires (OPS_ALERT_EMAIL), environnement (ENV, repris
// dans l'objet) et expéditeur. Sans destinataire ou sans expéditeur, la tâche
// ne fait rien.
type OpsAlertsConfig struct {
	Recipients []string
	Env        string
	Sender     OpsAlertSender
}

type opsAlertEvent struct {
	ID          int64
	CreatedAt   time.Time
	Kind        string
	MerchantID  string
	SubjectType string
	SubjectID   string
	Data        string
}

type opsAlertKey struct {
	Kind       string
	MerchantID string
}

type opsAlertGroup struct {
	opsAlertKey
	IDs     []int64
	FirstAt time.Time
	LastAt  time.Time
	Sample  opsAlertEvent
}

// opsAlertPlan : événements à marquer sans e-mail (arriéré, groupe déjà
// signalé) et groupes à envoyer.
type opsAlertPlan struct {
	QuietIDs []int64
	Groups   []*opsAlertGroup
}

// RunOpsAlerts est la tâche planifiée (toutes les 15 minutes).
func (tm *TasksManager) RunOpsAlerts() {
	cfg := tm.OpsAlerts
	if len(cfg.Recipients) == 0 || cfg.Sender == nil {
		tm.logDebug("[CRON] RunOpsAlerts: OPS_ALERT_EMAIL vide, aucune alerte envoyée")
		return
	}
	if tm.DB == nil {
		tm.logWarn("[CRON] RunOpsAlerts: base indisponible, tâche ignorée")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), opsAlertsRunBudget)
	defer cancel()

	sent, err := tm.runOpsAlerts(ctx, time.Now())
	switch {
	case isUndefinedObject(err):
		tm.logWarn("[CRON] RunOpsAlerts: table ou colonne absente (migration 236_ops_alerts pas encore jouée)", zap.Error(err))
	case err != nil:
		// Pas de diagnostics.Record : l'alerte ne doit pas s'alimenter elle-même.
		// Rien n'a été marqué : nouvelle tentative au prochain passage.
		tm.logError("[CRON] RunOpsAlerts: échec, nouvelle tentative au prochain passage", zap.Error(err))
	case sent > 0:
		tm.logInfo("[CRON] RunOpsAlerts: alerte envoyée", zap.Int("groupes", sent))
	}
}

// runOpsAlerts traite un lot et renvoie le nombre de groupes envoyés. Tout se
// passe dans une transaction verrouillée (deux instances n'envoient pas deux
// fois) ; si l'envoi échoue, rien n'est marqué.
func (tm *TasksManager) runOpsAlerts(ctx context.Context, now time.Time) (int, error) {
	sent := 0
	err := dbutils.RunInTxLocked(ctx, tm.DB, opsAlertsLockKey, func(txCtx context.Context) error {
		db := dbx.GetDB(txCtx, tm.DB)

		events, err := loadPendingOpsAlerts(txCtx, db)
		if err != nil || len(events) == 0 {
			return err
		}
		recent, err := loadRecentOpsAlertGroups(txCtx, db, now)
		if err != nil {
			return err
		}

		plan := planOpsAlert(events, recent, now)
		if len(plan.Groups) > 0 {
			data := tm.opsAlertData(ctx, plan.Groups)
			if err := tm.OpsAlerts.Sender.SendOpsAlert(tm.OpsAlerts.Recipients, data); err != nil {
				return fmt.Errorf("envoi de l'alerte: %w", err)
			}
		}

		ids := append([]int64{}, plan.QuietIDs...)
		for _, g := range plan.Groups {
			ids = append(ids, g.IDs...)
			if _, err := db.ExecContext(txCtx, `INSERT INTO ops_alerts_sent
				(kind, merchant_id, occurrences, first_at, last_at) VALUES (?, ?, ?, ?, ?)`,
				g.Kind, nullIfEmpty(g.MerchantID), len(g.IDs), g.FirstAt, g.LastAt); err != nil {
				return fmt.Errorf("ops_alerts_sent: %w", err)
			}
		}
		if _, err := db.ExecContext(txCtx, `UPDATE diagnostic_events SET alerted_at = now() WHERE id = ANY(?)`, ids); err != nil {
			return fmt.Errorf("marquage des événements: %w", err)
		}
		sent = len(plan.Groups)
		return nil
	})
	return sent, err
}

func loadPendingOpsAlerts(ctx context.Context, db *dbx.DB) ([]opsAlertEvent, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, created_at, kind, COALESCE(merchant_id, ''),
			COALESCE(subject_type, ''), COALESCE(subject_id, ''), data::text
		FROM diagnostic_events
		WHERE severity = 'error' AND alerted_at IS NULL
		ORDER BY created_at
		LIMIT ?`, opsAlertsBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []opsAlertEvent
	for rows.Next() {
		var e opsAlertEvent
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.Kind, &e.MerchantID, &e.SubjectType, &e.SubjectID, &e.Data); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func loadRecentOpsAlertGroups(ctx context.Context, db *dbx.DB, now time.Time) (map[opsAlertKey]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT kind, COALESCE(merchant_id, '')
		FROM ops_alerts_sent WHERE sent_at > ?`, now.Add(-opsAlertsQuietPeriod))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	recent := map[opsAlertKey]bool{}
	for rows.Next() {
		var k opsAlertKey
		if err := rows.Scan(&k.Kind, &k.MerchantID); err != nil {
			return nil, err
		}
		recent[k] = true
	}
	return recent, rows.Err()
}

// planOpsAlert répartit les événements (triés par date) : arriéré de plus de
// 24 h et groupes signalés depuis moins de 6 h → marqués sans e-mail ; les
// autres sont regroupés par (type, établissement), le plus fréquent d'abord.
func planOpsAlert(events []opsAlertEvent, recent map[opsAlertKey]bool, now time.Time) opsAlertPlan {
	var plan opsAlertPlan
	byKey := map[opsAlertKey]*opsAlertGroup{}
	for _, e := range events {
		key := opsAlertKey{Kind: e.Kind, MerchantID: e.MerchantID}
		if now.Sub(e.CreatedAt) > opsAlertsBacklogAge || recent[key] {
			plan.QuietIDs = append(plan.QuietIDs, e.ID)
			continue
		}
		g := byKey[key]
		if g == nil {
			g = &opsAlertGroup{opsAlertKey: key, FirstAt: e.CreatedAt, Sample: e}
			byKey[key] = g
			plan.Groups = append(plan.Groups, g)
		}
		g.IDs = append(g.IDs, e.ID)
		if e.CreatedAt.Before(g.FirstAt) {
			g.FirstAt = e.CreatedAt
		}
		if e.CreatedAt.After(g.LastAt) {
			g.LastAt = e.CreatedAt
		}
	}
	sort.SliceStable(plan.Groups, func(i, j int) bool {
		return len(plan.Groups[i].IDs) > len(plan.Groups[j].IDs)
	})
	return plan
}

// opsAlertData prépare le contenu de l'e-mail. Le nom des établissements est
// lu hors de la transaction : un échec de cette lecture (sans gravité) ne doit
// pas l'interrompre.
func (tm *TasksManager) opsAlertData(ctx context.Context, groups []*opsAlertGroup) mailer.OpsAlertData {
	data := mailer.OpsAlertData{Env: tm.OpsAlerts.Env}
	shown := groups
	if len(shown) > opsAlertsMaxGroups {
		shown = shown[:opsAlertsMaxGroups]
		for _, g := range groups[opsAlertsMaxGroups:] {
			data.HiddenGroups++
			data.HiddenEvents += len(g.IDs)
		}
	}

	names := tm.merchantNames(ctx, shown)
	paris := parisLocation()
	for _, g := range shown {
		data.Groups = append(data.Groups, mailer.OpsAlertGroup{
			Kind:         g.Kind,
			MerchantID:   g.MerchantID,
			MerchantName: names[g.MerchantID],
			Occurrences:  len(g.IDs),
			FirstAt:      g.FirstAt.In(paris).Format("02/01/2006 15:04"),
			LastAt:       g.LastAt.In(paris).Format("02/01/2006 15:04"),
			SubjectType:  g.Sample.SubjectType,
			SubjectID:    g.Sample.SubjectID,
			Sample:       truncateUTF8(g.Sample.Data, opsAlertsSampleBytes),
		})
	}
	return data
}

func (tm *TasksManager) merchantNames(ctx context.Context, groups []*opsAlertGroup) map[string]string {
	var ids []string
	for _, g := range groups {
		if g.MerchantID != "" {
			ids = append(ids, g.MerchantID)
		}
	}
	names := map[string]string{}
	if len(ids) == 0 || tm.DB == nil {
		return names
	}
	// Contexte sans la transaction de la tâche : une erreur ici l'annulerait.
	rows, err := tm.DB.QueryContext(ctx, `SELECT id::text, COALESCE(fullname, '') FROM merchant WHERE id::text = ANY($1)`, ids)
	if err != nil {
		tm.logWarn("[CRON] RunOpsAlerts: noms des établissements illisibles", zap.Error(err))
		return names
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			names[id] = name
		}
	}
	return names
}

func parisLocation() *time.Location {
	if loc, err := time.LoadLocation("Europe/Paris"); err == nil {
		return loc
	}
	return time.UTC
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// isUndefinedObject : table ou colonne absente (migration pas encore jouée).
func isUndefinedObject(err error) bool { return dbx.IsMissingSchema(err) }
