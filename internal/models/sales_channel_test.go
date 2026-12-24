package models

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestChannelListHasChannel(t *testing.T) {
	cases := []struct {
		name, list, channel string
		want                bool
	}{
		{"liste vide = tous les canaux", "", ChannelKiosk, true},
		{"liste d'espaces = tous les canaux", "  ", ChannelPOS, true},
		{"canal inconnu de l'appelant : rien n'est filtré", "KIOSK", "", true},
		{"canal présent", "POS KIOSK", ChannelKiosk, true},
		{"canal seul", "SNO", ChannelSNO, true},
		{"canal absent", "POS KIOSK", ChannelSNO, false},
		{"canal absent, un seul jeton", "KIOSK", ChannelPOS, false},
		{"casse ignorée", "pos kiosk", ChannelKiosk, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ChannelListHasChannel(c.list, c.channel); got != c.want {
				t.Fatalf("ChannelListHasChannel(%q, %q) = %v, want %v", c.list, c.channel, got, c.want)
			}
		})
	}
}

func TestNormalizeChannels(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
		err  bool
	}{
		{"nil = tous les canaux", nil, "", false},
		{"vide = tous les canaux", []string{}, "", false},
		{"jetons vides ignorés", []string{" ", ""}, "", false},
		{"un canal", []string{"kiosk"}, "KIOSK", false},
		{"ordre canonique et doublons", []string{"SNO", "POS", "sno"}, "POS SNO", false},
		{"les trois canaux = tous les canaux", []string{"KIOSK", "SNO", "POS"}, "", false},
		{"espaces autour", []string{" pos "}, "POS", false},
		{"canal inconnu", []string{"POS", "WEB"}, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NormalizeChannels(c.in)
			if (err != nil) != c.err {
				t.Fatalf("NormalizeChannels(%v) error = %v, want error %v", c.in, err, c.err)
			}
			if got != c.want {
				t.Fatalf("NormalizeChannels(%v) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestSplitChannels(t *testing.T) {
	if got := SplitChannels(""); got != nil {
		t.Fatalf("SplitChannels(\"\") = %v, want nil", got)
	}
	if got := SplitChannels(" "); got != nil {
		t.Fatalf("SplitChannels(\" \") = %v, want nil", got)
	}
	if got, want := SplitChannels("POS KIOSK"), []string{"POS", "KIOSK"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitChannels = %v, want %v", got, want)
	}
}

// Le canal se déduit du point d'entrée : un client ne peut pas le choisir en
// l'envoyant dans le corps du pricing.
func TestPricingRequest_ChannelIsNeverReadFromJSON(t *testing.T) {
	var req PricingRequest
	if err := json.Unmarshal([]byte(`{"merchant_id":"42","channel":"KIOSK","Channel":"SNO"}`), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.Channel != "" {
		t.Fatalf("Channel = %q, want empty (never read from the body)", req.Channel)
	}
	out, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(out, &raw); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	for _, k := range []string{"channel", "Channel"} {
		if _, ok := raw[k]; ok {
			t.Fatalf("Channel must not be serialized, found key %q in %s", k, out)
		}
	}
}
