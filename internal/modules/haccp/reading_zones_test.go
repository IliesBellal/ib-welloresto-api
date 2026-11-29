package haccp

import (
	"errors"
	"reflect"
	"testing"

	"welloresto-api/internal/models"
)

func TestUniqueReadingZoneIDs_DistinctZones(t *testing.T) {
	got, err := uniqueReadingZoneIDs([]BatchReadingInput{{ZoneID: "z1"}, {ZoneID: "z2"}, {ZoneID: "z3"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []string{"z1", "z2", "z3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestUniqueReadingZoneIDs_DuplicateZoneRejected(t *testing.T) {
	_, err := uniqueReadingZoneIDs([]BatchReadingInput{{ZoneID: "z1"}, {ZoneID: "z1"}})
	if !errors.Is(err, models.ErrDuplicateTemperatureZone) {
		t.Fatalf("got %v, want ErrDuplicateTemperatureZone", err)
	}
}

func TestUniqueReadingZoneIDs_EmptyZoneRejected(t *testing.T) {
	_, err := uniqueReadingZoneIDs([]BatchReadingInput{{ZoneID: "z1"}, {ZoneID: "  "}})
	if !errors.Is(err, models.ErrTemperatureZoneReferenceInvalid) {
		t.Fatalf("got %v, want ErrTemperatureZoneReferenceInvalid", err)
	}
}
