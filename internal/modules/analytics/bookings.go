package analytics

// Onglet Réservation de la page Analyse (lot F, docs/reservation-widget.md
// §7.3) : réservations des établissements sélectionnés, entonnoir du widget
// et du site de réservation (mesure d'audience anonyme, rsv_events) et
// origine des réservations en ligne (rsv_booking_attributions).
//
// Deux dates, choisies pour ce que chaque bloc veut dire :
//   - totaux, statuts, canaux, série quotidienne, par établissement : date du
//     repas (bookings.booking_date_from) — « les réservations de la période » ;
//   - entonnoir, sources, sites : date de la demande (created_at) — ce que la
//     période a apporté.
// Sans la migration 244, la partie audience reste vide, sans erreur.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
)

type BookingAnalyticsRequest struct {
	DateFrom    string   `json:"date_from"`
	DateTo      string   `json:"date_to"`
	MerchantIDs []string `json:"merchant_ids,omitempty"`
}

type BookingTotals struct {
	// Bookings : réservations dont le repas tombe dans la période (hors
	// réservations qui attendent encore la carte de leur client).
	Bookings int64 `json:"bookings"`
	// Covers : couverts des réservations ni annulées ni refusées.
	Covers int64 `json:"covers"`
	// PastBookings : réservations passées qui devaient venir (confirmée,
	// installée, terminée, absente) — base du taux d'absence.
	PastBookings      int64   `json:"past_bookings"`
	NoShows           int64   `json:"no_shows"`
	NoShowRate        float64 `json:"no_show_rate"`
	Cancellations     int64   `json:"cancellations"`
	LateCancellations int64   `json:"late_cancellations"`
	// GuaranteeChargedCents : frais prélevés par les empreintes, remboursements
	// déduits (lot D).
	GuaranteeChargedCents int64 `json:"guarantee_charged_cents"`
}

// BookingFunnel : visites ayant atteint chaque étape, par canal ; Bookings =
// réservations en ligne créées dans la période sur ce canal.
type BookingFunnel struct {
	Channel        string `json:"channel"`
	WidgetLoads    int64  `json:"widget_loads"`
	WidgetOpens    int64  `json:"widget_opens"`
	FormViews      int64  `json:"form_views"`
	SlotsViews     int64  `json:"slots_views"`
	SlotSelected   int64  `json:"slot_selected"`
	DetailsViews   int64  `json:"details_views"`
	GuaranteeViews int64  `json:"guarantee_views"`
	Bookings       int64  `json:"bookings"`
}

// BookingCountRow : réservations et couverts par clé (canal, source, site,
// statut).
type BookingCountRow struct {
	Key      string `json:"key"`
	Bookings int64  `json:"bookings"`
	Covers   int64  `json:"covers"`
}

type BookingDay struct {
	Date     string `json:"date"`
	Bookings int64  `json:"bookings"`
	Covers   int64  `json:"covers"`
}

type BookingMerchantRow struct {
	MerchantID     string `json:"merchant_id"`
	Bookings       int64  `json:"bookings"`
	Covers         int64  `json:"covers"`
	NoShows        int64  `json:"no_shows"`
	WidgetBookings int64  `json:"widget_bookings"`
}

type BookingAnalyticsResponse struct {
	Scope RevenueScope `json:"scope"`
	// AudienceSince : premier événement d'audience du périmètre (YYYY-MM-DD),
	// nil si aucun.
	AudienceSince *string              `json:"audience_since"`
	Totals        BookingTotals        `json:"totals"`
	Funnel        []BookingFunnel      `json:"funnel"`
	Channels      []BookingCountRow    `json:"channels"`
	Sources       []BookingCountRow    `json:"sources"`
	Hosts         []BookingCountRow    `json:"hosts"`
	Statuses      []BookingCountRow    `json:"statuses"`
	Daily         []BookingDay         `json:"daily"`
	ByMerchant    []BookingMerchantRow `json:"by_merchant"`
}

// --- Handler ---

// GetBookings POST /analytics/bookings.
func (h *Handler) GetBookings(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(helpers.ExtractToken(r)) == "" {
		models.SendJSON(w, http.StatusUnauthorized, "analytics", "get_bookings", map[string]string{"error": "missing_token"})
		return
	}
	var req BookingAnalyticsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "analytics", "get_bookings", map[string]string{"error": "invalid_request"})
		return
	}
	resp, err := h.service.GetBookings(r.Context(), req)
	if err != nil {
		writeError(w, "get_bookings", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "analytics", "get_bookings", resp)
}

// --- Service ---

func (s *Service) GetBookings(ctx context.Context, req BookingAnalyticsRequest) (*BookingAnalyticsResponse, error) {
	scope, err := s.resolveChannelScope(ctx, req.MerchantIDs, req.DateFrom, req.DateTo)
	if err != nil {
		return nil, err
	}
	data, err := s.repo.GetBookingStats(ctx, scope.MerchantIDs, scope.StartUTC, scope.EndUTC, scope.TZ, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	resp := &BookingAnalyticsResponse{
		Scope:         RevenueScope{MerchantIDs: scope.MerchantIDs},
		AudienceSince: data.AudienceSince,
		Totals:        data.Totals,
		Funnel:        data.Funnel,
		Channels:      data.Channels,
		Sources:       data.Sources,
		Hosts:         data.Hosts,
		Statuses:      data.Statuses,
	}
	if resp.Totals.PastBookings > 0 {
		resp.Totals.NoShowRate = float64(resp.Totals.NoShows) / float64(resp.Totals.PastBookings)
	}

	byMerchant := map[string]BookingMerchantRow{}
	for _, row := range data.ByMerchant {
		byMerchant[row.MerchantID] = row
	}
	for _, id := range scope.MerchantIDs {
		row, ok := byMerchant[id]
		if !ok {
			row = BookingMerchantRow{MerchantID: id}
		}
		resp.ByMerchant = append(resp.ByMerchant, row)
	}

	days := map[string]BookingDay{}
	for _, d := range data.Daily {
		days[d.Date] = d
	}
	scope.eachDay(func(key string) {
		day, ok := days[key]
		if !ok {
			day = BookingDay{Date: key}
		}
		resp.Daily = append(resp.Daily, day)
	})
	return resp, nil
}

// --- Repository ---

type bookingStats struct {
	AudienceSince *string
	Totals        BookingTotals
	Funnel        []BookingFunnel
	Channels      []BookingCountRow
	Sources       []BookingCountRow
	Hosts         []BookingCountRow
	Statuses      []BookingCountRow
	Daily         []BookingDay
	ByMerchant    []BookingMerchantRow
}

// bookingFunnelChannels : ordre d'affichage de l'entonnoir.
var bookingFunnelChannels = []string{"widget", "web"}

func (r *Repository) GetBookingStats(ctx context.Context, merchantIDs []string, startUTC, endUTC time.Time, tz *time.Location, now time.Time) (*bookingStats, error) {
	out := &bookingStats{
		Funnel:   []BookingFunnel{},
		Channels: []BookingCountRow{},
		Sources:  []BookingCountRow{},
		Hosts:    []BookingCountRow{},
		Statuses: []BookingCountRow{},
	}
	status := bookingcore.NormalizedStatusSQL("b.status")
	// Réservations du périmètre, par date du repas ; une réservation qui
	// attend la carte de son client n'est pas encore une réservation.
	bookingsWhere := `b.merchant_id = ANY(?) AND b.booking_date_from >= ? AND b.booking_date_from < ?
		AND b.status <> '` + bookingcore.StatusAwaitingGuarantee + `'`
	bookingsArgs := []interface{}{merchantIDs, startUTC, endUTC}
	honoured := `(` + status + `) NOT IN ('cancelled', 'denied')`
	tzName := tz.String()

	err := r.runTx(ctx, func(ctx context.Context, db *dbx.DB) error {
		// Totaux.
		if err := db.QueryRowContext(ctx, `
			SELECT COUNT(*),
			       COALESCE(SUM(b.party_size) FILTER (WHERE `+honoured+`), 0),
			       COUNT(*) FILTER (WHERE b.booking_date_from < ? AND (`+status+`) IN ('confirmed', 'seated', 'completed', 'no_show')),
			       COUNT(*) FILTER (WHERE (`+status+`) = 'no_show'),
			       COUNT(*) FILTER (WHERE (`+status+`) = 'cancelled'),
			       COUNT(*) FILTER (WHERE (`+status+`) = 'cancelled' AND b.late_cancellation)
			FROM bookings b
			WHERE `+bookingsWhere, append([]interface{}{now}, bookingsArgs...)...).Scan(
			&out.Totals.Bookings, &out.Totals.Covers, &out.Totals.PastBookings,
			&out.Totals.NoShows, &out.Totals.Cancellations, &out.Totals.LateCancellations,
		); err != nil {
			return fmt.Errorf("bookings totals: %w", err)
		}

		// Frais prélevés par les empreintes, remboursements déduits.
		if err := db.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(g.charged_amount_cents - g.refunded_amount_cents), 0)
			FROM booking_guarantees g
			INNER JOIN bookings b ON b.booking_id = g.booking_id
			WHERE g.charged_amount_cents IS NOT NULL AND `+bookingsWhere, bookingsArgs...).Scan(&out.Totals.GuaranteeChargedCents); err != nil {
			return fmt.Errorf("bookings guarantee charged: %w", err)
		}

		countRows := func(label, keyExpr, from, where string, args []interface{}) ([]BookingCountRow, error) {
			rows := []BookingCountRow{}
			err := scanQueryRows(ctx, db, `
				SELECT `+keyExpr+` AS k, COUNT(*), COALESCE(SUM(b.party_size) FILTER (WHERE `+honoured+`), 0)
				FROM `+from+`
				WHERE `+where+`
				GROUP BY k`, args, func(sc interface{ Scan(...interface{}) error }) error {
				var row BookingCountRow
				if err := sc.Scan(&row.Key, &row.Bookings, &row.Covers); err != nil {
					return err
				}
				rows = append(rows, row)
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", label, err)
			}
			sort.Slice(rows, func(i, j int) bool {
				if rows[i].Bookings != rows[j].Bookings {
					return rows[i].Bookings > rows[j].Bookings
				}
				return rows[i].Key < rows[j].Key
			})
			return rows, nil
		}

		var err error
		if out.Statuses, err = countRows("bookings statuses", status, "bookings b", bookingsWhere, bookingsArgs); err != nil {
			return err
		}
		if out.Channels, err = countRows("bookings channels", `COALESCE(NULLIF(b.source, ''), 'staff')`, "bookings b", bookingsWhere, bookingsArgs); err != nil {
			return err
		}

		// Par établissement.
		if err := scanQueryRows(ctx, db, `
			SELECT b.merchant_id, COUNT(*),
			       COALESCE(SUM(b.party_size) FILTER (WHERE `+honoured+`), 0),
			       COUNT(*) FILTER (WHERE (`+status+`) = 'no_show'),
			       COUNT(*) FILTER (WHERE b.source = 'widget')
			FROM bookings b
			WHERE `+bookingsWhere+`
			GROUP BY b.merchant_id`, bookingsArgs, func(sc interface{ Scan(...interface{}) error }) error {
			var row BookingMerchantRow
			if err := sc.Scan(&row.MerchantID, &row.Bookings, &row.Covers, &row.NoShows, &row.WidgetBookings); err != nil {
				return err
			}
			out.ByMerchant = append(out.ByMerchant, row)
			return nil
		}); err != nil {
			return fmt.Errorf("bookings by merchant: %w", err)
		}

		// Série quotidienne (jour local du repas).
		if err := scanQueryRows(ctx, db, `
			SELECT to_char(b.booking_date_from AT TIME ZONE ?, 'YYYY-MM-DD') AS day, COUNT(*),
			       COALESCE(SUM(b.party_size) FILTER (WHERE `+honoured+`), 0)
			FROM bookings b
			WHERE `+bookingsWhere+`
			GROUP BY day`, append([]interface{}{tzName}, bookingsArgs...), func(sc interface{ Scan(...interface{}) error }) error {
			var d BookingDay
			if err := sc.Scan(&d.Date, &d.Bookings, &d.Covers); err != nil {
				return err
			}
			out.Daily = append(out.Daily, d)
			return nil
		}); err != nil {
			return fmt.Errorf("bookings daily: %w", err)
		}

		// Audience et origine (migration 244).
		var hasAudience bool
		if err := db.QueryRowContext(ctx, `
			SELECT to_regclass('rsv_events') IS NOT NULL AND to_regclass('rsv_booking_attributions') IS NOT NULL`).Scan(&hasAudience); err != nil {
			return fmt.Errorf("audience tables: %w", err)
		}
		if !hasAudience {
			return nil
		}

		attrFrom := `rsv_booking_attributions a INNER JOIN bookings b ON b.booking_id = a.booking_id`
		attrWhere := `a.merchant_id = ANY(?) AND a.created_at >= ? AND a.created_at < ?`
		attrArgs := []interface{}{merchantIDs, startUTC, endUTC}
		if out.Sources, err = countRows("bookings sources", `COALESCE(a.source, 'direct')`, attrFrom, attrWhere, attrArgs); err != nil {
			return err
		}
		if out.Hosts, err = countRows("bookings hosts", `COALESCE(a.host, 'unknown')`, attrFrom, attrWhere+` AND a.channel = 'widget'`, attrArgs); err != nil {
			return err
		}

		funnel := map[string]*BookingFunnel{}
		for _, ch := range bookingFunnelChannels {
			funnel[ch] = &BookingFunnel{Channel: ch}
		}
		if err := scanQueryRows(ctx, db, `
			SELECT e.channel,
			       COUNT(DISTINCT e.visit_id) FILTER (WHERE e.event_type = 'widget_load'),
			       COUNT(DISTINCT e.visit_id) FILTER (WHERE e.event_type = 'widget_open'),
			       COUNT(DISTINCT e.visit_id) FILTER (WHERE e.event_type = 'form_view'),
			       COUNT(DISTINCT e.visit_id) FILTER (WHERE e.event_type = 'slots_view'),
			       COUNT(DISTINCT e.visit_id) FILTER (WHERE e.event_type = 'slot_selected'),
			       COUNT(DISTINCT e.visit_id) FILTER (WHERE e.event_type = 'details_view'),
			       COUNT(DISTINCT e.visit_id) FILTER (WHERE e.event_type = 'guarantee_view')
			FROM rsv_events e
			WHERE e.merchant_id = ANY(?) AND e.created_at >= ? AND e.created_at < ? AND e.visit_id IS NOT NULL
			GROUP BY e.channel`, attrArgs, func(sc interface{ Scan(...interface{}) error }) error {
			var f BookingFunnel
			if err := sc.Scan(&f.Channel, &f.WidgetLoads, &f.WidgetOpens, &f.FormViews, &f.SlotsViews,
				&f.SlotSelected, &f.DetailsViews, &f.GuaranteeViews); err != nil {
				return err
			}
			if row, ok := funnel[f.Channel]; ok {
				f.Bookings = row.Bookings
				*row = f
			}
			return nil
		}); err != nil {
			return fmt.Errorf("bookings funnel: %w", err)
		}
		if err := scanQueryRows(ctx, db, `
			SELECT a.channel, COUNT(*)
			FROM rsv_booking_attributions a
			WHERE `+attrWhere+`
			GROUP BY a.channel`, attrArgs, func(sc interface{ Scan(...interface{}) error }) error {
			var channel string
			var n int64
			if err := sc.Scan(&channel, &n); err != nil {
				return err
			}
			if row, ok := funnel[channel]; ok {
				row.Bookings = n
			}
			return nil
		}); err != nil {
			return fmt.Errorf("bookings funnel bookings: %w", err)
		}
		for _, ch := range bookingFunnelChannels {
			out.Funnel = append(out.Funnel, *funnel[ch])
		}

		var since *time.Time
		if err := db.QueryRowContext(ctx, `
			SELECT MIN(e.created_at) FROM rsv_events e WHERE e.merchant_id = ANY(?)`, merchantIDs).Scan(&since); err != nil {
			return fmt.Errorf("bookings audience since: %w", err)
		}
		if since != nil {
			d := since.In(tz).Format("2006-01-02")
			out.AudienceSince = &d
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
