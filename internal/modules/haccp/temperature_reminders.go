package haccp

// Rappels « relevé des températures ». Le serveur n'envoie rien : il calcule
// les instants de rappel, la caisse les programme en notifications locales
// (Android et iOS) et les reprogramme à chaque synchronisation.
//
// Règles (décisions du 2026-12-06) :
//   - seule la première ouverture de chaque jour compte ;
//   - un rappel 30 min avant cette ouverture, un 30 min avant la fin de ce
//     premier créneau (2 par jour au plus) ;
//   - rien un jour fermé, rien sans horaires ni zone de température ;
//   - rien pour aujourd'hui dès qu'un relevé du jour existe ;
//   - préférence par utilisateur (users.haccp_temp_reminders, activée par
//     défaut), pour qu'un livreur puisse couper un rappel qui ne le concerne pas.

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"welloresto-api/internal/database/dbx"
	"welloresto-api/internal/middleware"
	"welloresto-api/internal/models"
	"welloresto-api/internal/modules/openinghours"
)

const (
	// temperatureReminderLead : avance des rappels sur l'ouverture et sur la
	// fin du premier créneau.
	temperatureReminderLead = 30 * time.Minute
	// temperatureReminderDays : jours programmés à l'avance par la caisse (7
	// jours × 2 rappels, sous la limite de 64 notifications en attente d'iOS).
	temperatureReminderDays = 7
)

type TemperatureRemindersResponse struct {
	Enabled bool `json:"enabled"`
	// Reminders : instants de rappel à venir, en UTC, triés.
	Reminders []time.Time `json:"reminders"`
}

type UpdateTemperatureRemindersRequest struct {
	Enabled *bool `json:"enabled"`
}

// ---- Handler ----

func (h *Handler) GetTemperatureReminders(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.GetTemperatureReminders(r.Context())
	if err != nil {
		models.SendErrorJSON(w, "haccp", "get_temperature_reminders", err)
		return
	}
	sendTemperatureReminders(w, "get_temperature_reminders", resp)
}

func (h *Handler) PutTemperatureReminders(w http.ResponseWriter, r *http.Request) {
	var req UpdateTemperatureRemindersRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Enabled == nil {
		models.SendErrorJSON(w, "haccp", "put_temperature_reminders", models.ErrInvalidRequestBody)
		return
	}

	resp, err := h.svc.SetTemperatureRemindersEnabled(r.Context(), *req.Enabled)
	if err != nil {
		models.SendErrorJSON(w, "haccp", "put_temperature_reminders", err)
		return
	}
	sendTemperatureReminders(w, "put_temperature_reminders", resp)
}

func sendTemperatureReminders(w http.ResponseWriter, action string, resp *TemperatureRemindersResponse) {
	models.SendJSON(w, http.StatusOK, "haccp", action, map[string]interface{}{
		"status":    "success",
		"enabled":   resp.Enabled,
		"reminders": resp.Reminders,
	})
}

// ---- Service ----

// GetTemperatureReminders rend la préférence de l'utilisateur connecté et,
// si elle est active, les rappels des 7 prochains jours.
func (s *Service) GetTemperatureReminders(ctx context.Context) (*TemperatureRemindersResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	enabled, err := s.repo.GetUserTemperatureRemindersEnabled(ctx, user.UserID)
	if err != nil {
		return nil, err
	}
	resp := &TemperatureRemindersResponse{Enabled: enabled, Reminders: []time.Time{}}
	if !enabled {
		return resp, nil
	}

	zones, err := s.repo.ListTemperatureZones(ctx, user.MerchantID)
	if err != nil {
		return nil, err
	}
	if len(zones) == 0 {
		return resp, nil
	}

	loc := time.UTC
	if user.TimeZone != "" {
		if l, loadErr := time.LoadLocation(user.TimeZone); loadErr == nil {
			loc = l
		}
	}
	now := time.Now().In(loc)

	slots, err := openinghours.FetchActiveSlots(ctx, s.db, user.MerchantID, now)
	if err != nil {
		return nil, err
	}

	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	todaySession, err := s.repo.GetLatestTemperatureSessionSummary(ctx, user.MerchantID, todayStart, todayStart.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}

	resp.Reminders = computeTemperatureReminders(slots, now, loc, todaySession != nil)
	return resp, nil
}

// SetTemperatureRemindersEnabled enregistre la préférence de l'utilisateur
// connecté et rend l'état à jour (les rappels à programmer, ou aucun).
func (s *Service) SetTemperatureRemindersEnabled(ctx context.Context, enabled bool) (*TemperatureRemindersResponse, error) {
	user, err := middleware.UserFromContext(ctx)
	if err != nil {
		return nil, models.ErrUnauthorized
	}

	if err := s.repo.SetUserTemperatureRemindersEnabled(ctx, user.UserID, enabled); err != nil {
		return nil, err
	}
	return s.GetTemperatureReminders(ctx)
}

// computeTemperatureReminders calcule les rappels à venir à partir de now (dans
// le fuseau loc du restaurant). doneToday retire ceux d'aujourd'hui.
func computeTemperatureReminders(slots []openinghours.Slot, now time.Time, loc *time.Location, doneToday bool) []time.Time {
	reminders := []time.Time{}
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	// La fenêtre part de la veille : un créneau commencé la veille et passant
	// minuit (19:00-01:00) n'est pas une ouverture du jour. OpenRanges rend
	// des plages triées : la première qui commence dans la journée est la
	// première ouverture.
	ranges := openinghours.OpenRanges(slots, todayStart.AddDate(0, 0, -1), todayStart.AddDate(0, 0, temperatureReminderDays+1), loc)

	for i := 0; i < temperatureReminderDays; i++ {
		if i == 0 && doneToday {
			continue
		}
		dayStart := todayStart.AddDate(0, 0, i)
		dayEnd := todayStart.AddDate(0, 0, i+1)

		for _, r := range ranges {
			if r.Start.Before(dayStart) || !r.Start.Before(dayEnd) {
				continue
			}
			for _, at := range []time.Time{r.Start.Add(-temperatureReminderLead), r.End.Add(-temperatureReminderLead)} {
				if at.After(now) {
					reminders = append(reminders, at.UTC())
				}
			}
			break
		}
	}
	return reminders
}

// ---- Repository ----

func (r *Repository) GetUserTemperatureRemindersEnabled(ctx context.Context, userID string) (bool, error) {
	db := dbx.GetDB(ctx, r.db)

	var enabled bool
	err := db.QueryRowContext(ctx, `SELECT haccp_temp_reminders FROM users WHERE user_id = ?`, userID).Scan(&enabled)
	return enabled, err
}

func (r *Repository) SetUserTemperatureRemindersEnabled(ctx context.Context, userID string, enabled bool) error {
	db := dbx.GetDB(ctx, r.db)

	_, err := db.ExecContext(ctx, `UPDATE users SET haccp_temp_reminders = ? WHERE user_id = ?`, enabled, userID)
	return err
}
