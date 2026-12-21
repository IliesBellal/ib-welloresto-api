package bookingcore

import (
	"strings"
	"testing"
)

func TestCustomerCountedStatusesSQL(t *testing.T) {
	got := customerCountedStatusesSQL("cb.status")
	for _, status := range []string{"cancelled", "denied", "no_show", "awaiting_guarantee"} {
		if !strings.Contains(got, "'"+status+"'") {
			t.Errorf("le statut %q doit être exclu du compteur : %s", status, got)
		}
	}
	// Les alias historiques sont ramenés au vocabulaire cible avant le test :
	// une ancienne ligne CANCELED/DENIED ne doit pas être comptée.
	if !strings.Contains(got, "WHEN 'CANCELED' THEN 'cancelled'") || !strings.Contains(got, "WHEN 'DENIED' THEN 'denied'") {
		t.Errorf("statuts historiques non normalisés : %s", got)
	}
}

func TestCustomerBookingsCountSQLTargetsCustomer(t *testing.T) {
	got := CustomerBookingsCountSQL("c.customer_id")
	if !strings.Contains(got, "cb.customer_id = c.customer_id") || !strings.HasPrefix(got, "(SELECT COUNT(*) FROM bookings cb") {
		t.Errorf("sous-requête inattendue : %s", got)
	}
}
