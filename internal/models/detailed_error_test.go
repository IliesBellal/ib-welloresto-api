package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Un refus de géométrie garde son code (422, invalid_table_geometry) et porte,
// dans data.details, la liste des tables fautives.
func TestSendErrorJSON_TableGeometryCarriesDetails(t *testing.T) {
	details := []string{"Table « B2 » : largeur 10 hors limites (40 à 300)", "Table « C3 » : angle 360 hors limites (0 à 359)"}

	w := httptest.NewRecorder()
	SendErrorJSON(w, "locations", "publish_plan", NewDetailedError(ErrInvalidTableGeometry, details))

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP %d, want 422", w.Code)
	}
	var body struct {
		Data struct {
			Status  string   `json:"status"`
			Details []string `json:"details"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Status != "invalid_table_geometry" {
		t.Errorf("status %q", body.Data.Status)
	}
	if len(body.Data.Details) != 2 || body.Data.Details[0] != details[0] || body.Data.Details[1] != details[1] {
		t.Errorf("details %q", body.Data.Details)
	}
}

func TestSendErrorJSON_WithoutDetailsHasNoDetailsField(t *testing.T) {
	w := httptest.NewRecorder()
	SendErrorJSON(w, "locations", "publish_plan", ErrInvalidTableGeometry)

	var body struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body.Data["details"]; ok {
		t.Errorf("unexpected details field: %v", body.Data)
	}
}

func TestNewDetailedError(t *testing.T) {
	if got := NewDetailedError(ErrInvalidTableGeometry, nil); got != ErrInvalidTableGeometry {
		t.Errorf("no details must return the sentinel itself, got %v", got)
	}
	err := NewDetailedError(ErrInvalidTableGeometry, []string{"x"})
	if !errors.Is(err, ErrInvalidTableGeometry) {
		t.Error("errors.Is must still match the sentinel")
	}
}
