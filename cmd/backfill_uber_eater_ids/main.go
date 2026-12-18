// Command backfill_uber_eater_ids fills customer.customer_brand_id (the Uber Eats
// eater.id) on the customer records that existed BEFORE the order import started
// writing it. Until then every Uber Eats order created its own customer record, and
// the identifier was read from Uber's answer but never stored.
//
// Where the old identifiers come from: the outbound-call log (api_request_logs)
// keeps Uber's answer to every "get order" call, eater included
// (docs/OUTBOUND_API_LOGS.md). Each logged order is matched to our order
// (orders.brand_order_id = the Uber order id), hence to its customer record, which
// then receives the order's eater.id. The same eater.id is read exactly like the
// import does (first of "eaters", else "eater").
//
// What it cannot do: an order older than the log's retention has no trace of its
// eater.id, so its record stays without identifier (and can't be merged). The report
// counts them.
//
// Only records with customer_brand = 'UBER_EATS' and no customer_brand_id yet (NULL or
// empty string — both exist in the data) are touched, a value already there is never
// overwritten (the report counts them), and only when every logged order of the record agrees on one eater.id.
// Idempotent: a second run finds nothing left to fill.
//
// This tool does NOT merge the duplicate records — that is
// cmd/merge_duplicate_customers --by=brand-id, to run right after. See
// docs/ubereats-clients.md.
//
// Same posture as cmd/backfill_customer_stats: standalone, DB-only (no
// internal/config), dry-run by default — everything happens in a transaction that is
// rolled back unless --apply.
//
// Usage:
//
//	# Always first — writes nothing, reports exactly what --apply would do:
//	POSTGRES_URL="postgres://..." go run ./cmd/backfill_uber_eater_ids
//
//	# One merchant while validating:
//	POSTGRES_URL="postgres://..." go run ./cmd/backfill_uber_eater_ids --merchant=226
//
//	# For real:
//	POSTGRES_URL="postgres://..." go run ./cmd/backfill_uber_eater_ids --apply
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const uberEatsBrand = "UBER_EATS"

// loggedEaters : one row per (customer record, logged Uber order). DISTINCT ON keeps
// the latest log line of each Uber order (an order is read again at each status change).
// The URL filter and the JSON shape are those of the Uber "get order" answer.
const loggedEaters = `
	WITH uber AS (
		SELECT DISTINCT ON (response_payload->>'id')
		       response_payload->>'id' AS uber_order_id,
		       COALESCE(NULLIF(response_payload->'eaters'->0->>'id', ''),
		                NULLIF(response_payload->'eater'->>'id', '')) AS eater_id
		FROM api_request_logs
		WHERE method = 'GET'
		  AND url LIKE 'https://api.uber.com/%order%'
		  AND status_code = 200
		  AND jsonb_typeof(response_payload) = 'object'
		  AND response_payload ? 'id'
		ORDER BY response_payload->>'id', created_at DESC
	)
	SELECT o.customer_id, u.eater_id
	FROM uber u
	JOIN orders o   ON o.brand = $1 AND o.brand_order_id = u.uber_order_id
	JOIN customer c ON c.customer_id = o.customer_id AND c.merchant_id = o.merchant_id
	WHERE u.eater_id IS NOT NULL
	  AND c.customer_brand = $1
	  AND COALESCE(c.customer_brand_id, '') = ''
	  AND ($2 = '' OR o.merchant_id = $2)
`

func main() {
	apply := flag.Bool("apply", false, "actually write (default: dry-run — rolled back)")
	merchant := flag.String("merchant", "", "restrict to one merchant_id (default: all)")
	flag.Parse()

	url := os.Getenv("POSTGRES_URL")
	if url == "" {
		log.Fatal("POSTGRES_URL is not set — point it at staging or production and re-run")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		log.Fatalf("open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("ping: %v", err)
	}

	var dbName string
	_ = db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbName)
	mode := "DRY-RUN (rolled back)"
	if *apply {
		mode = "APPLY (writing for real)"
	}
	fmt.Printf("backfill_uber_eater_ids — database %q — %s\n", dbName, mode)
	if *merchant != "" {
		fmt.Printf("restricted to merchant_id=%s\n", *merchant)
	}
	fmt.Println()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		log.Fatalf("begin: %v", err)
	}
	defer tx.Rollback()

	// --- before: what exists ---
	var uberRecords, withoutID int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE COALESCE(customer_brand_id, '') = '')
		FROM customer
		WHERE enabled = true AND customer_brand = $1 AND ($2 = '' OR merchant_id = $2)
	`, uberEatsBrand, *merchant).Scan(&uberRecords, &withoutID); err != nil {
		log.Fatalf("count uber customers: %v", err)
	}
	fmt.Printf("Uber Eats customer records: %d active, %d without eater.id\n", uberRecords, withoutID)
	if already := uberRecords - withoutID; already > 0 {
		fmt.Printf("  (%d already carry a customer_brand_id — left untouched, merged as is by --by=brand-id)\n", already)
	}

	// --- read the logs ---
	rows, err := tx.QueryContext(ctx, loggedEaters, uberEatsBrand, *merchant)
	if err != nil {
		log.Fatalf("read logged eaters: %v", err)
	}
	var links []link
	for rows.Next() {
		var l link
		if err := rows.Scan(&l.customerID, &l.eaterID); err != nil {
			rows.Close()
			log.Fatalf("scan: %v", err)
		}
		links = append(links, l)
	}
	if err := rows.Err(); err != nil {
		log.Fatalf("read logged eaters: %v", err)
	}
	rows.Close()
	fmt.Printf("logged Uber orders linked to a customer record without eater.id: %d\n\n", len(links))

	p := buildPlan(links)

	// --- write ---
	ids := make([]int64, 0, len(p.assign))
	for id := range p.assign {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	var written int64
	for _, id := range ids {
		// "AND COALESCE(customer_brand_id, '') = ''": never overwrite an identifier that appeared
		// since the read (an order imported by the fixed code).
		res, err := tx.ExecContext(ctx, `
			UPDATE customer SET customer_brand_id = $2
			WHERE customer_id = $1 AND customer_brand = $3 AND COALESCE(customer_brand_id, '') = ''
		`, id, p.assign[id], uberEatsBrand)
		if err != nil {
			log.Fatalf("update customer %d: %v", id, err)
		}
		n, _ := res.RowsAffected()
		written += n
	}
	fmt.Printf("records receiving an eater.id: %d\n", written)

	if len(p.ambiguous) > 0 {
		fmt.Printf("\n%d record(s) skipped — their orders name several different eater.id (nothing written):\n", len(p.ambiguous))
		amb := make([]int64, 0, len(p.ambiguous))
		for id := range p.ambiguous {
			amb = append(amb, id)
		}
		sort.Slice(amb, func(i, j int) bool { return amb[i] < amb[j] })
		for _, id := range amb {
			fmt.Printf("  customer_id=%d eater.id=%v\n", id, p.ambiguous[id])
		}
	}
	if len(p.tooLong) > 0 {
		fmt.Printf("\n%d record(s) skipped — eater.id longer than %d characters:\n", len(p.tooLong), maxBrandIDLen)
		for id, v := range p.tooLong {
			fmt.Printf("  customer_id=%d eater.id=%q\n", id, v)
		}
	}

	// --- after: what is left, and what the merge will find ---
	var stillWithout int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM customer
		WHERE enabled = true AND customer_brand = $1 AND COALESCE(customer_brand_id, '') = ''
		  AND ($2 = '' OR merchant_id = $2)
	`, uberEatsBrand, *merchant).Scan(&stillWithout); err != nil {
		log.Fatalf("count remaining: %v", err)
	}
	var groups, extra int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(n - 1), 0) FROM (
			SELECT COUNT(*) AS n FROM customer
			WHERE enabled = true AND customer_brand = $1 AND COALESCE(customer_brand_id, '') <> ''
			  AND ($2 = '' OR merchant_id = $2)
			GROUP BY merchant_id, customer_brand_id HAVING COUNT(*) > 1
		) t
	`, uberEatsBrand, *merchant).Scan(&groups, &extra); err != nil {
		log.Fatalf("count duplicate groups: %v", err)
	}
	fmt.Println()
	fmt.Printf("still without eater.id after this run: %d (no trace in the logs — they stay as they are)\n", stillWithout)
	fmt.Printf("duplicate groups the merge will find: %d (%d record(s) to merge into another)\n", groups, extra)

	if *apply {
		if err := tx.Commit(); err != nil {
			log.Fatalf("commit: %v", err)
		}
		fmt.Println("\nApplied. Next: go run ./cmd/merge_duplicate_customers --by=brand-id (dry-run first).")
		return
	}
	fmt.Println("\nThis was a DRY-RUN — nothing was written. Re-run with --apply.")
}
