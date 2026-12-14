package bookingwidget

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }

func TestNormalizeHost(t *testing.T) {
	cases := map[string]string{
		"www.le-bistrot.fr":                        "www.le-bistrot.fr",
		"  WWW.Le-Bistrot.FR  ":                    "www.le-bistrot.fr",
		"https://www.le-bistrot.fr/reserver?x=1#a": "www.le-bistrot.fr",
		"le-bistrot.fr:8443":                       "le-bistrot.fr",
		"user:pass@le-bistrot.fr/path":             "le-bistrot.fr",
		"le-bistrot.fr.":                           "le-bistrot.fr",
		"localhost":                                "localhost",
		"192.168.1.10":                             "",
		"[2001:db8::1]:443":                        "",
		"":                                         "",
		"bad_host.fr":                              "",
		"-bad.fr":                                  "",
		"a..b":                                     "",
		"<script>.fr":                              "",
		strings.Repeat("a", 64) + ".fr":            "",
		"xn--bcher-kva.example":                    "xn--bcher-kva.example",
	}
	for in, want := range cases {
		if got := NormalizeHost(in); got != want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeSourceAndChannel(t *testing.T) {
	if got := NormalizeSource(" Instagram "); got != "instagram" {
		t.Fatalf("source = %q", got)
	}
	for _, bad := range []string{"", "a b", "été", strings.Repeat("x", 33)} {
		if got := NormalizeSource(bad); got != "" {
			t.Fatalf("NormalizeSource(%q) = %q, want empty", bad, got)
		}
	}
	if NormalizeChannel("WIDGET") != ChannelWidget || NormalizeChannel("widget ") != ChannelWidget {
		t.Fatal("widget channel not recognised")
	}
	for _, other := range []string{"", "web", "staff", "anything"} {
		if NormalizeChannel(other) != ChannelWeb {
			t.Fatalf("NormalizeChannel(%q) should be web", other)
		}
	}
}

func TestNormalizeSettings(t *testing.T) {
	got, err := normalizeSettings(Settings{
		Enabled:    true,
		Color:      strPtr(" #a1b2c3 "),
		ButtonText: strPtr("  Réserver   une   table  "),
		Position:   "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Color == nil || *got.Color != "#A1B2C3" {
		t.Fatalf("color = %v", got.Color)
	}
	if got.ButtonText == nil || *got.ButtonText != "Réserver une table" {
		t.Fatalf("button text = %v", got.ButtonText)
	}
	if got.Position != PositionBottomRight {
		t.Fatalf("position = %q", got.Position)
	}

	empty, err := normalizeSettings(Settings{Color: strPtr(""), ButtonText: strPtr("   "), Position: PositionBottomLeft, AutoOpenSeconds: 120})
	if err != nil || empty.Color != nil || empty.ButtonText != nil || empty.Position != PositionBottomLeft {
		t.Fatalf("empty values should mean defaults: %+v, %v", empty, err)
	}

	refusals := []struct {
		in   Settings
		want *Error
	}{
		{Settings{Color: strPtr("red")}, ErrInvalidColor},
		{Settings{Color: strPtr("#12345")}, ErrInvalidColor},
		{Settings{ButtonText: strPtr(strings.Repeat("é", 41))}, ErrInvalidButtonText},
		{Settings{Position: "top-left"}, ErrInvalidPosition},
		{Settings{AutoOpenSeconds: -1}, ErrInvalidAutoOpen},
		{Settings{AutoOpenSeconds: 121}, ErrInvalidAutoOpen},
	}
	for _, c := range refusals {
		if _, err := normalizeSettings(c.in); !errors.Is(err, c.want) {
			t.Errorf("normalizeSettings(%+v) = %v, want %v", c.in, err, c.want)
		}
	}
	// 40 caractères accentués : accepté (on compte des caractères, pas des octets).
	if _, err := normalizeSettings(Settings{ButtonText: strPtr(strings.Repeat("é", 40))}); err != nil {
		t.Fatalf("40 characters must be accepted: %v", err)
	}
}

func TestMerchantColor(t *testing.T) {
	if merchantColor("#ff8800") != "#FF8800" {
		t.Fatal("valid merchant color must be kept")
	}
	for _, bad := range []string{"", "#ff8800aa", "orange"} {
		if merchantColor(bad) != DefaultColor {
			t.Fatalf("merchantColor(%q) should fall back", bad)
		}
	}
}

func TestValidateEvent(t *testing.T) {
	ok := []Event{
		{Type: EventWidgetLoad, Slug: "bistrot", Channel: ChannelWidget, Host: "https://www.bistrot.fr/menu"},
		{Type: EventWidgetOpen, Slug: "bistrot", Channel: ChannelWidget, Detail: "button"},
		{Type: EventFormView, Slug: "bistrot", Channel: ChannelWeb, Source: "Instagram"},
		{Type: EventGuaranteeView, Slug: "bistrot", Channel: ChannelWidget},
	}
	for _, e := range ok {
		row, slug, valid := validateEvent(e)
		if !valid || slug != "bistrot" {
			t.Fatalf("event %+v should be valid", e)
		}
		if e.Type == EventWidgetLoad && row.Host != "www.bistrot.fr" {
			t.Fatalf("host not normalised: %q", row.Host)
		}
		if e.Type == EventFormView && (row.Source != "instagram" || row.Host != "") {
			t.Fatalf("web event row = %+v", row)
		}
	}
	bad := []Event{
		{Type: "page_view", Slug: "bistrot", Channel: ChannelWeb},
		{Type: EventFormView, Slug: "", Channel: ChannelWeb},
		{Type: EventFormView, Slug: "bistrot", Channel: "app"},
		{Type: EventWidgetLoad, Slug: "bistrot", Channel: ChannelWeb},
		{Type: EventWidgetOpen, Slug: "bistrot", Channel: ChannelWidget, Detail: "hover"},
		{Type: EventFormView, Slug: strings.Repeat("s", 65), Channel: ChannelWeb},
	}
	for _, e := range bad {
		if _, _, valid := validateEvent(e); valid {
			t.Fatalf("event %+v should be refused", e)
		}
	}
}

func TestEventBudget(t *testing.T) {
	now := time.Date(2026, 12, 14, 20, 0, 5, 0, time.UTC)
	b := newEventBudget()
	b.now = func() time.Time { return now }
	for i := 0; i < eventsPerMerchantPerMinute; i++ {
		if !b.allow("2") {
			t.Fatalf("event %d refused before the cap", i)
		}
	}
	if b.allow("2") {
		t.Fatal("event over the cap accepted")
	}
	if !b.allow("3") {
		t.Fatal("another merchant must have its own budget")
	}
	now = now.Add(time.Minute)
	if !b.allow("2") {
		t.Fatal("budget must reset the next minute")
	}
	var nilBudget *eventBudget
	if !nilBudget.allow("2") {
		t.Fatal("nil budget accepts everything")
	}
}

func TestSnippetsEscapeAndURLs(t *testing.T) {
	s := NewService(nil, "https://rsv-staging.onrender.com/")
	if s.scriptURL() != "https://rsv-staging.onrender.com/widget/v1.js" {
		t.Fatalf("script url = %q", s.scriptURL())
	}
	sn := s.snippets(`le"bistrot`)
	if !strings.Contains(sn.Script, `data-restaurant="le&#34;bistrot"`) {
		t.Fatalf("slug not escaped: %s", sn.Script)
	}
	if !strings.HasSuffix(sn.Inline, sn.Script) || !strings.HasPrefix(sn.Inline, "<div data-wr-booking-inline></div>") {
		t.Fatalf("inline snippet = %q", sn.Inline)
	}
	if NewService(nil, "").bookingBaseURL != "https://rsv.welloresto.fr" {
		t.Fatal("empty base url must fall back to production booking site")
	}
}
