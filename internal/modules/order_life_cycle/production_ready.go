package order_life_cycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/logger"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"

	"go.uber.org/zap"
)

// Heure cuisine manuelle (docs/order-lifecycle.md, « Heure cuisine
// manuelle ») : depuis la page production, le personnel change la deadline
// cuisine (production_ready_at) d'une commande, toutes plateformes comprises.
//
//   - Plus tôt que l'heure calculée : la livraison ne bouge pas, on produit
//     juste en avance (regrouper des commandes proches).
//     orders.production_ready_manual dit que la valeur en base est ce choix et
//     non le calcul automatique (resolveProductionReadyAt).
//   - Plus tard : la commande sera prête plus tard, l'heure promise
//     (estimated_ready, delivery_arrival_at) recule donc du même écart et la
//     cuisine reste en calcul automatique. Uber Eats est prévenu
//     (update-ready-time) ; Deliveroo n'offre aucune route pour ça à une
//     intégration POS, son livreur garde l'heure d'origine.

// platingBuffer : durée tampon, en dur et identique pour toutes les commandes
// programmées, entre la fin de cuisson (production_ready_at) et l'heure
// promise (estimated_ready) : mise en assiette, packaging emporter,
// préparation de la livraison. Quatre minutes : la livraison (sac scellé,
// remise au livreur) fixe le minimum, la minute en trop sur place est
// négligeable. Ne s'applique pas aux commandes « dès que possible »
// (resolveProductionReadyAt).
const platingBuffer = 4 * time.Minute

// maxProductionReadyShift borne l'écart possible avec l'heure calculée, dans
// les deux sens. Bien au-delà de tout usage réel : sert surtout à refuser une
// heure tombée sur le mauvais jour (passage de minuit mal géré par un client :
// 23h45 envoyé pour le lendemain au lieu de la veille, soit ~24 h d'écart).
const maxProductionReadyShift = 12 * time.Hour

// platformNotifyTimeout borne l'appel à la plateforme pendant que la caisse
// attend la réponse (elle abandonne à 10 s).
const platformNotifyTimeout = 5 * time.Second

// ErrProductionReadyOutOfRange : heure cuisine à plus de
// maxProductionReadyShift de l'heure calculée.
var ErrProductionReadyOutOfRange = fmt.Errorf("%w: heure cuisine hors bornes", models.ErrInvalidInput)

// validManualProductionReadyAt dit si manual peut remplacer l'heure calculée
// auto : strictement plus tôt, au plus maxProductionReadyShift avant. Une
// heure égale à l'heure calculée n'est pas un choix manuel (retour à l'auto).
func validManualProductionReadyAt(auto, manual time.Time) bool {
	return manual.Before(auto) && !manual.Before(auto.Add(-maxProductionReadyShift))
}

// validDelayedProductionReadyAt dit si wanted recule la commande : strictement
// plus tard que l'heure calculée auto, au plus maxProductionReadyShift après.
func validDelayedProductionReadyAt(auto, wanted time.Time) bool {
	return wanted.After(auto) && !wanted.After(auto.Add(maxProductionReadyShift))
}

// applyManualProductionReadyAt renvoie la deadline cuisine à enregistrer et
// si elle est manuelle : manual s'il est valide face à l'heure calculée auto
// (time.Time ou nil, comme resolveProductionReadyAt), sinon auto. Une heure
// manuelle devenue incohérente (heure de livraison avancée, trajet rallongé)
// retombe donc d'elle-même sur le calcul automatique.
func applyManualProductionReadyAt(auto interface{}, manual *time.Time) (interface{}, bool) {
	a, ok := auto.(time.Time)
	if !ok || manual == nil {
		return auto, false
	}
	m := manual.UTC()
	if !validManualProductionReadyAt(a, m) {
		return auto, false
	}
	return m, true
}

// parseProductionReadyOverride lit OrderRequest.ProductionReadyOverride :
// keep = champ absent (garder l'heure manuelle déjà en base), sinon manual
// est l'heure demandée (nil = retour au calcul automatique, chaîne vide ou
// illisible).
func parseProductionReadyOverride(ctx context.Context, value *string) (keep bool, manual *time.Time) {
	if value == nil {
		return true, nil
	}
	raw := strings.TrimSpace(*value)
	if raw == "" {
		return false, nil
	}
	t, ok := normalizeEstimatedReady(raw).(time.Time)
	if !ok {
		logger.FromContext(ctx).Warn("production_ready_override illisible, heure cuisine remise en automatique",
			zap.String("value", raw))
		return false, nil
	}
	return false, &t
}

// resolveRequestProductionReadyAt : deadline cuisine d'une création / mise à
// jour de commande, en tenant compte de l'heure manuelle demandée (ou déjà
// enregistrée si le payload ne la mentionne pas, existing). Les webhooks des
// plateformes n'envoient jamais l'override : l'heure choisie en production
// est donc gardée tant qu'elle reste cohérente.
func resolveRequestProductionReadyAt(ctx context.Context, req *models.RequestObject, auto interface{}, existing *time.Time) (interface{}, bool) {
	keep, manual := parseProductionReadyOverride(ctx, req.Order.ProductionReadyOverride)
	if keep {
		manual = existing
	}
	return applyManualProductionReadyAt(auto, manual)
}

// existingManualProductionReadyAt : heure cuisine manuelle enregistrée sur la
// commande, nil s'il n'y en a pas.
func (r *OrdersLifeCycleRepository) existingManualProductionReadyAt(ctx context.Context, orderID *string) (*time.Time, error) {
	if orderID == nil || *orderID == "" {
		return nil, nil
	}
	db := dbx.GetDB(ctx, r.database)
	var at sql.NullTime
	var manual bool
	err := db.QueryRowContext(ctx,
		`SELECT production_ready_at, production_ready_manual FROM orders WHERE order_id = ?`,
		*orderID,
	).Scan(&at, &manual)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !manual || !at.Valid {
		return nil, nil
	}
	t := at.Time.UTC()
	return &t, nil
}

// productionReadyInputs : ce qu'il faut pour recalculer la deadline cuisine
// d'une commande existante.
type productionReadyInputs struct {
	State             string
	Brand             string
	Scheduled         bool
	EstimatedReady    interface{} // time.Time ou nil, comme normalizeEstimatedReady
	TravelSeconds     *int
	DeliveryArrivalAt *time.Time
}

func (r *OrdersLifeCycleRepository) loadProductionReadyInputs(ctx context.Context, merchantID, orderID string) (*productionReadyInputs, error) {
	db := dbx.GetDB(ctx, r.database)
	var state, brand sql.NullString
	var scheduled sql.NullBool
	var estimatedReady, deliveryArrival sql.NullTime
	var travel sql.NullInt64
	err := db.QueryRowContext(ctx, `
		SELECT state, brand, scheduled, estimated_ready, delivery_travel_seconds, delivery_arrival_at
		FROM orders
		WHERE order_id = ? AND merchant_id = ?`,
		orderID, merchantID,
	).Scan(&state, &brand, &scheduled, &estimatedReady, &travel, &deliveryArrival)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	in := &productionReadyInputs{
		State:     state.String,
		Brand:     brand.String,
		Scheduled: scheduled.Bool,
	}
	if estimatedReady.Valid {
		in.EstimatedReady = estimatedReady.Time.UTC()
	}
	if travel.Valid {
		seconds := int(travel.Int64)
		in.TravelSeconds = &seconds
	}
	if deliveryArrival.Valid {
		t := deliveryArrival.Time.UTC()
		in.DeliveryArrivalAt = &t
	}
	return in, nil
}

func (r *OrdersLifeCycleRepository) updateProductionReadyAt(ctx context.Context, merchantID, orderID string, at interface{}, manual bool) error {
	db := dbx.GetDB(ctx, r.database)
	// last_update n'est pas touché : il date les changements de contenu (les
	// cartes de production en affichent l'ancienneté), pas un réglage d'heure.
	_, err := db.ExecContext(ctx, `
		UPDATE orders
		SET production_ready_at = ?, production_ready_manual = ?
		WHERE order_id = ? AND merchant_id = ?`,
		at, manual, orderID, merchantID,
	)
	return err
}

// delayOrderReady recule la commande : nouvelle heure promise, deadline
// cuisine recalculée (automatique) et arrivée livreur décalée d'autant.
func (r *OrdersLifeCycleRepository) delayOrderReady(ctx context.Context, merchantID, orderID string, estimatedReady time.Time, productionReadyAt interface{}, deliveryArrivalAt *time.Time) error {
	db := dbx.GetDB(ctx, r.database)
	var arrival interface{}
	if deliveryArrivalAt != nil {
		arrival = *deliveryArrivalAt
	}
	// last_update non touché, comme updateProductionReadyAt.
	_, err := db.ExecContext(ctx, `
		UPDATE orders
		SET estimated_ready = ?, production_ready_at = ?, production_ready_manual = FALSE,
		    delivery_arrival_at = ?
		WHERE order_id = ? AND merchant_id = ?`,
		estimatedReady, productionReadyAt, arrival, orderID, merchantID,
	)
	return err
}

// SetProductionReadyAtRequest : corps de PATCH
// /orders/{order_id}/production-ready-at. ProductionReadyAt en ISO 8601 ;
// null ou absent = retour au calcul automatique.
type SetProductionReadyAtRequest struct {
	ProductionReadyAt *string `json:"production_ready_at"`
}

// SetProductionReadyAtResult : PlatformNotified est faux quand la commande a
// été reculée mais que sa plateforme (Deliveroo toujours, Uber Eats en cas de
// refus) n'a pas pu en être informée — son livreur garde l'heure d'origine.
// Vrai dans tous les autres cas (rien à prévenir, ou plateforme prévenue).
type SetProductionReadyAtResult struct {
	PlatformNotified bool `json:"platform_notified"`
}

// SetProductionReadyAt change la deadline cuisine d'une commande ouverte :
// plus tôt sans toucher à la livraison, plus tard en reculant l'heure promise
// (voir l'en-tête du fichier).
func (s *OrdersLifeCycleService) SetProductionReadyAt(ctx context.Context, orderID string, req *SetProductionReadyAtRequest) (*SetProductionReadyAtResult, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if orderID == "" {
		return nil, models.ErrMissingResourceID
	}

	in, err := s.ordersLifeCycleRepo.loadProductionReadyInputs(ctx, user.MerchantID, orderID)
	if err != nil {
		return nil, err
	}
	if in.State != "OPEN" {
		return nil, models.ErrOrderClosed
	}

	result := &SetProductionReadyAtResult{PlatformNotified: true}
	auto := resolveProductionReadyAt(in.EstimatedReady, in.Scheduled, in.TravelSeconds)
	at, manual := auto, false
	if req != nil && req.ProductionReadyAt != nil && strings.TrimSpace(*req.ProductionReadyAt) != "" {
		wanted, ok := normalizeEstimatedReady(strings.TrimSpace(*req.ProductionReadyAt)).(time.Time)
		if !ok {
			return nil, fmt.Errorf("%w: production_ready_at illisible", models.ErrInvalidInput)
		}
		autoTime, hasAuto := auto.(time.Time)
		if !hasAuto {
			// Pas d'heure calculée (commande sans estimated_ready) : aucune
			// borne pour juger la valeur demandée.
			return nil, ErrProductionReadyOutOfRange
		}
		switch {
		case wanted.Equal(autoTime):
			// Même heure que le calcul : c'est un retour à l'automatique.
		case validManualProductionReadyAt(autoTime, wanted):
			at, manual = wanted, true
		case validDelayedProductionReadyAt(autoTime, wanted):
			// hasAuto garantit estimated_ready (resolveProductionReadyAt).
			if err := s.delayOrder(ctx, user.MerchantID, orderID, in, wanted.Sub(autoTime), result); err != nil {
				return nil, err
			}
			s.afterCoursesChanged(ctx, user.MerchantID, orderID)
			return result, nil
		default:
			return nil, ErrProductionReadyOutOfRange
		}
	}

	if err := s.ordersLifeCycleRepo.updateProductionReadyAt(ctx, user.MerchantID, orderID, at, manual); err != nil {
		return nil, err
	}
	// Même suite qu'un changement de suites : cache Redis purgé, caisses
	// prévenues (OrderUpdate) — elles rechargent la commande ; aucun ticket ne
	// part, l'impression ne compare que les produits.
	s.afterCoursesChanged(ctx, user.MerchantID, orderID)
	return result, nil
}

// delayOrder recule la commande de delay : heure promise, cuisine
// (recalculée, donc l'heure demandée) et arrivée livreur. La base est mise à
// jour même si la plateforme refuse : c'est la réalité de la cuisine, et la
// caisse avertit que le livreur garde l'heure d'origine.
func (s *OrdersLifeCycleService) delayOrder(ctx context.Context, merchantID, orderID string, in *productionReadyInputs, delay time.Duration, result *SetProductionReadyAtResult) error {
	estimatedReady := in.EstimatedReady.(time.Time).Add(delay)
	productionReadyAt := resolveProductionReadyAt(estimatedReady, in.Scheduled, in.TravelSeconds)
	var deliveryArrivalAt *time.Time
	if in.DeliveryArrivalAt != nil {
		t := in.DeliveryArrivalAt.Add(delay)
		deliveryArrivalAt = &t
	}

	if err := s.ordersLifeCycleRepo.delayOrderReady(ctx, merchantID, orderID, estimatedReady, productionReadyAt, deliveryArrivalAt); err != nil {
		return err
	}

	log := logger.FromContext(ctx)
	switch in.Brand {
	case models.BrandUberEats:
		// estimated_ready d'une commande Uber Eats est son heure de retrait
		// (UpdateOrderAccepted).
		result.PlatformNotified = false
		if s.uberSvc == nil {
			return nil
		}
		notifyCtx, cancel := context.WithTimeout(ctx, platformNotifyTimeout)
		defer cancel()
		if err := s.uberSvc.UpdateReadyTime(notifyCtx, orderID, estimatedReady); err != nil {
			log.Warn("uber eats update-ready-time refusé, commande reculée chez nous seulement",
				zap.String("order_id", orderID), zap.Error(err))
			return nil
		}
		result.PlatformNotified = true
	case models.BrandDeliveroo:
		// Pas de route pour reculer une commande Deliveroo (intégration POS).
		result.PlatformNotified = false
	}
	return nil
}
