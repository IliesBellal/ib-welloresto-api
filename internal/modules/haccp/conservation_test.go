package haccp

import (
	"errors"
	"testing"

	"welloresto-api/internal/models"
)

func TestValidateComponentConservation(t *testing.T) {
	days := func(v int) *int { return &v }
	temp := func(v float64) *float64 { return &v }

	cases := map[string]struct {
		req  UpdateComponentConservationRequest
		want error
	}{
		"tout vide":              {UpdateComponentConservationRequest{ConservationType: "froid"}, nil},
		"complet":                {UpdateComponentConservationRequest{days(3), "congele", temp(-20), temp(-18)}, nil},
		"jour même":              {UpdateComponentConservationRequest{ConservationDays: days(0), ConservationType: "sec"}, nil},
		"une seule température":  {UpdateComponentConservationRequest{ConservationType: "ambiant", StorageTempMax: temp(4)}, nil},
		"type absent":            {UpdateComponentConservationRequest{}, models.ErrInvalidConservation},
		"type inconnu":           {UpdateComponentConservationRequest{ConservationType: "tiede"}, models.ErrInvalidConservation},
		"jours négatifs":         {UpdateComponentConservationRequest{ConservationDays: days(-1), ConservationType: "froid"}, models.ErrInvalidConservation},
		"trop de jours":          {UpdateComponentConservationRequest{ConservationDays: days(3651), ConservationType: "froid"}, models.ErrInvalidConservation},
		"température impossible": {UpdateComponentConservationRequest{ConservationType: "froid", StorageTempMax: temp(400)}, models.ErrInvalidConservation},
		"min plus haut que max":  {UpdateComponentConservationRequest{ConservationType: "froid", StorageTempMin: temp(5), StorageTempMax: temp(2)}, models.ErrTemperatureZoneInvalidRange},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := validateComponentConservation(tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
