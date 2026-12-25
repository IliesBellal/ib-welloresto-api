package bookings

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/bookingcore"
	"welloresto-api/internal/modules/bookingevents"
)

// Blocage ponctuel des réservations en ligne (docs/reservation-tables-v2.md
// §6) : « Complet », « Fermé » ou « Limiter à X couverts », pour une date ou
// une période, toute la journée ou une plage horaire. Le personnel n'est pas
// bloqué et les réservations existantes ne bougent pas.

// maxBlockCovers : au-delà, c'est une faute de frappe.
const maxBlockCovers = 10000

var (
	errBlockDates = &TableModeError{http.StatusBadRequest, "block_dates",
		"La date de fin doit suivre la date de début."}
	errBlockPast = &TableModeError{http.StatusBadRequest, "block_past",
		"Cette date est déjà passée."}
	errBlockTimes = &TableModeError{http.StatusBadRequest, "block_times",
		"L'heure de fin doit suivre l'heure de début."}
	errBlockCovers = &TableModeError{http.StatusBadRequest, "block_covers",
		"Indiquez un nombre de couverts. Pour n'en accepter aucun, choisissez « Complet »."}
	errBlockMigration = &TableModeError{http.StatusConflict, "blocks_migration_pending",
		"Ce réglage sera disponible après la prochaine mise à jour du serveur."}
)

// BookingBlock : un blocage. Dates locales (AAAA-MM-JJ), bornes comprises ;
// heures locales (HH:MM), fin non comprise, absentes = toute la journée.
type BookingBlock struct {
	ID            string    `json:"id"`
	StartsOn      string    `json:"starts_on"`
	EndsOn        string    `json:"ends_on"`
	TimeFrom      string    `json:"time_from,omitempty"`
	TimeTo        string    `json:"time_to,omitempty"`
	Kind          string    `json:"kind"`
	MaxCovers     int       `json:"max_covers,omitempty"`
	Source        string    `json:"source"`
	CreatedByName string    `json:"created_by_name,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// CreateBlockRequest : POST /bookings/blocks. EndsOn vide = un seul jour.
type CreateBlockRequest struct {
	StartsOn  string `json:"starts_on"`
	EndsOn    string `json:"ends_on"`
	TimeFrom  string `json:"time_from"`
	TimeTo    string `json:"time_to"`
	Kind      string `json:"kind"`
	MaxCovers int    `json:"max_covers"`
}

// normalizeBlock contrôle la demande et la ramène à un bookingcore.Block.
func normalizeBlock(req *CreateBlockRequest, today time.Time) (bookingcore.Block, error) {
	var b bookingcore.Block
	from, err := time.Parse(dateLayout, strings.TrimSpace(req.StartsOn))
	if err != nil {
		return b, errBlockDates
	}
	to := from
	if s := strings.TrimSpace(req.EndsOn); s != "" {
		if to, err = time.Parse(dateLayout, s); err != nil || to.Before(from) {
			return b, errBlockDates
		}
	}
	if to.Before(today) {
		return b, errBlockPast
	}
	b.From, b.To = from.Format(dateLayout), to.Format(dateLayout)

	timeFrom, timeTo := strings.TrimSpace(req.TimeFrom), strings.TrimSpace(req.TimeTo)
	if timeFrom != "" || timeTo != "" {
		start, errFrom := time.Parse("15:04", timeFrom)
		end, errTo := time.Parse("15:04", timeTo)
		if errFrom != nil || errTo != nil || !end.After(start) {
			return b, errBlockTimes
		}
		b.TimeFrom, b.TimeTo = start.Format("15:04"), end.Format("15:04")
	}

	b.Kind = strings.TrimSpace(req.Kind)
	switch b.Kind {
	case bookingcore.BlockFull, bookingcore.BlockClosed:
	case bookingcore.BlockLimit:
		if req.MaxCovers <= 0 || req.MaxCovers > maxBlockCovers {
			return b, errBlockCovers
		}
		b.MaxCovers = req.MaxCovers
	default:
		return b, models.ErrInvalidInput
	}
	return b, nil
}

// ListBlocks : blocages en cours ou à venir.
func (s *BookingsService) ListBlocks(ctx context.Context) ([]BookingBlock, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	today, _, err := s.merchantToday(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	return s.repo.listBlocks(ctx, user.MerchantID, today)
}

// CreateBlock pose un blocage, sous le verrou de capacité : une réservation
// en ligne simultanée passe avant, ou voit le blocage.
func (s *BookingsService) CreateBlock(ctx context.Context, req *CreateBlockRequest) (*BookingBlock, error) {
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
	b, err := normalizeBlock(req, today)
	if err != nil {
		return nil, err
	}
	var out *BookingBlock
	err = bookingcore.WithCapacityLock(ctx, s.db, user.MerchantID, func(txCtx context.Context) error {
		id, err := s.repo.insertBlock(txCtx, user.MerchantID, b, bookingevents.StaffSource(ctx), user.UserID)
		if err != nil {
			return err
		}
		out, err = s.repo.getBlock(txCtx, user.MerchantID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	return out, nil
}

// DeleteBlock rouvre (le blocage reste tracé : supprimé par, le).
func (s *BookingsService) DeleteBlock(ctx context.Context, blockID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(blockID), 10, 64)
	if err != nil {
		return models.ErrNotFound
	}
	if err := s.repo.deleteBlock(ctx, user.MerchantID, id, user.UserID); err != nil {
		return err
	}
	s.broadcastBookingsUpdated(user.MerchantID)
	return nil
}

// ---------------------------------------------------------------- base

const blockSelect = `SELECT c.id::text, to_char(c.starts_on, 'YYYY-MM-DD'), to_char(c.ends_on, 'YYYY-MM-DD'),
	COALESCE(to_char(c.time_from, 'HH24:MI'), ''), COALESCE(to_char(c.time_to, 'HH24:MI'), ''),
	c.kind, COALESCE(c.max_covers, 0), c.source,
	COALESCE(NULLIF(TRIM(CONCAT(u.first_name, ' ', u.last_name)), ''), u.name, ''), c.created_at
	FROM booking_blocks c
	LEFT JOIN users u ON u.user_id = c.created_by`

func scanBlock(row interface{ Scan(...any) error }) (*BookingBlock, error) {
	var b BookingBlock
	if err := row.Scan(&b.ID, &b.StartsOn, &b.EndsOn, &b.TimeFrom, &b.TimeTo, &b.Kind, &b.MaxCovers,
		&b.Source, &b.CreatedByName, &b.CreatedAt); err != nil {
		return nil, err
	}
	return &b, nil
}

func blockErr(err error) error {
	switch {
	case err == nil:
		return nil
	case dbx.IsMissingSchema(err):
		return errBlockMigration
	case err == sql.ErrNoRows:
		return models.ErrNotFound
	}
	return err
}

func (r *BookingsRepository) insertBlock(ctx context.Context, merchantID string, b bookingcore.Block, source, actor string) (int64, error) {
	var from, to, covers interface{}
	if b.TimeFrom != "" {
		from, to = b.TimeFrom, b.TimeTo
	}
	if b.Kind == bookingcore.BlockLimit {
		covers = b.MaxCovers
	}
	var id int64
	err := dbx.GetDB(ctx, r.database).QueryRowContext(ctx, `
		INSERT INTO booking_blocks (merchant_id, starts_on, ends_on, time_from, time_to, kind, max_covers, source, created_by)
		VALUES (?, CAST(? AS date), CAST(? AS date), CAST(? AS time), CAST(? AS time), ?, CAST(? AS integer), ?, ?)
		RETURNING id`,
		merchantID, b.From, b.To, from, to, b.Kind, covers, source, actor).Scan(&id)
	return id, blockErr(err)
}

func (r *BookingsRepository) getBlock(ctx context.Context, merchantID string, id int64) (*BookingBlock, error) {
	b, err := scanBlock(dbx.GetDB(ctx, r.database).QueryRowContext(ctx,
		blockSelect+` WHERE c.id = ? AND c.merchant_id = ? AND c.deleted_at IS NULL`, id, merchantID))
	return b, blockErr(err)
}

func (r *BookingsRepository) deleteBlock(ctx context.Context, merchantID string, id int64, actor string) error {
	res, err := dbx.GetDB(ctx, r.database).ExecContext(ctx, `
		UPDATE booking_blocks SET deleted_at = now(), deleted_by = ?
		WHERE id = ? AND merchant_id = ? AND deleted_at IS NULL`, actor, id, merchantID)
	if err != nil {
		return blockErr(err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return models.ErrNotFound
	}
	return nil
}

func (r *BookingsRepository) listBlocks(ctx context.Context, merchantID string, today time.Time) ([]BookingBlock, error) {
	out := []BookingBlock{}
	rows, err := dbx.GetDB(ctx, r.database).QueryContext(ctx, blockSelect+`
		WHERE c.merchant_id = ? AND c.deleted_at IS NULL AND c.ends_on >= CAST(? AS date)
		ORDER BY c.starts_on, c.time_from NULLS FIRST, c.id`, merchantID, today.Format(dateLayout))
	if dbx.IsMissingSchema(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		b, err := scanBlock(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- HTTP

// ListBlocks : GET /bookings/blocks.
func (h *BookingsHandler) ListBlocks(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.ListBlocks(r.Context())
	if err != nil {
		models.SendErrorJSON(w, "bookings", "list_blocks", err)
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "list_blocks", map[string]interface{}{"status": "1", "blocks": list})
}

// CreateBlock : POST /bookings/blocks.
func (h *BookingsHandler) CreateBlock(w http.ResponseWriter, r *http.Request) {
	var req CreateBlockRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		models.SendJSON(w, http.StatusBadRequest, "bookings", "create_block", map[string]string{"error": "invalid_request"})
		return
	}
	block, err := h.svc.CreateBlock(r.Context(), &req)
	if err != nil {
		if !sendTableModeError(w, "create_block", err) {
			models.SendErrorJSON(w, "bookings", "create_block", err)
		}
		return
	}
	models.SendJSON(w, http.StatusCreated, "bookings", "create_block", map[string]interface{}{"status": "1", "block": block})
}

// DeleteBlock : DELETE /bookings/blocks/{block_id} (réouverture).
func (h *BookingsHandler) DeleteBlock(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.DeleteBlock(r.Context(), chi.URLParam(r, "block_id")); err != nil {
		if !sendTableModeError(w, "delete_block", err) {
			models.SendErrorJSON(w, "bookings", "delete_block", err)
		}
		return
	}
	models.SendJSON(w, http.StatusOK, "bookings", "delete_block", map[string]string{"status": "1"})
}
