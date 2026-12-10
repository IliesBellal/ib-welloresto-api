package order_life_cycle

import "welloresto-api/internal/models"

// orderAdvertisingConsent : consentement marketing à écrire sur la fiche
// client lors d'une commande (nil = fiche inchangée, false à la création).
// Règles : ib-welloresto-api/docs/campagnes-marketing.md § 2 et
// wello-resto-scannorder/docs/comptes-client.md § 9.4.
//
//   - client d'une plateforme (Uber Eats, Deliveroo) : jamais contactable ;
//   - retrait explicite (marketing_opt_out) : false ;
//   - opt-in explicite (advertising_consent true) : true ;
//   - sinon (false ou absent, caisse et borne par défaut) : inchangé.
func orderAdvertisingConsent(c *models.CustomerRequest, brand string) *bool {
	if models.IsMarketplaceBrand(brand) {
		return boolPtr(false)
	}
	if c.MarketingOptOut != nil && *c.MarketingOptOut {
		return boolPtr(false)
	}
	if c.AdvertisingConsent != nil && *c.AdvertisingConsent {
		return boolPtr(true)
	}
	return nil
}

func boolPtr(v bool) *bool { return &v }
