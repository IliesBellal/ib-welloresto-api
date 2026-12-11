package haccp

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"welloresto-api/internal/helpers"
	"welloresto-api/internal/infrastructure/r2"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/audit"
	"welloresto-api/internal/modules/notification"
	"welloresto-api/internal/utils/dbutils"
)

// realtimeBroadcaster diffuse un message WebSocket à tous les devices d'un
// merchant. Satisfait par *notification.NotificationService ; déclaré en
// interface pour garder le service testable sans hub réel — même patron que
// pos.realtimeBroadcaster et menu.realtimeBroadcaster.
type realtimeBroadcaster interface {
	BroadcastToMerchant(merchantID string, payload map[string]interface{}) bool
}

type Service struct {
	repo         *Repository
	auditService audit.AuditService
	db           *sql.DB
	r2Client     *r2.Client
	broadcaster  realtimeBroadcaster
}

// NewService construit le service. broadcaster peut être nil (la diffusion
// temps réel est alors simplement inactive) : elle est best-effort et ne doit
// jamais faire échouer une saisie qui vient d'aboutir.
func NewService(repo *Repository, auditService audit.AuditService, db *sql.DB, r2Client *r2.Client, broadcaster realtimeBroadcaster) *Service {
	return &Service{
		repo:         repo,
		auditService: auditService,
		db:           db,
		r2Client:     r2Client,
		broadcaster:  broadcaster,
	}
}

// broadcastHACCPUpdated diffuse l'événement `haccp_updated` après une saisie
// aboutie (température, nettoyage, traçabilité, réception). Notification sans
// état (décision D2 de docs/audits/2026-08-24-websocket-menu-haccp-status.md) :
// le client va rechercher l'état exact via GET /haccp/hub, jamais de donnée
// métier dans le payload. Best-effort et nil-safe.
func (s *Service) broadcastHACCPUpdated(merchantID string) {
	if s.broadcaster == nil {
		return
	}
	s.broadcaster.BroadcastToMerchant(merchantID, map[string]interface{}{
		"type":        notification.WSEventHACCPUpdated,
		"merchant_id": merchantID,
	})
}

func (s *Service) ListTemperatureZones(ctx context.Context) ([]Zone, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}
	return s.repo.ListTemperatureZones(ctx, user.MerchantID)
}

func (s *Service) ListCorrectiveActions(ctx context.Context) ([]CorrectiveAction, error) {
	_, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	return s.repo.ListCorrectiveActions(ctx)
}

func (s *Service) CreateTemperatureZone(ctx context.Context, req CreateZoneRequest) (*Zone, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if strings.TrimSpace(req.Name) == "" {
		return nil, models.ErrTemperatureZoneNameRequired
	}
	if req.TargetTempMin > req.TargetTempMax {
		return nil, models.ErrTemperatureZoneInvalidRange
	}

	return s.repo.CreateTemperatureZone(ctx, user.MerchantID, req)
}

func (s *Service) ReplaceTemperatureZone(ctx context.Context, zoneID string, req ReplaceZoneRequest) (*Zone, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if strings.TrimSpace(zoneID) == "" {
		return nil, models.ErrMissingResourceID
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, models.ErrTemperatureZoneNameRequired
	}
	if req.TargetTempMin > req.TargetTempMax {
		return nil, models.ErrTemperatureZoneInvalidRange
	}

	zone, err := s.repo.ReplaceTemperatureZone(ctx, user.MerchantID, zoneID, req)
	if err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	}
	return zone, err
}

func (s *Service) DeleteTemperatureZone(ctx context.Context, zoneID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return models.ErrUnauthorized
	}

	if strings.TrimSpace(zoneID) == "" {
		return models.ErrMissingResourceID
	}

	err = s.repo.SoftDeleteTemperatureZone(ctx, user.MerchantID, zoneID)
	if err == sql.ErrNoRows {
		return models.ErrNotFound
	}
	return err
}

func (s *Service) ListTemperatureReadings(ctx context.Context, dateValue, zoneID string) ([]Reading, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	normalizedDate, err := normalizeTemperatureReadingsDate(dateValue, time.Now().UTC(), user.TimeZone)
	if err != nil {
		return nil, models.ErrValidationError
	}

	return s.repo.ListTemperatureReadings(ctx, user.MerchantID, normalizedDate, zoneID)
}

func (s *Service) GetHub(ctx context.Context, dateValue string) (*HubResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	loc := time.UTC
	if user.TimeZone != "" {
		if l, loadErr := time.LoadLocation(user.TimeZone); loadErr == nil {
			loc = l
		}
	}

	now := time.Now().In(loc)
	responseDate := strings.TrimSpace(dateValue)
	if responseDate == "" {
		responseDate = now.Format("2006-01-02")
	}

	normalizedDate, err := normalizeTemperatureReadingsDate(responseDate, now.UTC(), user.TimeZone)
	if err != nil {
		return nil, models.ErrValidationError
	}

	startAt, err := time.Parse("2006-01-02 15:04:05", normalizedDate)
	if err != nil {
		return nil, err
	}
	endAt := startAt.Add(24 * time.Hour)

	lastTemperatureSession, err := s.repo.GetLatestTemperatureSessionSummary(ctx, user.MerchantID, startAt, endAt)
	if err != nil {
		return nil, err
	}

	queryDay := startAt.In(loc)
	queryDay = time.Date(queryDay.Year(), queryDay.Month(), queryDay.Day(), 0, 0, 0, 0, loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	temperatureDue := lastTemperatureSession == nil
	temperatureOverdue := false
	if temperatureDue {
		switch {
		case queryDay.Before(today):
			temperatureOverdue = true
		case queryDay.Equal(today):
			temperatureOverdueThreshold := time.Date(today.Year(), today.Month(), today.Day(), 14, 0, 0, 0, loc)
			temperatureOverdue = now.After(temperatureOverdueThreshold)
		}
	}

	refNowUTC := now.UTC()
	if !queryDay.Equal(today) {
		refNowUTC = queryDay.Add(12 * time.Hour).UTC()
	}

	surfaces, err := s.repo.ListCleaningSurfaces(ctx, user.MerchantID, "")
	if err != nil {
		return nil, err
	}

	cleaningDueCount := 0
	cleaningOverdueCount := 0
	for i := range surfaces {
		dueToday, overdue := computeCleaningComputed(refNowUTC, surfaces[i].Computed.LastExecutionAt, surfaces[i].FrequencyUnit, surfaces[i].FrequencyCount)
		if dueToday || overdue {
			cleaningDueCount++
		}
		if overdue {
			cleaningOverdueCount++
		}
	}

	completedSurfaceIDs, err := s.repo.ListCompletedCleaningSurfaceIDs(ctx, user.MerchantID, startAt, endAt)
	if err != nil {
		return nil, err
	}

	cleaningCompletedCount := len(completedSurfaceIDs)
	cleaningTotalCount := cleaningDueCount + cleaningCompletedCount

	hasTraceabilityRecords, err := s.repo.HasTraceabilityRecords(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}

	// Compteurs du jour pour l'indicateur du header POS (température +
	// traçabilité) — la même fenêtre [startAt, endAt) que le reste de GetHub.
	temperatureReadingsCount, err := s.repo.CountTemperatureReadingsInRange(ctx, user.MerchantID, startAt, endAt)
	if err != nil {
		return nil, err
	}
	traceabilityCount, err := s.repo.CountTraceabilityRecordsInRange(ctx, user.MerchantID, startAt, endAt)
	if err != nil {
		return nil, err
	}

	globalStatus := "ok"
	if temperatureOverdue || cleaningOverdueCount > 0 {
		globalStatus = "warning"
	}

	return &HubResponse{
		Date:        responseDate,
		GeneratedAt: time.Now().UTC(),
		Hub: HubData{
			GlobalStatus: globalStatus,
			Temperatures: HubTemperatures{
				Enabled:        true,
				LastSession:    lastTemperatureSession,
				Due:            temperatureDue,
				Overdue:        temperatureOverdue,
				CompletedCount: temperatureReadingsCount,
			},
			Cleaning: HubCleaning{
				Enabled:        true,
				CompletedCount: cleaningCompletedCount,
				DueCount:       cleaningDueCount,
				TotalCount:     cleaningTotalCount,
				OverdueCount:   cleaningOverdueCount,
			},
			Reception: HubPlaceholder{Enabled: false},
			IngredientsLabeling: HubIngredientsLabeling{
				Enabled:        hasTraceabilityRecords,
				CompletedCount: traceabilityCount,
			},
		},
	}, nil
}

func (s *Service) ListActivities(ctx context.Context, params ActivitiesListParams) (*ActivitiesListResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	activityType := strings.ToLower(strings.TrimSpace(params.Type))
	if activityType != "" && activityType != ActivityTypeTemperatures && activityType != ActivityTypeCleanings && activityType != ActivityTypeTraceability {
		return nil, models.ErrInvalidActivityType
	}

	activityStatus := strings.ToLower(strings.TrimSpace(params.Status))
	if activityStatus != "" {
		switch activityStatus {
		case "ok", "alert", "critical", "done":
		default:
			return nil, models.ErrInvalidActivityStatus
		}
	}

	nowUTC := time.Now().UTC()
	startAt, endAt, responseDate, responseFrom, responseTo, err := normalizeActivitiesDateRange(params, nowUTC, user.TimeZone)
	if err != nil {
		if err == models.ErrInvalidHACCPDate {
			return nil, models.ErrValidationError
		}
		return nil, err
	}

	page := params.Page
	if page <= 0 {
		return nil, models.ErrInvalidPage
	}

	pageSize := params.PageSize
	if pageSize <= 0 {
		return nil, models.ErrInvalidPageSize
	}
	if pageSize > 100 {
		pageSize = 100
	}

	items, totalItems, err := s.repo.ListActivities(ctx, user.MerchantID, startAt, endAt, activityType, activityStatus, page, pageSize)
	if err != nil {
		return nil, err
	}

	totalPages := 0
	if totalItems > 0 {
		totalPages = (totalItems + pageSize - 1) / pageSize
	}

	return &ActivitiesListResponse{
		Activities: items,
		Page:       page,
		PageSize:   pageSize,
		TotalItems: totalItems,
		TotalPages: totalPages,
		Date:       responseDate,
		From:       responseFrom,
		To:         responseTo,
		Type:       activityType,
	}, nil
}

// normalizeActivitiesDateRange renvoie des bornes nulles (zero time) quand
// aucune date n'est demandée : la liste couvre alors tout l'historique.
func normalizeActivitiesDateRange(params ActivitiesListParams, now time.Time, tz string) (time.Time, time.Time, string, string, string, error) {
	if strings.TrimSpace(params.Date) == "" && strings.TrimSpace(params.From) == "" && strings.TrimSpace(params.To) == "" {
		return time.Time{}, time.Time{}, "", "", "", nil
	}

	loc := time.UTC
	if tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}

	fromRaw := strings.TrimSpace(params.From)
	toRaw := strings.TrimSpace(params.To)

	if fromRaw != "" || toRaw != "" {
		if fromRaw == "" {
			fromRaw = toRaw
		}
		if toRaw == "" {
			toRaw = fromRaw
		}

		fromDay, err := parseHACCPDayInput(fromRaw, loc)
		if err != nil {
			return time.Time{}, time.Time{}, "", "", "", models.ErrInvalidHACCPDate
		}
		toDay, err := parseHACCPDayInput(toRaw, loc)
		if err != nil {
			return time.Time{}, time.Time{}, "", "", "", models.ErrInvalidHACCPDate
		}
		if fromDay.After(toDay) {
			return time.Time{}, time.Time{}, "", "", "", models.ErrInvalidHACCPDate
		}

		startAt := fromDay.UTC()
		endAt := toDay.Add(24 * time.Hour).UTC()
		return startAt, endAt, "", fromDay.Format("2006-01-02"), toDay.Format("2006-01-02"), nil
	}

	responseDate := strings.TrimSpace(params.Date)

	normalizedDate, err := normalizeTemperatureReadingsDate(params.Date, now, tz)
	if err != nil {
		return time.Time{}, time.Time{}, "", "", "", models.ErrInvalidHACCPDate
	}

	startAt, err := time.Parse("2006-01-02 15:04:05", normalizedDate)
	if err != nil {
		return time.Time{}, time.Time{}, "", "", "", err
	}
	endAt := startAt.Add(24 * time.Hour)

	return startAt.UTC(), endAt.UTC(), responseDate, "", "", nil
}

func parseHACCPDayInput(raw string, loc *time.Location) (time.Time, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return time.Time{}, models.ErrInvalidHACCPDate
	}

	if t, err := time.Parse("2006-01-02", v); err == nil {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), nil
	}
	if t, err := time.Parse("2006-01-02 15:04:05", v); err == nil {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		t = t.In(loc)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), nil
	}

	return time.Time{}, models.ErrInvalidHACCPDate
}

// normalizeTemperatureReadingsDate returns the UTC timestamp of midnight for the
// given date interpreted in the merchant's local timezone (tz, e.g. "Europe/Paris").
// When tz is empty or invalid it falls back to UTC, preserving the previous behaviour.
func normalizeTemperatureReadingsDate(raw string, now time.Time, tz string) (string, error) {
	loc := time.UTC
	if tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}

	var base time.Time
	v := strings.TrimSpace(raw)
	switch {
	case v == "":
		base = now.In(loc)
	default:
		if t, err := time.Parse("2006-01-02", v); err == nil {
			base = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		} else if t, err := time.Parse("2006-01-02 15:04:05", v); err == nil {
			base = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		} else if t, err := time.Parse(time.RFC3339, v); err == nil {
			base = t.In(loc)
		} else {
			return "", models.ErrInvalidHACCPDate
		}
	}

	// Midnight of that calendar day in the merchant's timezone, expressed in UTC.
	midnight := time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, loc)
	return midnight.UTC().Format("2006-01-02 15:04:05"), nil
}

func (s *Service) CreateTemperatureReadingsBatch(ctx context.Context, req BatchCreateReadingsRequest) (*BatchCreateReadingsResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if len(req.Readings) == 0 {
		return nil, models.ErrTemperatureReadingsRequired
	}

	zoneIDs, err := uniqueReadingZoneIDs(req.Readings)
	if err != nil {
		return nil, err
	}

	zones, err := s.repo.FindZonesByIDs(ctx, user.MerchantID, zoneIDs)
	if err != nil {
		return nil, err
	}
	if len(zones) != len(zoneIDs) {
		return nil, models.ErrTemperatureZoneReferenceInvalid
	}

	settings, err := s.repo.GetOrCreateSettings(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}

	actionIDsSet := make(map[string]struct{})
	for _, input := range req.Readings {
		for _, actionID := range input.CorrectiveActionIDs {
			id := strings.TrimSpace(actionID)
			if id != "" {
				actionIDsSet[id] = struct{}{}
			}
		}
	}

	actionIDs := make([]string, 0, len(actionIDsSet))
	for id := range actionIDsSet {
		actionIDs = append(actionIDs, id)
	}

	actionsByID, err := s.repo.FindCorrectiveActionsByIDs(ctx, actionIDs)
	if err != nil {
		return nil, err
	}
	if len(actionsByID) != len(actionIDs) {
		return nil, models.ErrInvalidCorrectiveAction
	}

	toInsert := make([]Reading, 0, len(req.Readings))
	correctiveByReadingIndex := make([][]readingCorrectiveActionCreate, 0, len(req.Readings))
	for _, input := range req.Readings {
		zone := zones[input.ZoneID]
		status := computeStatus(input.Value, zone.TargetTempMin, zone.TargetTempMax)

		hasDeviation := status != "ok"
		selectedActionIDs := make([]string, 0, len(input.CorrectiveActionIDs))
		seenActionIDs := make(map[string]struct{}, len(input.CorrectiveActionIDs))
		for _, rawActionID := range input.CorrectiveActionIDs {
			actionID := strings.TrimSpace(rawActionID)
			if actionID == "" {
				continue
			}
			if _, exists := seenActionIDs[actionID]; exists {
				return nil, models.ErrDuplicateCorrectiveAction
			}
			seenActionIDs[actionID] = struct{}{}
			selectedActionIDs = append(selectedActionIDs, actionID)
		}

		if hasDeviation && settings.TempCorrectiveActions && len(selectedActionIDs) == 0 {
			return nil, models.ErrCorrectiveActionRequired
		}

		for _, actionID := range selectedActionIDs {
			action, ok := actionsByID[actionID]
			if !ok {
				return nil, models.ErrInvalidCorrectiveAction
			}
			if action.Code == "other" {
				if input.CorrectiveActionNote == nil || strings.TrimSpace(*input.CorrectiveActionNote) == "" {
					return nil, models.ErrCorrectiveActionNoteRequired
				}
			}
		}

		if settings.TempFailurePhotoRequired && status != "ok" {
			if input.PhotoURL == nil || strings.TrimSpace(*input.PhotoURL) == "" {
				return nil, models.ErrTemperatureFailurePhotoRequired
			}
		}

		toInsert = append(toInsert, Reading{
			ZoneID:    input.ZoneID,
			Value:     input.Value,
			Status:    status,
			PhotoURL:  input.PhotoURL,
			Signature: input.Signature,
			Comment:   input.Comment,
		})

		links := make([]readingCorrectiveActionCreate, 0, len(selectedActionIDs))
		for _, actionID := range selectedActionIDs {
			links = append(links, readingCorrectiveActionCreate{
				ActionID:      actionID,
				Note:          input.CorrectiveActionNote,
				PhotoURL:      input.CorrectiveActionPhotoURL,
				FollowUpValue: input.CorrectiveFollowUpValue,
			})
		}
		correctiveByReadingIndex = append(correctiveByReadingIndex, links)
	}

	var session *TemperatureSession
	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		sess, err := s.repo.CreateTemperatureSession(txCtx, user.MerchantID, user.UserID)
		if err != nil {
			return err
		}
		session = sess

		if err := s.repo.InsertTemperatureReadingsBatch(txCtx, user.MerchantID, user.UserID, session.ID, toInsert); err != nil {
			return err
		}

		allLinks := make([]readingCorrectiveActionCreate, 0)
		for i := range toInsert {
			if len(correctiveByReadingIndex[i]) == 0 {
				continue
			}
			for _, item := range correctiveByReadingIndex[i] {
				item.ReadingID = toInsert[i].ID
				allLinks = append(allLinks, item)
			}
		}
		if err := s.repo.InsertTemperatureReadingCorrectiveActionsBatch(txCtx, user.MerchantID, user.UserID, allLinks); err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	// Audit hors transaction : ne doit jamais bloquer ni rollbacker le métier.
	s.auditService.LogChange(ctx, user.MerchantID, user.UserID, "session_validated", "haccp_temperature_session", session.ID, nil, map[string]interface{}{
		"session_id": session.ID,
		"count":      len(toInsert),
	})
	s.broadcastHACCPUpdated(user.MerchantID)

	return &BatchCreateReadingsResponse{
		SessionID: session.ID,
		Readings:  toInsert,
	}, nil
}

// uniqueReadingZoneIDs renvoie les zone_id d'une session dans l'ordre et
// refuse une session avec deux relevés pour le même équipement : un relevé
// ne vaut que pour son équipement, un doublon est forcément une erreur de
// saisie ou d'app (cf. bug app ≤ 2026-11-29, tous les relevés sur le premier
// équipement).
func uniqueReadingZoneIDs(readings []BatchReadingInput) ([]string, error) {
	zoneIDs := make([]string, 0, len(readings))
	seen := make(map[string]struct{}, len(readings))
	for _, rd := range readings {
		if strings.TrimSpace(rd.ZoneID) == "" {
			return nil, models.ErrTemperatureZoneReferenceInvalid
		}
		if _, ok := seen[rd.ZoneID]; ok {
			return nil, models.ErrDuplicateTemperatureZone
		}
		seen[rd.ZoneID] = struct{}{}
		zoneIDs = append(zoneIDs, rd.ZoneID)
	}
	return zoneIDs, nil
}

func (s *Service) GetSettings(ctx context.Context) (*HACCPSettings, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}
	return s.repo.GetOrCreateSettings(ctx, user.MerchantID)
}

func (s *Service) ReplaceSettings(ctx context.Context, req HACCPSettings) (*HACCPSettings, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}
	return s.repo.ReplaceSettings(ctx, user.MerchantID, req)
}

func (s *Service) UploadHACCPFile(ctx context.Context, contentType string, fileReader io.Reader) (string, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return "", models.ErrUnauthorized
	}

	ext := r2.GetExtensionFromContentType(contentType)
	if ext == "" {
		return "", fmt.Errorf("invalid content type")
	}

	recordID := helpers.GeneratePrefixedID(helpers.HACCPUploadRecordIDPrefix)
	key := fmt.Sprintf("wello_resto_images_storage/merchants/%s/haccp/%s%s", user.MerchantID, recordID, ext)

	url, err := s.r2Client.UploadFile(ctx, key, fileReader, contentType)
	if err != nil {
		return "", err
	}
	return url, nil
}

func (s *Service) ListCleaningZones(ctx context.Context) ([]CleaningZoneWithSurfaces, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	zones, err := s.repo.ListCleaningZones(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}

	return s.enrichZonesWithSurfaces(ctx, user.MerchantID, zones)
}

func (s *Service) CreateCleaningZone(ctx context.Context, req CreateCleaningZoneRequest) (*CleaningZoneWithSurfaces, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if err := validateCleaningZoneName(req.Name); err != nil {
		return nil, err
	}

	zone, err := s.repo.CreateCleaningZone(ctx, user.MerchantID, req)
	if err != nil {
		return nil, err
	}

	return s.enrichSingleZoneWithSurfaces(ctx, user.MerchantID, *zone)
}

func (s *Service) UpdateCleaningZone(ctx context.Context, zoneID string, req UpdateCleaningZoneRequest) (*CleaningZoneWithSurfaces, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if strings.TrimSpace(zoneID) == "" {
		return nil, models.ErrMissingResourceID
	}
	if err := validateCleaningZoneName(req.Name); err != nil {
		return nil, err
	}

	zone, err := s.repo.UpdateCleaningZone(ctx, user.MerchantID, zoneID, req)
	if err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	return s.enrichSingleZoneWithSurfaces(ctx, user.MerchantID, *zone)
}

func (s *Service) DeleteCleaningZone(ctx context.Context, zoneID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return models.ErrUnauthorized
	}

	if strings.TrimSpace(zoneID) == "" {
		return models.ErrMissingResourceID
	}

	err = s.repo.SoftDeleteCleaningZone(ctx, user.MerchantID, zoneID)
	if err == sql.ErrNoRows {
		return models.ErrNotFound
	}
	return err
}

func (s *Service) enrichSingleZoneWithSurfaces(ctx context.Context, merchantID string, zone CleaningZone) (*CleaningZoneWithSurfaces, error) {
	surfaces, err := s.repo.ListCleaningSurfaces(ctx, merchantID, zone.ID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	for i := range surfaces {
		dueToday, overdue := computeCleaningComputed(now, surfaces[i].Computed.LastExecutionAt, surfaces[i].FrequencyUnit, surfaces[i].FrequencyCount)
		surfaces[i].Computed.DueToday = dueToday
		surfaces[i].Computed.Overdue = overdue
	}

	return &CleaningZoneWithSurfaces{
		ID:         zone.ID,
		MerchantID: zone.MerchantID,
		Name:       zone.Name,
		Enabled:    zone.Enabled,
		CreatedAt:  zone.CreatedAt,
		UpdatedAt:  zone.UpdatedAt,
		DeletedAt:  zone.DeletedAt,
		Surfaces:   surfaces,
	}, nil
}

func (s *Service) enrichZonesWithSurfaces(ctx context.Context, merchantID string, zones []CleaningZone) ([]CleaningZoneWithSurfaces, error) {
	surfaces, err := s.repo.ListCleaningSurfaces(ctx, merchantID, "")
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	byZone := make(map[string][]CleaningSurfaceWithComputed, len(zones))
	for i := range surfaces {
		dueToday, overdue := computeCleaningComputed(now, surfaces[i].Computed.LastExecutionAt, surfaces[i].FrequencyUnit, surfaces[i].FrequencyCount)
		surfaces[i].Computed.DueToday = dueToday
		surfaces[i].Computed.Overdue = overdue
		byZone[surfaces[i].ZoneID] = append(byZone[surfaces[i].ZoneID], surfaces[i])
	}

	out := make([]CleaningZoneWithSurfaces, 0, len(zones))
	for _, zone := range zones {
		zoneSurfaces := byZone[zone.ID]
		if zoneSurfaces == nil {
			zoneSurfaces = make([]CleaningSurfaceWithComputed, 0)
		}
		out = append(out, CleaningZoneWithSurfaces{
			ID:         zone.ID,
			MerchantID: zone.MerchantID,
			Name:       zone.Name,
			Enabled:    zone.Enabled,
			CreatedAt:  zone.CreatedAt,
			UpdatedAt:  zone.UpdatedAt,
			DeletedAt:  zone.DeletedAt,
			Surfaces:   zoneSurfaces,
		})
	}

	return out, nil
}

func (s *Service) ListCleaningSurfaces(ctx context.Context, zoneID string) ([]CleaningSurfaceWithComputed, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	zoneID = strings.TrimSpace(zoneID)
	if zoneID != "" {
		if _, err := s.repo.GetCleaningZoneByID(ctx, user.MerchantID, zoneID); err == sql.ErrNoRows {
			return nil, models.ErrNotFound
		} else if err != nil {
			return nil, err
		}
	}

	surfaces, err := s.repo.ListCleaningSurfaces(ctx, user.MerchantID, zoneID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	for i := range surfaces {
		dueToday, overdue := computeCleaningComputed(now, surfaces[i].Computed.LastExecutionAt, surfaces[i].FrequencyUnit, surfaces[i].FrequencyCount)
		surfaces[i].Computed.DueToday = dueToday
		surfaces[i].Computed.Overdue = overdue
	}

	return surfaces, nil
}

func (s *Service) CreateCleaningSurface(ctx context.Context, req CreateCleaningSurfaceRequest) (*CleaningSurface, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if err := validateCleaningSurfaceFields(req.ZoneID, req.Name, req.FrequencyUnit, req.FrequencyCount); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetCleaningZoneByID(ctx, user.MerchantID, req.ZoneID); err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	} else if err != nil {
		return nil, err
	}

	return s.repo.CreateCleaningSurface(ctx, user.MerchantID, req)
}

func (s *Service) UpdateCleaningSurface(ctx context.Context, surfaceID string, req UpdateCleaningSurfaceRequest) (*CleaningSurface, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if strings.TrimSpace(surfaceID) == "" {
		return nil, models.ErrMissingResourceID
	}
	if err := validateCleaningSurfaceFields(req.ZoneID, req.Name, req.FrequencyUnit, req.FrequencyCount); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetCleaningZoneByID(ctx, user.MerchantID, req.ZoneID); err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	} else if err != nil {
		return nil, err
	}

	if req.Active == nil {
		existingSurface, err := s.repo.GetCleaningSurfaceByID(ctx, user.MerchantID, surfaceID)
		if err == sql.ErrNoRows {
			return nil, models.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		req.Active = &existingSurface.Active
	}

	surface, err := s.repo.UpdateCleaningSurface(ctx, user.MerchantID, surfaceID, req)
	if err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	}
	return surface, err
}

func (s *Service) DeleteCleaningSurface(ctx context.Context, surfaceID string) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return models.ErrUnauthorized
	}

	if strings.TrimSpace(surfaceID) == "" {
		return models.ErrMissingResourceID
	}

	err = s.repo.SoftDeleteCleaningSurface(ctx, user.MerchantID, surfaceID)
	if err == sql.ErrNoRows {
		return models.ErrNotFound
	}
	return err
}

func (s *Service) ListCleaningSessions(ctx context.Context, params CleaningSessionsListParams) ([]CleaningSessionListItem, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	zoneID := strings.TrimSpace(params.ZoneID)
	if zoneID != "" {
		if _, err := s.repo.GetCleaningZoneByID(ctx, user.MerchantID, zoneID); err == sql.ErrNoRows {
			return nil, models.ErrNotFound
		} else if err != nil {
			return nil, err
		}
	}

	normalizedDate, err := normalizeTemperatureReadingsDate(params.Date, time.Now().UTC(), user.TimeZone)
	if err != nil {
		return nil, models.ErrValidationError
	}

	return s.repo.ListCleaningSessions(ctx, user.MerchantID, normalizedDate, zoneID)
}

func (s *Service) GetTemperatureSession(ctx context.Context, sessionID string) (*TemperatureSessionDetail, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if strings.TrimSpace(sessionID) == "" {
		return nil, models.ErrMissingResourceID
	}

	session, err := s.repo.GetTemperatureSessionDetail(ctx, user.MerchantID, sessionID)
	if err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	session.Status = computeTemperatureSessionStatus(session.Readings)
	return session, nil
}

func (s *Service) GetCleaningSession(ctx context.Context, sessionID string) (*CleaningSessionDetail, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if strings.TrimSpace(sessionID) == "" {
		return nil, models.ErrMissingResourceID
	}

	detail, err := s.repo.GetCleaningSessionDetail(ctx, user.MerchantID, sessionID)
	if err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	return detail, nil
}

func (s *Service) CreateCleaningSession(ctx context.Context, req CreateCleaningSessionRequest) (*BatchCreateCleaningSessionResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if len(req.Executions) == 0 {
		return nil, models.ErrCleaningExecutionsRequired
	}

	surfaceIDs := make([]string, 0, len(req.Executions))
	seen := make(map[string]struct{}, len(req.Executions))
	for _, execution := range req.Executions {
		surfaceID := strings.TrimSpace(execution.SurfaceID)
		if surfaceID == "" {
			return nil, models.ErrCleaningSurfaceReferenceInvalid
		}
		if _, exists := seen[surfaceID]; exists {
			return nil, models.ErrDuplicateCleaningSurfaceExecution
		}
		seen[surfaceID] = struct{}{}
		surfaceIDs = append(surfaceIDs, surfaceID)
	}

	surfaces, err := s.repo.FindCleaningSurfacesByIDs(ctx, user.MerchantID, surfaceIDs)
	if err != nil {
		return nil, err
	}
	if len(surfaces) != len(surfaceIDs) {
		return nil, models.ErrCleaningSurfaceReferenceInvalid
	}

	for _, surface := range surfaces {
		if !surface.Active {
			return nil, models.ErrCleaningSurfaceInactive
		}
	}

	settings, err := s.repo.GetOrCreateSettings(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}

	toInsert := make([]CleaningExecution, 0, len(req.Executions))
	for _, input := range req.Executions {
		if settings.CleaningPhoto {
			if input.PhotoURL == nil || strings.TrimSpace(*input.PhotoURL) == "" {
				return nil, models.ErrCleaningPhotoRequired
			}
		}

		surface := surfaces[input.SurfaceID]
		toInsert = append(toInsert, CleaningExecution{
			SurfaceID:   surface.ID,
			SurfaceName: surface.Name,
			ZoneID:      surface.ZoneID,
			ZoneName:    surface.ZoneName,
			Comment:     input.Comment,
			PhotoURL:    input.PhotoURL,
		})
	}

	var session *CleaningSession
	err = dbutils.RunInTx(ctx, s.db, func(txCtx context.Context) error {
		sess, err := s.repo.CreateCleaningSession(txCtx, user.MerchantID, user.UserID)
		if err != nil {
			return err
		}
		session = sess

		if err := s.repo.InsertCleaningExecutionsBatch(txCtx, user.MerchantID, user.UserID, session.ID, toInsert); err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	s.auditService.LogChange(ctx, user.MerchantID, user.UserID, "session_validated", "haccp_cleaning_session", session.ID, nil, map[string]interface{}{
		"session_id": session.ID,
		"count":      len(toInsert),
	})
	s.broadcastHACCPUpdated(user.MerchantID)

	for i := range toInsert {
		toInsert[i].SessionID = session.ID
		toInsert[i].MerchantID = user.MerchantID
		toInsert[i].Status = "done"
		toInsert[i].CreatedBy = user.UserID
		toInsert[i].PerformedBy = ActivityPerformedBy{ID: user.UserID, Name: user.UserID}
	}

	return &BatchCreateCleaningSessionResponse{
		SessionID:  session.ID,
		Executions: toInsert,
	}, nil
}

func (s *Service) CreateGoodsReceipt(ctx context.Context, req CreateGoodsReceiptRequest) (*GoodsReceipt, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if strings.TrimSpace(req.Supplier) == "" {
		return nil, models.ErrGoodsReceiptSupplierRequired
	}
	if strings.TrimSpace(req.ProductType) == "" {
		return nil, models.ErrGoodsReceiptProductTypeRequired
	}
	if strings.TrimSpace(req.BatchNumber) == "" {
		return nil, models.ErrGoodsReceiptBatchNumberRequired
	}

	settings, err := s.repo.GetOrCreateSettings(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}

	if settings.ReceptionControlSample {
		if req.ControlSample == nil || strings.TrimSpace(*req.ControlSample) == "" {
			return nil, models.ErrReceptionControlSampleRequired
		}
	}

	if settings.ReceptionNonConformities && len(req.NonConformities) == 0 {
		return nil, models.ErrReceptionNonConformitiesRequired
	}

	if settings.ReceptionPhoto {
		if req.InvoiceURL == nil || strings.TrimSpace(*req.InvoiceURL) == "" {
			return nil, models.ErrReceptionInvoiceRequired
		}
	}

	receipt, err := s.repo.CreateGoodsReceipt(ctx, user.MerchantID, user.UserID, req)
	if err != nil {
		return nil, err
	}
	s.broadcastHACCPUpdated(user.MerchantID)
	return receipt, nil
}

func computeCleaningComputed(now time.Time, lastExecutionAt *time.Time, frequencyUnit string, frequencyCount int) (bool, bool) {
	if frequencyCount <= 0 {
		frequencyCount = 1
	}

	if lastExecutionAt == nil {
		return true, false
	}

	last := lastExecutionAt.UTC()
	var nextDue time.Time

	switch strings.ToLower(strings.TrimSpace(frequencyUnit)) {
	case "week":
		nextDue = last.AddDate(0, 0, 7*frequencyCount)
	case "month":
		nextDue = last.AddDate(0, frequencyCount, 0)
	default:
		nextDue = last.AddDate(0, 0, frequencyCount)
	}

	nowDay := now.Format("2006-01-02")
	nextDay := nextDue.Format("2006-01-02")

	if nextDay < nowDay {
		return false, true
	}
	if nextDay == nowDay {
		return true, false
	}

	return false, false
}

func validateCleaningZoneName(name string) error {
	if strings.TrimSpace(name) == "" {
		return models.ErrCleaningZoneNameRequired
	}

	return nil
}

func validateCleaningSurfaceFields(zoneID, name, frequencyUnit string, frequencyCount int) error {
	if strings.TrimSpace(zoneID) == "" {
		return models.ErrCleaningSurfaceZoneRequired
	}

	if strings.TrimSpace(name) == "" {
		return models.ErrCleaningSurfaceNameRequired
	}

	unit := strings.ToLower(strings.TrimSpace(frequencyUnit))
	if unit != "day" && unit != "week" && unit != "month" {
		return models.ErrCleaningSurfaceInvalidFrequencyUnit
	}

	if frequencyCount <= 0 {
		return models.ErrCleaningSurfaceInvalidFrequencyCount
	}

	return nil
}

func computeTemperatureSessionStatus(readings []Reading) string {
	status := "ok"
	for _, rd := range readings {
		switch rd.Status {
		case "critical":
			return "critical"
		case "alert":
			if status != "critical" {
				status = "alert"
			}
		}
	}
	return status
}

func (s *Service) GetHaccpComponents(ctx context.Context) ([]HaccpComponentCategory, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}
	return s.repo.GetHaccpComponents(ctx, user.MerchantID)
}

// maxConservationDays : dix ans, garde-fou contre une faute de frappe.
const maxConservationDays = 3650

var conservationTypes = map[string]bool{"froid": true, "congele": true, "sec": true, "ambiant": true}

func validateComponentConservation(req UpdateComponentConservationRequest) error {
	if !conservationTypes[req.ConservationType] {
		return models.ErrInvalidConservation
	}
	if req.ConservationDays != nil && (*req.ConservationDays < 0 || *req.ConservationDays > maxConservationDays) {
		return models.ErrInvalidConservation
	}
	for _, temp := range []*float64{req.StorageTempMin, req.StorageTempMax} {
		if temp != nil && (*temp < -100 || *temp > 100) {
			return models.ErrInvalidConservation
		}
	}
	if req.StorageTempMin != nil && req.StorageTempMax != nil && *req.StorageTempMin > *req.StorageTempMax {
		return models.ErrTemperatureZoneInvalidRange
	}
	return nil
}

func (s *Service) UpdateComponentConservation(ctx context.Context, componentID string, req UpdateComponentConservationRequest) error {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return models.ErrUnauthorized
	}

	// components.component_id est un integer : un identifiant non numérique
	// ferait échouer la requête Postgres.
	if _, err := strconv.ParseInt(componentID, 10, 32); err != nil {
		return models.ErrNotFound
	}
	if err := validateComponentConservation(req); err != nil {
		return err
	}

	err = s.repo.UpdateComponentConservation(ctx, user.MerchantID, componentID, req)
	if err == sql.ErrNoRows {
		return models.ErrNotFound
	}
	if err != nil {
		return err
	}

	s.auditService.LogChange(ctx, user.MerchantID, user.UserID, "conservation_updated", "component", componentID, nil, req)
	s.broadcastHACCPUpdated(user.MerchantID)
	return nil
}

const (
	haccpTraceabilityMaxPhotoSize  = 5 << 20
	haccpTraceabilityMaxPhotoCount = 10
)

// TraceabilityPhotoUpload représente une photo reçue par le handler, prête à
// être validée puis uploadée. Size est fourni par le multipart.FileHeader
// (nécessaire pour valider la taille sans consommer le Reader).
type TraceabilityPhotoUpload struct {
	ContentType string
	Size        int64
	Reader      io.Reader
}

// CreateTraceabilityRecord valide les photos, les uploade séquentiellement
// vers R2 (bucket public, clé r2.GenerateHACCPTraceabilityKey), puis persiste
// l'enregistrement + les photos en une transaction. Si la transaction échoue
// après un ou plusieurs uploads réussis, les objets R2 déjà uploadés sont
// supprimés avant de remonter l'erreur (pas d'orphelins R2 sans ligne DB).
func (s *Service) CreateTraceabilityRecord(ctx context.Context, comment *string, photos []TraceabilityPhotoUpload) (*HaccpTraceabilityRecord, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if len(photos) == 0 {
		return nil, models.ErrTraceabilityPhotosRequired
	}
	if len(photos) > haccpTraceabilityMaxPhotoCount {
		return nil, models.ErrTraceabilityTooManyPhotos
	}
	for _, photo := range photos {
		if !r2.ValidateImageType(photo.ContentType) {
			return nil, models.ErrInvalidImageType
		}
		if photo.Size > haccpTraceabilityMaxPhotoSize {
			return nil, models.ErrUploadFileTooLargeOrInvalid
		}
	}

	recordID := helpers.GeneratePrefixedID(helpers.HACCPTraceabilityRecordIDPrefix)

	uploadedKeys := make([]string, 0, len(photos))
	for i, photo := range photos {
		ext := r2.GetExtensionFromContentType(photo.ContentType)
		key := r2.GenerateHACCPTraceabilityKey(user.MerchantID, recordID, i, ext)

		if _, err := s.r2Client.UploadFile(ctx, key, photo.Reader, photo.ContentType); err != nil {
			s.rollbackTraceabilityUploads(uploadedKeys)
			return nil, err
		}
		uploadedKeys = append(uploadedKeys, key)
	}

	record, err := s.repo.CreateTraceabilityRecord(ctx, recordID, user.MerchantID, user.UserID, comment, uploadedKeys)
	if err != nil {
		s.rollbackTraceabilityUploads(uploadedKeys)
		return nil, err
	}

	s.resolveTraceabilityPhotoURLs(record.Photos)
	s.broadcastHACCPUpdated(user.MerchantID)
	return record, nil
}

func (s *Service) rollbackTraceabilityUploads(keys []string) {
	for _, key := range keys {
		_ = s.r2Client.DeleteFile(context.Background(), key)
	}
}

func (s *Service) ListTraceabilityRecords(ctx context.Context, params HaccpTraceabilityListParams) (*HaccpTraceabilityListResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	page := params.Page
	if page <= 0 {
		page = 1
	}
	pageSize := params.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	records, totalItems, err := s.repo.ListTraceabilityRecords(ctx, user.MerchantID, page, pageSize)
	if err != nil {
		return nil, err
	}
	for i := range records {
		s.resolveTraceabilityPhotoURLs(records[i].Photos)
	}

	totalPages := 0
	if totalItems > 0 {
		totalPages = (totalItems + pageSize - 1) / pageSize
	}

	return &HaccpTraceabilityListResponse{
		Records:    records,
		Page:       page,
		PageSize:   pageSize,
		TotalItems: totalItems,
		TotalPages: totalPages,
	}, nil
}

func (s *Service) GetTraceabilityRecord(ctx context.Context, recordID string) (*HaccpTraceabilityRecord, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}
	if strings.TrimSpace(recordID) == "" {
		return nil, models.ErrMissingResourceID
	}

	record, err := s.repo.GetTraceabilityRecord(ctx, user.MerchantID, recordID)
	if err == sql.ErrNoRows {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	s.resolveTraceabilityPhotoURLs(record.Photos)
	return record, nil
}

func (s *Service) resolveTraceabilityPhotoURLs(photos []HaccpTraceabilityPhoto) {
	for i := range photos {
		photos[i].PhotoURL = s.r2Client.PublicURL(photos[i].PhotoURL)
	}
}
