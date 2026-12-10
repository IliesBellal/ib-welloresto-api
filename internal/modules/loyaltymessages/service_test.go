package loyaltymessages

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/models"
)

type fakeStore struct {
	due       map[string][]dueReward
	recent    bool
	recorded  []messageRow
	finished  map[int64]string
	consent   map[string]bool
	settings  Settings
	saved     *Settings
	nextID    int64
	tokenInfo *tokenInfo
}

func (f *fakeStore) GetSettings(context.Context, string) (Settings, bool, string, error) {
	return f.settings, true, "Bistro", nil
}
func (f *fakeStore) SaveSettings(_ context.Context, _ string, s Settings) error {
	f.saved = &s
	return nil
}
func (f *fakeStore) ListDue(_ context.Context, kind string, _ time.Time, _ int) ([]dueReward, error) {
	return f.due[kind], nil
}
func (f *fakeStore) SentSince(context.Context, string, string, time.Time) (bool, error) {
	return f.recent, nil
}
func (f *fakeStore) Record(_ context.Context, row messageRow, _ time.Time) (int64, error) {
	f.recorded = append(f.recorded, row)
	f.nextID++
	return f.nextID, nil
}
func (f *fakeStore) Finish(_ context.Context, id int64, status, _ string, _ *time.Time) error {
	if f.finished == nil {
		f.finished = map[int64]string{}
	}
	f.finished[id] = status
	return nil
}
func (f *fakeStore) GetByToken(context.Context, string) (*tokenInfo, error) {
	if f.tokenInfo == nil {
		return nil, models.ErrNotFound
	}
	return f.tokenInfo, nil
}
func (f *fakeStore) SetConsent(_ context.Context, _, customerID string, consent bool) error {
	if f.consent == nil {
		f.consent = map[string]bool{}
	}
	f.consent[customerID] = consent
	f.tokenInfo.Consent = consent
	return nil
}
func (f *fakeStore) MerchantName(context.Context, string) (string, error) { return "Bistro", nil }

type fakeMail struct {
	to   []string
	data []mailer.LoyaltyMessageEmailData
	err  error
}

func (m *fakeMail) SendLoyaltyMessage(to string, data mailer.LoyaltyMessageEmailData) (string, error) {
	m.to = append(m.to, to)
	m.data = append(m.data, data)
	return "msg-1", m.err
}

type fakeSMS struct {
	phones   []string
	messages []string
}

func (s *fakeSMS) SendTransactional(_ context.Context, _, phone, message string) error {
	s.phones = append(s.phones, phone)
	s.messages = append(s.messages, message)
	return nil
}

// mardi 14 h à Paris : dans la plage d'envoi.
var tuesday2pm = time.Date(2026, 3, 10, 13, 0, 0, 0, time.UTC)

func newTestService(st *fakeStore, m *fakeMail, sms *fakeSMS) *Service {
	s := &Service{repo: st, baseURL: "https://scannorder.welloresto.fr", now: func() time.Time { return tuesday2pm }}
	if m != nil {
		s.mail = m
	}
	if sms != nil {
		s.sms = sms
	}
	s.log = zap.NewNop()
	return s
}

func reward(id, customerID string) dueReward {
	expires := time.Date(2026, 6, 8, 10, 0, 0, 0, time.UTC)
	return dueReward{
		RewardID: id, MerchantID: "212", MerchantName: "Bistro Martin", Timezone: "Europe/Paris",
		CustomerID: customerID, FirstName: "Camille", Email: "camille@example.fr", Phone: "06 12 34 56 78",
		Consent: true, Brand: models.BrandWelloResto, RewardType: "free_product",
		ProductNames: []string{"Tiramisu", "Panna cotta"}, ExpiresAt: &expires,
	}
}

func TestSendingHours(t *testing.T) {
	paris := location("Europe/Paris")
	cases := []struct {
		at   time.Time
		want bool
	}{
		{time.Date(2026, 3, 10, 7, 59, 0, 0, time.UTC), false}, // 8 h 59 à Paris
		{time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC), true},   // 9 h
		{time.Date(2026, 3, 10, 18, 59, 0, 0, time.UTC), true}, // 19 h 59
		{time.Date(2026, 3, 10, 19, 0, 0, 0, time.UTC), false}, // 20 h
		{time.Date(2026, 3, 15, 13, 0, 0, 0, time.UTC), false}, // dimanche
		{time.Date(2026, 3, 14, 13, 0, 0, 0, time.UTC), true},  // samedi
	}
	for _, c := range cases {
		if got := sendingHours(c.at, paris); got != c.want {
			t.Errorf("sendingHours(%s) = %v, want %v", c.at, got, c.want)
		}
	}
}

func TestRewardLabel(t *testing.T) {
	r := reward("1", "c")
	if got := rewardLabel(r); got != "Produit offert : Tiramisu ou Panna cotta" {
		t.Errorf("produit offert = %q", got)
	}
	r.StepLabel = "Dessert offert"
	if got := rewardLabel(r); got != "Dessert offert" {
		t.Errorf("étape = %q", got)
	}
	if got := rewardLabel(dueReward{RewardType: "fixed_discount", RewardValue: 500}); got != "5,00 € offerts" {
		t.Errorf("montant = %q", got)
	}
	if got := rewardLabel(dueReward{RewardType: "percent_discount", RewardValue: 10}); got != "-10 % sur votre commande" {
		t.Errorf("pourcentage = %q", got)
	}
	if got := rewardLabel(dueReward{RewardType: "free_product"}); got != "Produit offert" {
		t.Errorf("sans produit = %q", got)
	}
	many := dueReward{RewardType: "free_product", ProductNames: []string{"A", "B", "C", "D"}}
	if got := rewardLabel(many); got != "Produit offert : A, B ou un autre au choix" {
		t.Errorf("beaucoup de produits = %q", got)
	}
}

func TestSMSTextIsGSM7WithoutLink(t *testing.T) {
	r := reward("1", "c")
	r.StepLabel = "Crème brûlée offerte 🎉"
	text := smsText(KindAnnouncement, "Chez Pépé", []dueReward{r}, location("Europe/Paris"))
	want := "Chez Pépé : merci ! A votre prochaine visite : Crème brulée offerte (jusqu'au 08/06)."
	if text != want {
		t.Fatalf("SMS =\n%q\nwant\n%q", text, want)
	}
	for _, c := range text {
		if !strings.ContainsRune(gsm7Basic, c) {
			t.Fatalf("caractère hors GSM-7 : %q", c)
		}
	}
	reminder := smsText(KindReminder, "Bistro", []dueReward{r}, location("Europe/Paris"))
	if reminder != "Bistro : votre récompense arrive à sa fin : Crème brulée offerte (jusqu'au 08/06). A bientot !" {
		t.Fatalf("rappel = %q", reminder)
	}
	if strings.Contains(text+reminder, "http") {
		t.Fatal("le SMS ne doit contenir aucun lien")
	}
	if len([]rune(text)) > 160 || len([]rune(reminder)) > 160 {
		t.Fatalf("un segment : %d et %d caractères", len([]rune(text)), len([]rune(reminder)))
	}
}

func TestMobile(t *testing.T) {
	if got := mobile("06 12 34 56 78"); got != "+33612345678" {
		t.Errorf("mobile = %q", got)
	}
	if got := mobile("+33 7 81 23 45 67"); got != "+33781234567" {
		t.Errorf("mobile 07 = %q", got)
	}
	if got := mobile("01 23 45 67 89"); got != "" {
		t.Errorf("fixe = %q, want vide", got)
	}
	if got := mobile("abc"); got != "" {
		t.Errorf("invalide = %q", got)
	}
}

func TestRun_AnnouncementByEmailGroupsRewards(t *testing.T) {
	st := &fakeStore{due: map[string][]dueReward{KindAnnouncement: {reward("1", "c1"), reward("2", "c1"), reward("3", "c2")}}}
	m := &fakeMail{}
	res, err := newTestService(st, m, nil).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Sent != 2 || len(m.to) != 2 {
		t.Fatalf("res = %+v, mails = %v", res, m.to)
	}
	if got := st.recorded[0].RewardIDs; strings.Join(got, ",") != "1,2" {
		t.Fatalf("regroupement = %v", got)
	}
	if st.recorded[0].Channel != ChannelEmail || st.recorded[0].Status != StatusPending || st.finished[1] != StatusSent {
		t.Fatalf("ligne = %+v, statut final = %v", st.recorded[0], st.finished)
	}
	d := m.data[0]
	if len(d.Rewards) != 2 || d.Title != "Merci, Camille !" || !strings.HasPrefix(d.UnsubscribeURL, "https://scannorder.welloresto.fr/stop/") {
		t.Fatalf("e-mail = %+v", d)
	}
}

func TestRun_SMSOnlyWhenEnabledAndMobile(t *testing.T) {
	withSMS := reward("1", "c1")
	withSMS.SMSEnabled, withSMS.MerchantSMS = true, true
	landline := reward("2", "c2")
	landline.SMSEnabled, landline.MerchantSMS, landline.Phone = true, true, "03 87 00 00 00"
	merchantOff := reward("3", "c3")
	merchantOff.SMSEnabled, merchantOff.MerchantSMS = true, false
	st := &fakeStore{due: map[string][]dueReward{KindAnnouncement: {withSMS, landline, merchantOff}}}
	m, sms := &fakeMail{}, &fakeSMS{}
	res, err := newTestService(st, m, sms).Run(context.Background())
	if err != nil || res.Sent != 3 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if len(sms.phones) != 1 || sms.phones[0] != "+33612345678" || len(m.to) != 2 {
		t.Fatalf("SMS = %v, mails = %v", sms.phones, m.to)
	}
	if st.recorded[0].Channel != ChannelSMS || st.recorded[1].Channel != ChannelEmail || st.recorded[2].Channel != ChannelEmail {
		t.Fatalf("canaux = %+v", st.recorded)
	}
}

func TestRun_SkipsWithoutConsentOrContact(t *testing.T) {
	noConsent := reward("1", "c1")
	noConsent.Consent = false
	platform := reward("2", "c2")
	platform.Brand = "UBER_EATS"
	staff := reward("3", "c3")
	staff.StaffEmail = true
	st := &fakeStore{due: map[string][]dueReward{KindAnnouncement: {noConsent, platform, staff}}}
	m := &fakeMail{}
	res, err := newTestService(st, m, nil).Run(context.Background())
	if err != nil || res.Skipped != 3 || len(m.to) != 0 {
		t.Fatalf("res = %+v, err = %v, mails = %v", res, err, m.to)
	}
	got := []string{st.recorded[0].Status, st.recorded[1].Status, st.recorded[2].Status}
	want := []string{StatusSkippedNoConsent, StatusSkippedNoConsent, StatusSkippedNoContact}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("statuts = %v, want %v", got, want)
	}
}

func TestRun_ReminderWaitsForFrequencyCapAndHours(t *testing.T) {
	st := &fakeStore{due: map[string][]dueReward{KindReminder: {reward("1", "c1")}}, recent: true}
	m := &fakeMail{}
	res, err := newTestService(st, m, nil).Run(context.Background())
	if err != nil || res != (RunResult{}) || len(st.recorded) != 0 {
		t.Fatalf("plafond : res = %+v, lignes = %v", res, st.recorded)
	}
	st.recent = false
	svc := newTestService(st, m, nil)
	svc.now = func() time.Time { return time.Date(2026, 3, 15, 13, 0, 0, 0, time.UTC) } // dimanche
	if res, _ := svc.Run(context.Background()); res != (RunResult{}) || len(st.recorded) != 0 {
		t.Fatalf("dimanche : res = %+v", res)
	}
	if res, _ := newTestService(st, m, nil).Run(context.Background()); res.Sent != 1 || m.data[0].Subject != "Votre récompense chez Bistro Martin arrive à sa fin" {
		t.Fatalf("rappel : res = %+v, mails = %+v", res, m.data)
	}
}

func TestRun_FailedSendIsNotRetried(t *testing.T) {
	st := &fakeStore{due: map[string][]dueReward{KindAnnouncement: {reward("1", "c1")}}}
	m := &fakeMail{err: errors.New("brevo down")}
	res, err := newTestService(st, m, nil).Run(context.Background())
	if err != nil || res.Failed != 1 || st.finished[1] != StatusFailed {
		t.Fatalf("res = %+v, err = %v, final = %v", res, err, st.finished)
	}
}

func TestRun_NotConfigured(t *testing.T) {
	svc := newTestService(&fakeStore{}, &fakeMail{}, nil)
	svc.baseURL = ""
	if _, err := svc.Run(context.Background()); !IsConfigError(err) {
		t.Fatalf("err = %v", err)
	}
	if _, err := newTestService(&fakeStore{}, nil, nil).Run(context.Background()); !IsConfigError(err) {
		t.Fatalf("sans moyen d'envoi : err = %v", err)
	}

	// SMS seuls (pas d'adresse ScanNOrder) : le SMS n'a pas besoin de lien,
	// l'e-mail reste impossible.
	withSMS := reward("1", "c1")
	withSMS.SMSEnabled, withSMS.MerchantSMS = true, true
	st := &fakeStore{due: map[string][]dueReward{KindAnnouncement: {withSMS, reward("2", "c2")}}}
	sms := &fakeSMS{}
	smsOnly := newTestService(st, &fakeMail{}, sms)
	smsOnly.baseURL = ""
	res, err := smsOnly.Run(context.Background())
	if err != nil || res.Sent != 1 || res.Skipped != 1 || len(sms.phones) != 1 || st.recorded[1].Status != StatusSkippedNoContact {
		t.Fatalf("SMS seuls : res = %+v, err = %v, lignes = %+v", res, err, st.recorded)
	}
}

func TestSaveSettingsValidates(t *testing.T) {
	st := &fakeStore{}
	svc := newTestService(st, &fakeMail{}, nil)
	if _, err := svc.SaveSettings(context.Background(), "212", Settings{ReminderDaysBefore: 0}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("0 jour : err = %v", err)
	}
	if _, err := svc.SaveSettings(context.Background(), "212", Settings{ReminderDaysBefore: 31}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("31 jours : err = %v", err)
	}
	if _, err := svc.SaveSettings(context.Background(), "212", Settings{SMSEnabled: true, ReminderDaysBefore: 7}); err != nil || st.saved == nil || !st.saved.SMSEnabled {
		t.Fatalf("err = %v, saved = %+v", err, st.saved)
	}
}

func TestOptOutAndUndo(t *testing.T) {
	st := &fakeStore{tokenInfo: &tokenInfo{MerchantID: "212", MerchantName: "Bistro", CustomerID: "c1", Consent: true}}
	svc := newTestService(st, &fakeMail{}, nil)
	token := "AbCdEfGhIjKlMnOpQrStUv"
	info, err := svc.SetOptOut(context.Background(), token, true)
	if err != nil || !info.OptedOut || st.consent["c1"] {
		t.Fatalf("désinscription : info = %+v, err = %v", info, err)
	}
	info, err = svc.SetOptOut(context.Background(), token, false)
	if err != nil || info.OptedOut || !st.consent["c1"] {
		t.Fatalf("annulation : info = %+v, err = %v", info, err)
	}
	if _, err := svc.Info(context.Background(), "x"); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("jeton invalide : err = %v", err)
	}
}
