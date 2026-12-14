package locations

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/modules/bookingcore/tables"
	"welloresto-api/internal/safego"
	"welloresto-api/internal/utils/dbutils"
)

// Combinaisons de tables (lot E, docs/reservation-tables.md §4) : tables qu'on
// peut rapprocher pour un grand groupe. Calculées d'après le plan publié
// (source auto), corrigeables par le restaurateur (désactiver, changer les
// places) ou créées à la main (source manual).

// TableCombination : une combinaison telle que renvoyée par l'API.
type TableCombination struct {
	ID              int64    `json:"id"`
	FloorID         string   `json:"floor_id"`
	LocationIDs     []string `json:"location_ids"`
	Seats           int      `json:"seats"`
	SeatsOverridden bool     `json:"seats_overridden"`
	Source          string   `json:"source"`
	Enabled         bool     `json:"enabled"`
}

type CombinationsResponse struct {
	Combinations []TableCombination `json:"combinations"`
	// TooManyTables : une salle dépasse tables.MaxTablesPerFloor, ses
	// combinaisons ne sont pas calculées (seulement au recalcul à la demande).
	TooManyTables bool `json:"too_many_tables,omitempty"`
}

type CreateCombinationRequest struct {
	LocationIDs []string `json:"location_ids"`
	Seats       *int     `json:"seats"`
}

type UpdateCombinationRequest struct {
	Enabled *bool `json:"enabled"`
	Seats   *int  `json:"seats"`
}

// CombinationError : refus présenté tel quel au back-office (Message).
type CombinationError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *CombinationError) Error() string { return e.Code }

var (
	errCombinationsUnavailable = &CombinationError{http.StatusServiceUnavailable, "combinations_unavailable",
		"Les combinaisons de tables ne sont pas encore disponibles."}
	errInvalidCombination = &CombinationError{http.StatusUnprocessableEntity, "invalid_combination",
		"Choisissez 2 ou 3 tables de la même salle."}
	errInvalidCombinationSeats = &CombinationError{http.StatusUnprocessableEntity, "invalid_combination_seats",
		"Indiquez un nombre de places entre 1 et 999."}
	errCombinationExists = &CombinationError{http.StatusConflict, "combination_exists",
		"Ces tables sont déjà combinées."}
	errCombinationNotFound = &CombinationError{http.StatusNotFound, "combination_not_found",
		"Cette combinaison n'existe plus."}
	errCombinationAuto = &CombinationError{http.StatusConflict, "combination_auto",
		"Cette combinaison est proposée d'après le plan de salle : désactivez-la plutôt que de la supprimer."}
	errCombinationsFailed = &CombinationError{http.StatusInternalServerError, "combinations_failed",
		"Le calcul des combinaisons n'a pas abouti. Réessayez dans un instant."}
)

const (
	maxCombinationSeats = 999
	// computeTimeout borne le calcul pur (§4.2) ; dbTimeout le recalcul
	// complet lancé après une publication.
	computeTimeout = 2 * time.Second
	dbTimeout      = 20 * time.Second
)

// unavailable traduit une table ou colonne absente (migration 242 pas encore
// appliquée) en refus lisible.
func unavailable(err error) error {
	if dbx.IsMissingSchema(err) {
		return errCombinationsUnavailable
	}
	return err
}

// recomputeCombinations relit le plan, calcule et réconcilie, sous le verrou
// de l'établissement. Échec ou délai dépassé : combinaisons inchangées.
func (s *LocationsService) recomputeCombinations(ctx context.Context, merchantID string) (tooMany bool, err error) {
	err = dbutils.RunInTxLocked(ctx, s.locationsRepo.db, combinationsLockKey(merchantID), func(txCtx context.Context) error {
		list, obstacles, err := s.locationsRepo.loadPlanGeometry(txCtx, merchantID)
		if err != nil {
			return err
		}
		computeCtx, cancel := context.WithTimeout(txCtx, computeTimeout)
		res, err := tables.ComputeCombinations(computeCtx, list, obstacles)
		cancel()
		if err != nil {
			return err
		}
		tooMany = res.TooManyTables
		active, err := s.locationsRepo.activePlanTables(txCtx, merchantID)
		if err != nil {
			return err
		}
		return s.locationsRepo.reconcileCombinations(txCtx, merchantID, res.Combinations, active)
	})
	return tooMany, err
}

// recomputeAfterPublish lance le recalcul hors de la requête de publication,
// qui n'est jamais bloquée ni annulée par lui.
func (s *LocationsService) recomputeAfterPublish(ctx context.Context, merchantID string) {
	safego.GoCtx(ctx, "tables.recompute_combinations", func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
		defer cancel()
		if _, err := s.recomputeCombinations(bg, merchantID); err != nil {
			if dbx.IsMissingSchema(err) {
				return // migration 242 pas encore appliquée : rien à faire
			}
			reportCombinationsFailure(bg, merchantID, "publish", err)
		}
	})
}

func reportCombinationsFailure(ctx context.Context, merchantID, trigger string, err error) {
	logger.FromContext(ctx).Error("table combinations recompute failed",
		zap.String("merchant_id", merchantID), zap.String("trigger", trigger), zap.Error(err))
	diagnostics.Record(ctx, diagnostics.Event{
		Kind:       "table_combinations_failed",
		Severity:   diagnostics.SeverityError,
		MerchantID: merchantID,
		Data:       map[string]any{"trigger": trigger, "error": err.Error()},
	})
}

func (s *LocationsService) ListCombinations(ctx context.Context) (*CombinationsResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.locationsRepo.ListCombinations(ctx, user.MerchantID)
	if err != nil {
		return nil, unavailable(err)
	}
	return &CombinationsResponse{Combinations: list}, nil
}

// RecomputeCombinations : « Recalculer », synchrone.
func (s *LocationsService) RecomputeCombinations(ctx context.Context) (*CombinationsResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	tooMany, err := s.recomputeCombinations(ctx, user.MerchantID)
	if err != nil {
		if dbx.IsMissingSchema(err) {
			return nil, errCombinationsUnavailable
		}
		if errors.Is(err, context.DeadlineExceeded) {
			reportCombinationsFailure(ctx, user.MerchantID, "recompute", err)
			return nil, errCombinationsFailed
		}
		return nil, err
	}
	list, err := s.locationsRepo.ListCombinations(ctx, user.MerchantID)
	if err != nil {
		return nil, unavailable(err)
	}
	return &CombinationsResponse{Combinations: list, TooManyTables: tooMany}, nil
}

// normalizeLocationIDs : 2 ou 3 identifiants numériques distincts, triés
// comme des nombres.
func normalizeLocationIDs(raw []string) ([]string, bool) {
	if len(raw) < 2 || len(raw) > 3 {
		return nil, false
	}
	nums := make([]int64, 0, len(raw))
	seen := map[int64]bool{}
	for _, id := range raw {
		n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 32)
		if err != nil || n <= 0 || seen[n] {
			return nil, false
		}
		seen[n] = true
		nums = append(nums, n)
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	out := make([]string, len(nums))
	for i, n := range nums {
		out[i] = strconv.FormatInt(n, 10)
	}
	return out, true
}

func validSeats(seats *int) bool {
	return seats == nil || (*seats >= 1 && *seats <= maxCombinationSeats)
}

func (s *LocationsService) CreateCombination(ctx context.Context, req CreateCombinationRequest) (*TableCombination, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	ids, ok := normalizeLocationIDs(req.LocationIDs)
	if !ok {
		return nil, errInvalidCombination
	}
	if !validSeats(req.Seats) {
		return nil, errInvalidCombinationSeats
	}

	var created *TableCombination
	err = dbutils.RunInTxLocked(ctx, s.locationsRepo.db, combinationsLockKey(user.MerchantID), func(txCtx context.Context) error {
		active, err := s.locationsRepo.activePlanTables(txCtx, user.MerchantID)
		if err != nil {
			return err
		}
		floor, sum, ok := combinationOnPlan(ids, active)
		if !ok {
			return errInvalidCombination
		}
		seats, overridden := sum, false
		if req.Seats != nil && *req.Seats != sum {
			seats, overridden = *req.Seats, true
		}
		id, err := s.locationsRepo.insertCombination(txCtx, user.MerchantID, floor, ids, seats, overridden, "manual")
		if err != nil {
			return err
		}
		if id == 0 {
			return errCombinationExists
		}
		created, err = s.locationsRepo.GetCombination(txCtx, user.MerchantID, id)
		return err
	})
	if err != nil {
		return nil, unavailable(err)
	}
	return created, nil
}

func (s *LocationsService) UpdateCombination(ctx context.Context, id int64, req UpdateCombinationRequest) (*TableCombination, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if !validSeats(req.Seats) {
		return nil, errInvalidCombinationSeats
	}
	current, err := s.locationsRepo.GetCombination(ctx, user.MerchantID, id)
	if err != nil {
		return nil, unavailable(err)
	}
	if current == nil {
		return nil, errCombinationNotFound
	}
	if req.Enabled == nil && req.Seats == nil {
		return current, nil
	}
	if err := s.locationsRepo.UpdateCombination(ctx, user.MerchantID, id, req.Enabled, req.Seats); err != nil {
		return nil, unavailable(err)
	}
	updated, err := s.locationsRepo.GetCombination(ctx, user.MerchantID, id)
	if err != nil {
		return nil, unavailable(err)
	}
	if updated == nil {
		return nil, errCombinationNotFound
	}
	return updated, nil
}

// DeleteCombination : seulement une combinaison créée à la main ; une
// combinaison calculée reviendrait à la publication suivante, on la désactive.
func (s *LocationsService) DeleteCombination(ctx context.Context, id int64) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return err
	}
	current, err := s.locationsRepo.GetCombination(ctx, user.MerchantID, id)
	if err != nil {
		return unavailable(err)
	}
	if current == nil {
		return errCombinationNotFound
	}
	if current.Source != "manual" {
		return errCombinationAuto
	}
	return unavailable(s.locationsRepo.DeleteCombination(ctx, user.MerchantID, id))
}
