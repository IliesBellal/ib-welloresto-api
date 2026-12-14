package bookingwidget

import (
	"net/http"
	"sync"
	"time"

	"welloresto-api/internal/helpers"
)

const (
	// EventsGlobalPerMinute : filet sur l'adresse de connexion, qui est celle
	// du proxy de l'hébergeur (seuil commun à tous les visiteurs), comme
	// scannorder.AudienceGlobalPerMinute.
	EventsGlobalPerMinute = 3000
	// EventsClientPerMinute : lots par minute et par visiteur (ClientKey).
	EventsClientPerMinute = 120

	// eventsPerMerchantPerMinute : événements acceptés par minute et par
	// établissement ; au-delà, ignorés sans erreur.
	eventsPerMerchantPerMinute = 600
	eventBudgetMaxKeys         = 10000
)

// ClientKey : clé des seuils par visiteur (adresse vue derrière le proxy).
func ClientKey(r *http.Request) (string, error) {
	return helpers.ProxyClientIP(r), nil
}

// eventBudget : plafond d'événements par établissement et par minute, en
// mémoire. Un *eventBudget nil accepte tout.
type eventBudget struct {
	now func() time.Time

	mu      sync.Mutex
	windows map[string]*budgetWindow
}

type budgetWindow struct {
	minute int64
	count  int
}

func newEventBudget() *eventBudget {
	return &eventBudget{now: time.Now, windows: map[string]*budgetWindow{}}
}

func (b *eventBudget) allow(merchantID string) bool {
	if b == nil {
		return true
	}
	minute := b.now().Unix() / 60
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.windows[merchantID]
	if w == nil {
		if len(b.windows) >= eventBudgetMaxKeys {
			for k, old := range b.windows {
				if old.minute != minute {
					delete(b.windows, k)
				}
			}
		}
		w = &budgetWindow{minute: minute}
		b.windows[merchantID] = w
	}
	if w.minute != minute {
		w.minute, w.count = minute, 0
	}
	if w.count >= eventsPerMerchantPerMinute {
		return false
	}
	w.count++
	return true
}
