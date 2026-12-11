package safego

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"welloresto-api/internal/logger"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// observed renvoie un contexte dont le logger enregistre ses entrées.
func observed() (context.Context, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.DebugLevel)
	return logger.WithLogger(context.Background(), zap.New(core)), logs
}

// waitFor attend qu'une entrée de log portant ce message apparaisse.
func waitFor(t *testing.T, logs *observer.ObservedLogs, msg string) observer.LoggedEntry {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if entries := logs.FilterMessage(msg).All(); len(entries) > 0 {
			return entries[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("log %q jamais écrit", msg)
	return observer.LoggedEntry{}
}

func TestGoCtx_PanicIsRecoveredAndRecorded(t *testing.T) {
	ctx, logs := observed()
	ctx = context.WithValue(ctx, logger.MerchantIDKey, "42")
	ctx, cancel := context.WithCancel(ctx)
	cancel() // la requête d'origine est terminée : l'événement doit quand même partir

	GoCtx(ctx, "test.panic", func() { panic("boom") })

	recovered := waitFor(t, logs, "goroutine panic recovered")
	if got := recovered.ContextMap()["name"]; got != "test.panic" {
		t.Errorf("name = %v, attendu test.panic", got)
	}

	event := waitFor(t, logs, "diagnostic_event").ContextMap()
	if event["kind"] != KindPanicRecovered || event["severity"] != "error" {
		t.Errorf("événement = %v/%v, attendu %s/error", event["kind"], event["severity"], KindPanicRecovered)
	}
	if event["merchant_id"] != "42" || event["subject_id"] != "test.panic" {
		t.Errorf("établissement/sujet = %v/%v, attendu 42/test.panic", event["merchant_id"], event["subject_id"])
	}
}

func TestGo_RunsFunction(t *testing.T) {
	done := make(chan struct{})
	Go("test.ok", func() { close(done) })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("fn jamais exécutée")
	}
}

type panickyStringer struct{}

func (panickyStringer) String() string { panic("String() en panne") }

func TestGo_PanicValueWhoseStringPanics(t *testing.T) {
	ctx, logs := observed()
	GoCtx(ctx, "test.bad_value", func() { panic(panickyStringer{}) })
	// Le processus de test s'arrêterait si report relançait la panique.
	waitFor(t, logs, "diagnostic_event")
}

func withFastBackoff(t *testing.T) {
	t.Helper()
	first, max, stable := firstBackoff, maxBackoff, stableAfter
	firstBackoff, maxBackoff, stableAfter = time.Millisecond, 4*time.Millisecond, time.Hour
	t.Cleanup(func() { firstBackoff, maxBackoff, stableAfter = first, max, stable })
}

func TestLoop_RestartsAfterPanic(t *testing.T) {
	withFastBackoff(t)
	var calls atomic.Int32
	done := make(chan struct{})

	Loop("test.loop", func() {
		if calls.Add(1) < 3 {
			panic("boucle en panne")
		}
		close(done)
	})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("boucle non relancée (%d appels)", calls.Load())
	}
}

func TestLoop_StopsWhenFunctionReturns(t *testing.T) {
	withFastBackoff(t)
	var calls atomic.Int32
	Loop("test.loop_return", func() { calls.Add(1) })

	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d appels, attendu 1 : une boucle qui rend la main ne repart pas", n)
	}
}
