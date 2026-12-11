// Package safego lance des goroutines dont une panique ne peut pas arrêter
// l'API : elle est rattrapée, journalisée avec sa pile et enregistrée dans
// diagnostic_events (kind panic_recovered, sévérité error), ce qui déclenche
// l'alerte e-mail à l'équipe (docs/robustesse-alertes.md).
//
// En Go, une panique dans une goroutine sans recover arrête tout le processus,
// pour tous les établissements : le recover du middleware HTTP et celui de
// cron ne la voient pas. Tout lancement de goroutine passe donc par ce paquet
// (vérifié par no_bare_go_test.go).
package safego

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"welloresto-api/internal/diagnostics"
	"welloresto-api/internal/logger"

	"go.uber.org/zap"
)

const (
	// KindPanicRecovered est le type d'événement écrit dans diagnostic_events.
	KindPanicRecovered = "panic_recovered"

	maxStackBytes = 8 << 10
)

// Attente entre deux relances de Loop après une panique ; variables pour les
// tests.
var (
	firstBackoff = time.Second
	maxBackoff   = 30 * time.Second
	// stableAfter : une boucle qui a tourné au moins ce temps avant de paniquer
	// repart avec l'attente initiale.
	stableAfter = time.Minute
)

// Go lance fn dans une goroutine protégée. name identifie le site d'appel
// (stable, minuscules et points : "orders.notify_platform") ; il apparaît dans
// les logs, dans diagnostic_events et dans l'alerte.
func Go(name string, fn func()) {
	GoCtx(context.Background(), name, fn)
}

// GoCtx : idem, avec un contexte dont sont lus l'établissement, l'utilisateur
// et l'identifiant de requête pour l'événement. ctx n'est PAS transmis à fn
// (une goroutine survit souvent à sa requête) : fn construit le sien.
func GoCtx(ctx context.Context, name string, fn func()) {
	origin := detach(ctx)
	go func() {
		defer recoverAndReport(origin, name)
		fn()
	}()
}

// Loop lance une boucle de longue durée (file d'attente, ticker) : après une
// panique, fn est relancée après une attente croissante (1 s, 2 s, 4 s…, 30 s
// au plus), indéfiniment. Quand fn rend la main normalement, la boucle
// s'arrête.
func Loop(name string, fn func()) {
	go func() {
		backoff := firstBackoff
		for {
			startedAt := time.Now()
			if !runRecovered(context.Background(), name, fn) {
				return
			}
			if time.Since(startedAt) >= stableAfter {
				backoff = firstBackoff
			}
			time.Sleep(backoff)
			backoff = min(backoff*2, maxBackoff)
		}
	}()
}

// runRecovered exécute fn et indique si elle a paniqué.
func runRecovered(ctx context.Context, name string, fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			report(ctx, name, r, debug.Stack())
		}
	}()
	fn()
	return false
}

// recoverAndReport doit être appelée directement par defer (recover ne
// fonctionne que là).
func recoverAndReport(ctx context.Context, name string) {
	if r := recover(); r != nil {
		report(ctx, name, r, debug.Stack())
	}
}

// report journalise la panique et l'enregistre dans diagnostic_events. Ne
// panique jamais elle-même (un String() défaillant sur la valeur de panique ne
// doit pas relancer ce qu'on vient de rattraper).
func report(ctx context.Context, name string, r any, stack []byte) {
	defer func() { _ = recover() }()

	if len(stack) > maxStackBytes {
		stack = stack[:maxStackBytes]
	}
	logger.FromContext(ctx).Error("goroutine panic recovered",
		zap.String("name", name),
		zap.Any("panic", r),
		zap.ByteString("stack", stack),
	)
	diagnostics.Record(ctx, diagnostics.Event{
		Kind:        KindPanicRecovered,
		Severity:    diagnostics.SeverityError,
		SubjectType: "goroutine",
		SubjectID:   name,
		Data: map[string]any{
			"panic": fmt.Sprint(r),
			"stack": string(stack),
		},
	})
}

// detach garde les valeurs du contexte (établissement, utilisateur, requête,
// logger) sans son annulation : la requête d'origine est souvent terminée
// quand la goroutine panique.
func detach(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}
