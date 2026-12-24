package openinghours

// BookingsEnabledSQL : expression SQL (booléen) « la plage accepte des
// réservations » pour la ligne hours_of_operation d'alias alias
// (docs/reservation-tables-v2.md §1). Lue par to_jsonb : sans la migration 248
// la colonne n'existe pas et toutes les plages acceptent des réservations.
// Postgres uniquement (seul moteur en production).
func BookingsEnabledSQL(alias string) string {
	return "COALESCE((to_jsonb(" + alias + ")->>'bookings_enabled')::boolean, TRUE)"
}
