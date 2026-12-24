// Command sms_billing montre, puis au besoin crée, les lignes « SMS <mois> »
// que la tâche horaire RunSMSBilling ajoute aux factures d'abonnement Stripe
// des établissements (docs/sms-facturation.md).
//
// Sans --apply, rien n'est écrit, ni en base ni chez Stripe : la commande
// liste chaque mois non facturé, son montant HT et ce qui se passerait
// (facturé, en attente d'un abonnement facturable, exclu).
//
// --from avance ou recule le premier mois pris en compte (défaut : janvier
// 2027, comme la tâche). Avec --apply et un --from antérieur, des mois que
// la tâche ne facturerait jamais le sont : à réserver aux essais sur staging
// (clé Stripe de test).
//
// Usage (base et clé Stripe de l'environnement visé) :
//
//	POSTGRES_URL=... STRIPE_API_KEY=... go run ./cmd/sms_billing [--from=2026-12] [--apply]
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"welloresto-api/internal/database/dbx"
	stripeclient "welloresto-api/internal/infrastructure/stripe"
	"welloresto-api/internal/modules/smsbilling"

	_ "github.com/jackc/pgx/v5/stdlib"
	"go.uber.org/zap"
)

func main() {
	fromFlag := flag.String("from", smsbilling.StartMonth.Format("2006-01"), "premier mois pris en compte (AAAA-MM)")
	apply := flag.Bool("apply", false, "créer les lignes chez Stripe (défaut : aperçu seulement)")
	flag.Parse()

	from, err := time.Parse("2006-01", *fromFlag)
	if err != nil {
		log.Fatalf("--from : AAAA-MM attendu : %v", err)
	}
	postgresURL, stripeKey := os.Getenv("POSTGRES_URL"), os.Getenv("STRIPE_API_KEY")
	if postgresURL == "" {
		log.Fatal("POSTGRES_URL doit être défini")
	}
	if *apply && stripeKey == "" {
		log.Fatal("--apply : STRIPE_API_KEY doit être défini")
	}
	if *apply && !strings.HasPrefix(stripeKey, "sk_test_") && !strings.HasPrefix(stripeKey, "rk_test_") && from.Before(smsbilling.StartMonth) {
		log.Fatalf("--from antérieur à %s refusé avec une clé Stripe de production", smsbilling.StartMonth.Format("2006-01"))
	}
	os.Setenv(dbx.EnvDialect, "postgres")

	db, err := sql.Open("pgx", postgresURL)
	if err != nil {
		log.Fatalf("connexion à la base : %v", err)
	}
	defer db.Close()

	svc := smsbilling.NewService(smsbilling.NewRepository(db), stripeclient.NewStripeManager(stripeKey), zap.NewExample())
	ctx := context.Background()
	now := time.Now()

	lines, err := svc.Preview(ctx, now, from)
	if err != nil {
		log.Fatalf("lecture de la consommation : %v", err)
	}
	var total int64
	for _, l := range lines {
		state := "à facturer"
		switch {
		case l.Excluded:
			state = "exclu"
		case !l.Billable:
			state = "en attente d'un abonnement facturable"
		default:
			total += l.AmountCents
		}
		fmt.Printf("%-24s %-20s %6d segments %8.2f € HT  %s\n", l.MerchantID, l.Description, l.Segments, float64(l.AmountCents)/100, state)
	}
	fmt.Printf("%d mois non facturé(s), %.2f € HT à facturer\n", len(lines), float64(total)/100)

	if !*apply {
		fmt.Println("aperçu seulement : relancer avec --apply pour créer les lignes chez Stripe")
		return
	}
	res, err := svc.Run(ctx, now, from)
	if err != nil {
		log.Fatalf("facturation : %v", err)
	}
	fmt.Printf("facturés : %d (%.2f € HT) — en attente : %d — exclus : %d — en échec : %d\n",
		res.Billed, float64(res.Amount)/100, res.Deferred, res.Excluded, res.Failed)
}
