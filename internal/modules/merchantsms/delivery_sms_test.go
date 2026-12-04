package merchantsms

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"welloresto-api/internal/middleware"
	"welloresto-api/internal/modules/auth"
)

type fakeDeliverySMSRepo struct {
	row   *deliverySMSRow
	saved *DeliverySMSSettings
}

func (f *fakeDeliverySMSRepo) GetDeliverySMS(context.Context, string) (*deliverySMSRow, error) {
	return f.row, nil
}

func (f *fakeDeliverySMSRepo) SaveDeliverySMS(_ context.Context, _ string, settings DeliverySMSSettings) error {
	f.saved = &settings
	f.row = &deliverySMSRow{DeliverySMSSettings: settings, SMSEnabled: true}
	return nil
}

func callDeliverySMS(t *testing.T, repo *fakeDeliverySMSRepo, premium bool, body string) (int, DeliverySMSView) {
	t.Helper()
	h := NewDeliverySMSHandler(repo)
	method, call := http.MethodGet, h.Get
	if body != "" {
		method, call = http.MethodPut, h.Save
	}
	req := httptest.NewRequest(method, "/pos/settings/delivery_sms", strings.NewReader(body))
	req = req.WithContext(middleware.WithUser(req.Context(), &auth.UserLoginRow{MerchantID: "m1", DeliveryEnabled: premium}))
	rec := httptest.NewRecorder()
	call(rec, req)

	var out struct {
		Data DeliverySMSView `json:"data"`
	}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("response %s: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out.Data
}

func TestDeliverySMS_GetWithoutSettingsIsOffWithDefaultText(t *testing.T) {
	code, view := callDeliverySMS(t, &fakeDeliverySMSRepo{}, true, "")
	if code != http.StatusOK || view.Enabled || view.Template != defaultTrackingTemplate || !view.Premium || !view.SMSAvailable {
		t.Fatalf("code = %d, view = %+v", code, view)
	}
}

func TestDeliverySMS_GetShowsLockedSettings(t *testing.T) {
	repo := &fakeDeliverySMSRepo{row: &deliverySMSRow{
		DeliverySMSSettings: DeliverySMSSettings{Enabled: true, Template: "Suivi : {tracking_url}", SenderName: "Chez Nous"},
	}}
	code, view := callDeliverySMS(t, repo, false, "")
	if code != http.StatusOK || view.Premium || view.SMSAvailable || !view.Enabled || view.SenderName != "Chez Nous" {
		t.Fatalf("code = %d, view = %+v", code, view)
	}
}

func TestDeliverySMS_SaveRefusedWithoutPremium(t *testing.T) {
	repo := &fakeDeliverySMSRepo{}
	code, _ := callDeliverySMS(t, repo, false, `{"enabled":true,"template":"Suivi : {tracking_url}"}`)
	if code != http.StatusForbidden || repo.saved != nil {
		t.Fatalf("code = %d, saved = %+v", code, repo.saved)
	}
}

func TestDeliverySMS_Save(t *testing.T) {
	repo := &fakeDeliverySMSRepo{}
	code, view := callDeliverySMS(t, repo, true, `{"enabled":true,"template":" Commande {order_id} : {tracking_url} ","sender_name":" Chez Nous "}`)
	want := DeliverySMSSettings{Enabled: true, Template: "Commande {order_id} : {tracking_url}", SenderName: "Chez Nous"}
	if code != http.StatusOK || repo.saved == nil || *repo.saved != want || view.DeliverySMSSettings != want {
		t.Fatalf("code = %d, saved = %+v, view = %+v", code, repo.saved, view)
	}
}

func TestDeliverySMSSettings_Valid(t *testing.T) {
	const ok = "Suivi : {tracking_url}"
	cases := []struct {
		name string
		in   DeliverySMSSettings
		want bool
	}{
		{"texte et expéditeur corrects", DeliverySMSSettings{true, ok, "Pizza 57"}, true},
		{"expéditeur vide", DeliverySMSSettings{true, ok, ""}, true},
		{"sans lien de suivi", DeliverySMSSettings{true, "Votre commande arrive", ""}, false},
		{"marqueur inconnu", DeliverySMSSettings{true, ok + " {nom}", ""}, false},
		{"texte trop long", DeliverySMSSettings{true, ok + strings.Repeat("a", 160), ""}, false},
		{"expéditeur trop long", DeliverySMSSettings{true, ok, "Pizzeria Roma"}, false},
		{"expéditeur avec accent", DeliverySMSSettings{true, ok, "Café"}, false},
		{"expéditeur sans lettre", DeliverySMSSettings{true, ok, "57000"}, false},
		{"éteint avec un ancien texte", DeliverySMSSettings{false, "Votre commande arrive", "Chez l'Ami"}, true},
	}
	for _, c := range cases {
		if got := c.in.valid(); got != c.want {
			t.Errorf("%s : valid() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSendOrderTrackingSMS_DeliverySwitchOff(t *testing.T) {
	sender := &fakeSender{}
	repo := &fakeRepo{settings: &MarketingSettings{SMSEnabled: true, DeliverySMSEnabled: false, TrackingTemplate: "{tracking_url}", QRCode: "qr"}}
	if err := NewService(repo, sender, nil).SendOrderTrackingSMS(context.Background(), "m1", "1", "0612345678"); err != nil {
		t.Fatalf("error = %v", err)
	}
	if len(sender.sent) != 0 {
		t.Fatalf("sent = %+v, want nothing", sender.sent)
	}
}

func TestSendOrderTrackingSMS_EmptyTextUsesDefault(t *testing.T) {
	sender := &fakeSender{}
	repo := &fakeRepo{settings: &MarketingSettings{SMSEnabled: true, DeliverySMSEnabled: true, QRCode: "qr"}}
	if err := NewService(repo, sender, nil).SendOrderTrackingSMS(context.Background(), "m1", "1", "0612345678"); err != nil {
		t.Fatalf("error = %v", err)
	}
	if len(sender.sent) != 1 || !strings.HasPrefix(sender.sent[0].message, "Votre commande #17 est en cours de livraison.") {
		t.Fatalf("sent = %+v", sender.sent)
	}
}
