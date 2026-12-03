package printers

import (
	"errors"
	"testing"

	"welloresto-api/internal/models"
)

func TestLabelFormatValidation(t *testing.T) {
	ip := "192.168.1.50"
	str := func(s string) *string { return &s }
	cases := []struct {
		name   string
		format *string
		ok     bool
	}{
		{"absent", nil, true},
		{"zpl", str("zpl"), true},
		{"image", str("image"), true},
		{"brother", str("brother_ql_29x90"), true},
		{"unknown", str("brother_ql_62"), false},
		{"empty", str(""), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			create := (&CreatePrinterRequest{
				Name: "HACCP", ConnectionType: "wifi", IPAddress: &ip,
				Role: RoleLabelHaccp, LabelFormat: tc.format,
			}).Validate()
			update := (&UpdatePrinterRequest{LabelFormat: tc.format}).Validate()
			for _, err := range []error{create, update} {
				if tc.ok && err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !tc.ok && !errors.Is(err, models.ErrInvalidInput) {
					t.Fatalf("expected ErrInvalidInput, got %v", err)
				}
			}
		})
	}
}

func TestLanguageUnaffectedByLabelFormat(t *testing.T) {
	// Older apps reject the whole printer list on an unknown language.
	if got := languageForRole(RoleLabelHaccp); got != "zpl" {
		t.Fatalf("expected zpl, got %s", got)
	}
}
