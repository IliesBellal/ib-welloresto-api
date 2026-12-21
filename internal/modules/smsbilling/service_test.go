package smsbilling

import (
	"context"
	"errors"
	"testing"
	"time"

	stripeclient "welloresto-api/internal/infrastructure/stripe"

	"go.uber.org/zap"
)

type fakeStore struct {
	months     []Month
	from       time.Time
	before     time.Time
	billed     map[string]string // billingKey → ii_…
	recordErr  error
	listCalled int
}

func (f *fakeStore) ListUnbilled(ctx context.Context, from, before time.Time) ([]Month, error) {
	f.listCalled++
	f.from, f.before = from, before
	var out []Month
	for _, m := range f.months {
		if _, done := f.billed[billingKey(m)]; !done {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeStore) RecordBilled(ctx context.Context, m Month, invoiceItemID string) error {
	if f.recordErr != nil {
		return f.recordErr
	}
	if f.billed == nil {
		f.billed = map[string]string{}
	}
	f.billed[billingKey(m)] = invoiceItemID
	return nil
}

type fakeStripe struct {
	existing  map[string]string // clé → ii_… déjà chez Stripe
	created   []stripeclient.SubscriptionInvoiceItem
	createErr error
	since     time.Time
}

func (f *fakeStripe) FindInvoiceItemByKey(customerID, key string, since time.Time) (string, error) {
	f.since = since
	return f.existing[key], nil
}

func (f *fakeStripe) CreateSubscriptionInvoiceItem(item stripeclient.SubscriptionInvoiceItem) (string, error) {
	if f.createErr != nil {
		return "", f.createErr
	}
	f.created = append(f.created, item)
	if f.existing == nil {
		f.existing = map[string]string{}
	}
	id := "ii_" + item.Key
	f.existing[item.Key] = id
	return id, nil
}

var jan2027 = time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

func billable(merchantID string, month time.Time, amount int64) Month {
	return Month{MerchantID: merchantID, Month: month, Segments: int(amount / 7), AmountCents: amount,
		StripeCustomerID: "cus_" + merchantID, StripeSubscriptionID: "sub_" + merchantID, Billable: true}
}

func TestRun_BillsOneLinePerMonthOnTheMerchantSubscription(t *testing.T) {
	store := &fakeStore{months: []Month{billable("17", jan2027, 2184)}}
	stripe := &fakeStripe{}
	svc := &Service{repo: store, stripe: stripe, log: zap.NewNop()}

	res, err := svc.Run(context.Background(), time.Date(2027, time.February, 1, 6, 0, 0, 0, time.UTC), StartMonth)
	if err != nil || res.Billed != 1 || res.Amount != 2184 {
		t.Fatalf("Run() = (%+v, %v), want 1 line of 2184", res, err)
	}
	if len(stripe.created) != 1 {
		t.Fatalf("created = %+v, want 1 line", stripe.created)
	}
	got := stripe.created[0]
	if got.CustomerID != "cus_17" || got.SubscriptionID != "sub_17" || got.AmountCents != 2184 ||
		got.Description != "SMS janvier 2027" || got.Key != "sms-17-2027-01" || got.Metadata["code"] != "sms" {
		t.Fatalf("line = %+v", got)
	}
	if store.billed["sms-17-2027-01"] != "ii_sms-17-2027-01" {
		t.Fatalf("billed = %+v, want the line recorded", store.billed)
	}
	if !stripe.since.Equal(time.Date(2027, time.February, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("existing lines searched since %v, want the end of the month", stripe.since)
	}
}

func TestRun_IsReplayable(t *testing.T) {
	store := &fakeStore{months: []Month{billable("17", jan2027, 700)}}
	stripe := &fakeStripe{}
	svc := &Service{repo: store, stripe: stripe, log: zap.NewNop()}
	now := time.Date(2027, time.February, 1, 6, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		if _, err := svc.Run(context.Background(), now, StartMonth); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	}
	if len(stripe.created) != 1 {
		t.Fatalf("created = %d lines, want 1", len(stripe.created))
	}
}

func TestRun_LineCreatedButNotRecordedIsNotCreatedTwice(t *testing.T) {
	store := &fakeStore{months: []Month{billable("17", jan2027, 700)}, recordErr: errors.New("db down")}
	stripe := &fakeStripe{}
	svc := &Service{repo: store, stripe: stripe, log: zap.NewNop()}
	now := time.Date(2027, time.February, 1, 6, 0, 0, 0, time.UTC)

	if res, _ := svc.Run(context.Background(), now, StartMonth); res.Failed != 1 {
		t.Fatalf("first run = %+v, want 1 failure", res)
	}
	store.recordErr = nil
	if res, _ := svc.Run(context.Background(), now, StartMonth); res.Billed != 1 {
		t.Fatalf("second run = %+v, want the line recorded", res)
	}
	if len(stripe.created) != 1 || store.billed["sms-17-2027-01"] != "ii_sms-17-2027-01" {
		t.Fatalf("created = %d, billed = %+v, want the first line found again", len(stripe.created), store.billed)
	}
}

func TestRun_ExcludesTheTestMerchantAndDefersUnbillable(t *testing.T) {
	notPaying := billable("18", jan2027, 700)
	notPaying.Billable = false
	store := &fakeStore{months: []Month{billable("2", jan2027, 700), notPaying}}
	stripe := &fakeStripe{}
	svc := &Service{repo: store, stripe: stripe, log: zap.NewNop()}

	res, err := svc.Run(context.Background(), time.Date(2027, time.February, 1, 6, 0, 0, 0, time.UTC), StartMonth)
	if err != nil || res.Billed != 0 || res.Excluded != 1 || res.Deferred != 1 || len(stripe.created) != 0 {
		t.Fatalf("Run() = (%+v, %v), created = %d, want nothing billed", res, err, len(stripe.created))
	}
	if len(store.billed) != 0 {
		t.Fatalf("billed = %+v, want the deferred month left for a later run", store.billed)
	}
}

func TestRun_StripeFailureIsRetriedLater(t *testing.T) {
	store := &fakeStore{months: []Month{billable("17", jan2027, 700)}}
	stripe := &fakeStripe{createErr: errors.New("stripe down")}
	svc := &Service{repo: store, stripe: stripe, log: zap.NewNop()}

	res, err := svc.Run(context.Background(), time.Date(2027, time.February, 1, 6, 0, 0, 0, time.UTC), StartMonth)
	if err != nil || res.Failed != 1 || len(store.billed) != 0 {
		t.Fatalf("Run() = (%+v, %v), billed = %+v, want a failure and nothing recorded", res, err, store.billed)
	}
}

func TestRun_OnlyClosedMonthsFromStartMonth(t *testing.T) {
	cases := []struct {
		now        time.Time
		wantBefore time.Time
	}{
		// Moins d'une heure après la fin de janvier : janvier pas encore facturable.
		{time.Date(2027, time.February, 1, 0, 30, 0, 0, time.UTC), jan2027},
		{time.Date(2027, time.February, 1, 1, 0, 0, 0, time.UTC), time.Date(2027, time.February, 1, 0, 0, 0, 0, time.UTC)},
		{time.Date(2027, time.March, 15, 12, 0, 0, 0, time.UTC), time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		store := &fakeStore{}
		svc := &Service{repo: store, stripe: &fakeStripe{}, log: zap.NewNop()}
		if _, err := svc.Run(context.Background(), tc.now, StartMonth); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if !store.from.Equal(StartMonth) || !store.before.Equal(tc.wantBefore) {
			t.Errorf("now %v: months [%v, %v), want [%v, %v)", tc.now, store.from, store.before, StartMonth, tc.wantBefore)
		}
	}
	if !StartMonth.Equal(jan2027) {
		t.Fatalf("StartMonth = %v, want January 2027", StartMonth)
	}
}

func TestDescription(t *testing.T) {
	if got := Description(time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)); got != "SMS décembre 2026" {
		t.Fatalf("Description() = %q", got)
	}
	if got := Description(time.Date(2027, time.August, 1, 0, 0, 0, 0, time.UTC)); got != "SMS août 2027" {
		t.Fatalf("Description() = %q", got)
	}
}
