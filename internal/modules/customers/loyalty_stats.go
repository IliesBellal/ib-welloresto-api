package customers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
)

// Statistiques de la fidélité d'un établissement sur une période
// (docs/fidelite-parcours-et-cadeaux.md §11) :
//   - émises, utilisées, expirées, supprimées et encore disponibles ;
//   - coût offert : ce que les récompenses ont retiré des commandes closes
//     (prix de l'unité offerte, part des réductions) ;
//   - taux de retour à 30 et 60 jours : part des récompenses émises suivies
//     d'une nouvelle commande du client dans ce délai ;
//   - messages envoyés (annonces, rappels, par canal) ;
//   - le détail par programme, et les cadeaux de l'équipe à part.

// LoyaltyStatsCounts : compteurs d'un programme ou de l'ensemble.
type LoyaltyStatsCounts struct {
	Issued      int `json:"issued"`
	Used        int `json:"used"`
	Expired     int `json:"expired"`
	Revoked     int `json:"revoked"`
	CostOffered int `json:"cost_offered"` // centimes
}

// LoyaltyReturnRate : récompenses émises depuis au moins Days jours
// (Eligible) et suivies d'une commande du client dans ce délai (Returned).
type LoyaltyReturnRate struct {
	Days     int     `json:"days"`
	Eligible int     `json:"eligible"`
	Returned int     `json:"returned"`
	Rate     float64 `json:"rate"`
}

// LoyaltyProgramStats : une ligne par programme ; ProgramID vide = cadeaux
// de l'équipe (récompenses créées depuis la fiche client).
type LoyaltyProgramStats struct {
	ProgramID string `json:"program_id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	LoyaltyStatsCounts
}

// LoyaltyMessageStats : messages de fidélité envoyés sur la période.
type LoyaltyMessageStats struct {
	AnnouncementsSent int `json:"announcements_sent"`
	RemindersSent     int `json:"reminders_sent"`
	SMSSent           int `json:"sms_sent"`
	EmailsSent        int `json:"emails_sent"`
	SkippedNoConsent  int `json:"skipped_no_consent"`
	SkippedNoContact  int `json:"skipped_no_contact"`
	Failed            int `json:"failed"`
}

// LoyaltyStats : réponse de GET /customers/loyalty-stats.
type LoyaltyStats struct {
	From      string                `json:"from"`
	To        string                `json:"to"` // inclus
	Totals    LoyaltyStatsCounts    `json:"totals"`
	Available int                   `json:"available"` // aujourd'hui, toutes périodes
	UseRate   float64               `json:"use_rate"`  // utilisées / émises sur la période
	Return30  LoyaltyReturnRate     `json:"return_30"`
	Return60  LoyaltyReturnRate     `json:"return_60"`
	Messages  LoyaltyMessageStats   `json:"messages"`
	Programs  []LoyaltyProgramStats `json:"programs"`
}

// loyaltyValidOrder : commande comptée (close, ni supprimée ni annulée, pas
// une commande de frais de réservation).
const loyaltyValidOrder = `o.state IN ('CLOSED', 'DONE') AND upper(o.brand_status) NOT IN ('DELETED', 'CANCELED') AND COALESCE(o.order_source, '') <> 'RESERVATION'`

// rewardMerchant : établissement d'une récompense (programme pour une
// récompense émise avant la migration 229).
const rewardMerchant = `COALESCE(cr.merchant_id, clp.merchant_id)`

// GetLoyaltyStats calcule les statistiques de [from, to).
func (r *CustomersRepository) GetLoyaltyStats(ctx context.Context, merchantID string, from, to, now time.Time) (*LoyaltyStats, error) {
	db := dbx.GetDB(ctx, r.database)
	byProgram := map[string]*LoyaltyProgramStats{}
	program := func(id string) *LoyaltyProgramStats {
		p := byProgram[id]
		if p == nil {
			p = &LoyaltyProgramStats{ProgramID: id}
			byProgram[id] = p
		}
		return p
	}

	// Émises, utilisées, expirées, supprimées, par programme.
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(cr.loyalty_program_id, ''),
		       COUNT(*) FILTER (WHERE cr.creation_date >= ? AND cr.creation_date < ?),
		       COUNT(*) FILTER (WHERE cr.is_used AND cr.usage_date >= ? AND cr.usage_date < ?),
		       COUNT(*) FILTER (WHERE NOT cr.is_used AND cr.revoked_at IS NULL
		                          AND cr.expires_at >= ? AND cr.expires_at < ? AND cr.expires_at <= ?),
		       COUNT(*) FILTER (WHERE cr.revoked_at >= ? AND cr.revoked_at < ?)
		FROM customer_rewards cr
		LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
		WHERE `+rewardMerchant+` = ?
		GROUP BY 1`, from, to, from, to, from, to, now, from, to, merchantID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var c LoyaltyStatsCounts
		if err := rows.Scan(&id, &c.Issued, &c.Used, &c.Expired, &c.Revoked); err != nil {
			rows.Close()
			return nil, err
		}
		p := program(id)
		p.Issued, p.Used, p.Expired, p.Revoked = c.Issued, c.Used, c.Expired, c.Revoked
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Coût offert : lignes des commandes closes de la période portant une
	// récompense. Produit offert : son prix de base ; réduction : sa part.
	rows, err = db.QueryContext(ctx, `
		SELECT COALESCE(cr.loyalty_program_id, ''),
		       COALESCE(SUM(CASE WHEN oi.reward_discount > 0 THEN oi.reward_discount
		                         ELSE GREATEST(COALESCE(oi.base_price, oi.price) - oi.price, 0) END * oi.quantity), 0)
		FROM orderitems oi
		JOIN orders o ON o.order_id = oi.order_id
		JOIN customer_rewards cr ON cr.reward_id = oi.reward_id
		WHERE oi.merchant_id = ? AND oi.reward_id IS NOT NULL
		  AND o.creation_date >= ? AND o.creation_date < ?
		  AND `+loyaltyValidOrder+`
		GROUP BY 1`, merchantID, from, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var cost int
		if err := rows.Scan(&id, &cost); err != nil {
			rows.Close()
			return nil, err
		}
		program(id).CostOffered = cost
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Noms et types des programmes, actifs ou non (une récompense survit à la
	// suppression de son programme).
	if len(byProgram) > 0 {
		ids := make([]string, 0, len(byProgram))
		for id := range byProgram {
			if id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			rows, err = db.QueryContext(ctx, `
				SELECT id, name, type FROM customer_loyalty_programs WHERE id = ANY(?)`, ids)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var id, name, typ string
				if err := rows.Scan(&id, &name, &typ); err != nil {
					rows.Close()
					return nil, err
				}
				p := program(id)
				p.Name, p.Type = name, typ
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}
		}
	}

	stats := &LoyaltyStats{
		From: from.Format("2006-01-02"),
		To:   to.AddDate(0, 0, -1).Format("2006-01-02"),
	}
	for id, p := range byProgram {
		if p.Issued+p.Used+p.Expired+p.Revoked+p.CostOffered == 0 {
			continue
		}
		if id == "" {
			p.Name, p.Type = "Offertes par l'équipe", "manual"
		} else if p.Name == "" {
			p.Name = "Programme supprimé"
		}
		stats.Totals.Issued += p.Issued
		stats.Totals.Used += p.Used
		stats.Totals.Expired += p.Expired
		stats.Totals.Revoked += p.Revoked
		stats.Totals.CostOffered += p.CostOffered
		stats.Programs = append(stats.Programs, *p)
	}
	sortProgramStats(stats.Programs)
	if stats.Totals.Issued > 0 {
		stats.UseRate = float64(stats.Totals.Used) / float64(stats.Totals.Issued)
	}

	// Disponibles aujourd'hui.
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM customer_rewards cr
		LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
		WHERE `+rewardMerchant+` = ?
		  AND NOT cr.is_used AND cr.usage_date IS NULL AND cr.revoked_at IS NULL
		  AND (cr.expires_at IS NULL OR cr.expires_at > ?)`, merchantID, now).Scan(&stats.Available); err != nil {
		return nil, err
	}

	// Taux de retour.
	for _, rr := range []*LoyaltyReturnRate{&stats.Return30, &stats.Return60} {
		days := 30
		if rr == &stats.Return60 {
			days = 60
		}
		rr.Days = days
		if err := db.QueryRowContext(ctx, `
			SELECT COUNT(*),
			       COUNT(*) FILTER (WHERE EXISTS (
			           SELECT 1 FROM orders o
			           WHERE o.merchant_id = `+rewardMerchant+`
			             AND CAST(o.customer_id AS TEXT) = cr.customer_id
			             AND o.creation_date > cr.creation_date
			             AND o.creation_date <= cr.creation_date + ? * INTERVAL '1 day'
			             AND `+loyaltyValidOrder+`))
			FROM customer_rewards cr
			LEFT JOIN customer_loyalty_programs clp ON clp.id = cr.loyalty_program_id
			WHERE `+rewardMerchant+` = ?
			  AND cr.creation_date >= ? AND cr.creation_date < ?
			  AND cr.creation_date <= CAST(? AS timestamptz) - ? * INTERVAL '1 day'`,
			days, merchantID, from, to, now, days).Scan(&rr.Eligible, &rr.Returned); err != nil {
			return nil, err
		}
		if rr.Eligible > 0 {
			rr.Rate = float64(rr.Returned) / float64(rr.Eligible)
		}
	}

	// Messages (table de la migration 231, absente avant : pas de messages).
	var hasMessages bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('loyalty_messages') IS NOT NULL`).Scan(&hasMessages); err != nil {
		return nil, err
	}
	if hasMessages {
		m := &stats.Messages
		if err := db.QueryRowContext(ctx, `
			SELECT COUNT(*) FILTER (WHERE status = 'sent' AND kind = 'announcement'),
			       COUNT(*) FILTER (WHERE status = 'sent' AND kind = 'reminder'),
			       COUNT(*) FILTER (WHERE status = 'sent' AND channel = 'sms'),
			       COUNT(*) FILTER (WHERE status = 'sent' AND channel = 'email'),
			       COUNT(*) FILTER (WHERE status = 'skipped_no_consent'),
			       COUNT(*) FILTER (WHERE status = 'skipped_no_contact'),
			       COUNT(*) FILTER (WHERE status = 'failed')
			FROM loyalty_messages
			WHERE merchant_id = ? AND created_at >= ? AND created_at < ?`, merchantID, from, to).
			Scan(&m.AnnouncementsSent, &m.RemindersSent, &m.SMSSent, &m.EmailsSent, &m.SkippedNoConsent, &m.SkippedNoContact, &m.Failed); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return stats, nil
}

// sortProgramStats : programmes par nombre de récompenses émises, cadeaux de
// l'équipe en dernier.
func sortProgramStats(p []LoyaltyProgramStats) {
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && programBefore(p[j], p[j-1]); j-- {
			p[j], p[j-1] = p[j-1], p[j]
		}
	}
}

func programBefore(a, b LoyaltyProgramStats) bool {
	if (a.ProgramID == "") != (b.ProgramID == "") {
		return b.ProgramID == ""
	}
	if a.Issued != b.Issued {
		return a.Issued > b.Issued
	}
	return a.Name < b.Name
}

// maxLoyaltyStatsDays : période maximale d'une requête de statistiques.
const maxLoyaltyStatsDays = 366

// parseLoyaltyStatsPeriod lit from et to (AAAA-MM-JJ, to inclus) ; par défaut
// les 90 derniers jours. Renvoie [from, to+1 jour).
func parseLoyaltyStatsPeriod(rawFrom, rawTo string, now time.Time, loc *time.Location) (time.Time, time.Time, error) {
	today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
	to := today.AddDate(0, 0, 1)
	from := today.AddDate(0, 0, -89)
	if strings.TrimSpace(rawTo) != "" {
		d, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(rawTo), loc)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%w: to must be YYYY-MM-DD", models.ErrInvalidRequestBody)
		}
		to = d.AddDate(0, 0, 1)
	}
	if strings.TrimSpace(rawFrom) != "" {
		d, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(rawFrom), loc)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%w: from must be YYYY-MM-DD", models.ErrInvalidRequestBody)
		}
		from = d
	}
	if !from.Before(to) || to.Sub(from) > maxLoyaltyStatsDays*24*time.Hour+time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: period must be between 1 and %d days", models.ErrInvalidRequestBody, maxLoyaltyStatsDays)
	}
	return from, to, nil
}

// GetLoyaltyStats : statistiques de la fidélité de l'établissement connecté.
func (s *CustomersService) GetLoyaltyStats(ctx context.Context, rawFrom, rawTo string) (*LoyaltyStats, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		loc = time.UTC
	}
	now := time.Now()
	from, to, err := parseLoyaltyStatsPeriod(rawFrom, rawTo, now, loc)
	if err != nil {
		return nil, err
	}
	return s.customerRepo.GetLoyaltyStats(ctx, user.MerchantID, from, to, now)
}

// GetLoyaltyStats : GET /customers/loyalty-stats?from=AAAA-MM-JJ&to=AAAA-MM-JJ
// (back-office, Clients › Fidélité).
func (h *CustomersHandler) GetLoyaltyStats(w http.ResponseWriter, r *http.Request) {
	const fn = "get_loyalty_stats"
	stats, err := h.svc.GetLoyaltyStats(r.Context(), r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		if errors.Is(err, models.ErrInvalidRequestBody) {
			models.SendJSON(w, http.StatusBadRequest, "customers", fn, map[string]string{"error": "invalid_request", "message": err.Error()})
			return
		}
		models.SendErrorJSON(w, "customers", fn, err)
		return
	}
	models.SendJSON(w, http.StatusOK, "customers", fn, stats)
}
