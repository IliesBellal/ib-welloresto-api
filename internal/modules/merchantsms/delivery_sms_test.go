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
	saved *bool
}

func (f *fakeDeliverySMSRepo) GetDeliverySMS(context.Context, string) (*deliverySMSRow, error) {
	return f.row, nil
}

func (f *fakeDeliverySMSRepo) SetDeliverySMSEnabled(_ context.Context, _ string, enabled bool) error {
	f.saved = &enabled
	if f.row == nil {
		f.row = &deliverySMSRow{}
	}
	f.row.Enabled = enabled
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

func TestDeliverySMS_GetWithoutSettingsIsOffWithDefaults(t *testing.T) {
	code, view := callDeliverySMS(t, &fakeDeliverySMSRepo{}, true, "")
	want := DeliverySMSView{Template: defaultTrackingTemplate, SenderName: "Wello Resto", Premium: true, SMSAvailable: true, SMSUnitPrice: 7}
	if code != http.StatusOK || view != want {
		t.Fatalf("code = %d, view = %+v, want %+v", code, view, want)
	}
}

func TestDeliverySMS_GetShowsLockedSettings(t *testing.T) {
	repo := &fakeDeliverySMSRepo{row: &deliverySMSRow{
		Enabled: true, Template: "Suivi : {tracking_url}", SenderName: "Chez Nous", SMSUnitPrice: 9,
	}}
	code, view := callDeliverySMS(t, repo, false, "")
	want := DeliverySMSView{Enabled: true, Template: "Suivi : {tracking_url}", SenderName: "Chez Nous", SMSAvailable: true, SMSUnitPrice: 9}
	if code != http.StatusOK || view != want {
		t.Fatalf("code = %d, view = %+v, want %+v", code, view, want)
	}
}

// Un nom trop long n'est pas utilisé à l'envoi : l'écran montre celui qui part.
func TestDeliverySMS_GetShowsTheSenderReallyUsed(t *testing.T) {
	repo := &fakeDeliverySMSRepo{row: &deliverySMSRow{SenderName: "Pizzeria Roma Metz"}}
	if _, view := callDeliverySMS(t, repo, true, ""); view.SenderName != "Wello Resto" {
		t.Fatalf("sender = %q, want the default sender", view.SenderName)
	}
}

func TestDeliverySMS_SaveRefusedWithoutPremium(t *testing.T) {
	repo := &fakeDeliverySMSRepo{}
	code, _ := callDeliverySMS(t, repo, false, `{"enabled":true}`)
	if code != http.StatusForbidden || repo.saved != nil {
		t.Fatalf("code = %d, saved = %v", code, repo.saved)
	}
}

func TestDeliverySMS_SaveChangesOnlyTheSwitch(t *testing.T) {
	repo := &fakeDeliverySMSRepo{row: &deliverySMSRow{Template: "Suivi : {tracking_url}", SenderName: "Chez Nous"}}
	code, view := callDeliverySMS(t, repo, true, `{"enabled":true,"template":"autre","sender_name":"Autre"}`)
	if code != http.StatusOK || repo.saved == nil || !*repo.saved || !view.Enabled {
		t.Fatalf("code = %d, saved = %v, view = %+v", code, repo.saved, view)
	}
	if view.Template != "Suivi : {tracking_url}" || view.SenderName != "Chez Nous" {
		t.Fatalf("view = %+v, text and sender must not change", view)
	}
}

func TestDeliverySMS_SaveNeedsTheSwitchValue(t *testing.T) {
	repo := &fakeDeliverySMSRepo{}
	code, _ := callDeliverySMS(t, repo, true, `{}`)
	if code != http.StatusBadRequest || repo.saved != nil {
		t.Fatalf("code = %d, saved = %v", code, repo.saved)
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

func TestSendOrderTrackingSMS_NotBlockedByGeneralSwitch(t *testing.T) {
	sender := &fakeSender{}
	repo := &fakeRepo{settings: &MarketingSettings{SMSEnabled: false, DeliverySMSEnabled: true, TrackingTemplate: "{tracking_url}", QRCode: "qr"}}
	if err := NewService(repo, sender, nil).SendOrderTrackingSMS(context.Background(), "m1", "1", "0612345678"); err != nil {
		t.Fatalf("error = %v", err)
	}
	if len(sender.sent) != 1 {
		t.Fatalf("sent = %+v, want one SMS", sender.sent)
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
