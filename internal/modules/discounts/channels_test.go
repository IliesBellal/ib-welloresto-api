package discounts

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func decodeCreate(t *testing.T, extra string) *CreateDiscountRequest {
	t.Helper()
	var req CreateDiscountRequest
	body := `{"discount_name":"Promo","discount_desc":"desc","discount_value":10,"discount_unit":"PERCENTAGE","valid_from":"2026-12-01"}`
	if extra != "" {
		body = `{"discount_name":"Promo","discount_desc":"desc","discount_value":10,"discount_unit":"PERCENTAGE","valid_from":"2026-12-01",` + extra + `}`
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return &req
}

func TestCreateDiscountRequest_Channels(t *testing.T) {
	t.Run("absent = tous les canaux", func(t *testing.T) {
		req := decodeCreate(t, "")
		if len(req.Channels) != 0 {
			t.Fatalf("Channels = %v, want none", req.Channels)
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
	})
	t.Run("sélection valide", func(t *testing.T) {
		req := decodeCreate(t, `"channels":["POS","kiosk"]`)
		if !reflect.DeepEqual(req.Channels, []string{"POS", "kiosk"}) {
			t.Fatalf("Channels = %v", req.Channels)
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
	})
	t.Run("canal inconnu refusé", func(t *testing.T) {
		req := decodeCreate(t, `"channels":["POS","WEB"]`)
		if err := req.Validate(); !errors.Is(err, ErrInvalidChannels) {
			t.Fatalf("Validate() = %v, want ErrInvalidChannels", err)
		}
	})
}

func TestUpdateDiscountRequest_Channels(t *testing.T) {
	decode := func(body string) *UpdateDiscountRequest {
		var req UpdateDiscountRequest
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatalf("unmarshal %s: %v", body, err)
		}
		return &req
	}

	if req := decode(`{"discount_name":"x"}`); req.Channels != nil {
		t.Fatalf("clé absente : Channels = %v, want nil (inchangé)", *req.Channels)
	}
	if req := decode(`{"channels":null}`); req.Channels == nil || len(*req.Channels) != 0 {
		t.Fatalf("channels null : Channels = %v, want liste vide (tous les canaux)", req.Channels)
	}
	if req := decode(`{"channels":[]}`); req.Channels == nil || len(*req.Channels) != 0 {
		t.Fatalf("channels [] : Channels = %v, want liste vide (tous les canaux)", req.Channels)
	}
	req := decode(`{"channels":["SNO"]}`)
	if req.Channels == nil || !reflect.DeepEqual(*req.Channels, []string{"SNO"}) {
		t.Fatalf("channels [SNO] : Channels = %v", req.Channels)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := decode(`{"channels":["WEB"]}`).Validate(); !errors.Is(err, ErrInvalidChannels) {
		t.Fatalf("Validate() = %v, want ErrInvalidChannels", err)
	}
	if err := decode(`{"discount_name":"x"}`).Validate(); err != nil {
		t.Fatalf("Validate sans canaux = %v, want nil", err)
	}
}

func TestChannelsColumn(t *testing.T) {
	if v, err := channelsColumn(nil); err != nil || v != nil {
		t.Fatalf("channelsColumn(nil) = %v, %v; want nil (NULL)", v, err)
	}
	if v, err := channelsColumn([]string{"SNO", "POS", "KIOSK"}); err != nil || v != nil {
		t.Fatalf("les trois canaux = %v, %v; want nil (NULL)", v, err)
	}
	if v, err := channelsColumn([]string{"kiosk", "pos"}); err != nil || v != "POS KIOSK" {
		t.Fatalf("channelsColumn = %v, %v; want %q", v, err, "POS KIOSK")
	}
	if _, err := channelsColumn([]string{"WEB"}); !errors.Is(err, ErrInvalidChannels) {
		t.Fatalf("err = %v, want ErrInvalidChannels", err)
	}
}
