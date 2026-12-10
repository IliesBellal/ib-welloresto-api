package order_life_cycle

import "welloresto-api/internal/models"

// orderAdvertisingConsent : consentement marketing à écrire sur la fiche
// client lors d'une commande (nil = fiche inchangée, false à la création).
// Règles : ib-welloresto-api/docs/campagnes-marketing.md § 2.
//
//   - client d'une plateforme (Uber Eats, Deliveroo) : jamais contactable ;
//   - marketing_consent présent (le client a cliqué) : sa valeur ;
//   - ancien advertising_consent true : opt-in ;
//   - sinon (rien, ou advertising_consent false des anciennes caisses) :
//     inchangé.
func orderAdvertisingConsent(c *models.CustomerRequest, brand string) *bool {
	if models.IsMarketplaceBrand(brand) {
		return boolPtr(false)
	}
	if c.MarketingConsent != nil {
		return boolPtr(*c.MarketingConsent)
	}
	if c.AdvertisingConsent != nil && *c.AdvertisingConsent {
		return boolPtr(true)
	}
	return nil
}

func boolPtr(v bool) *bool { return &v }
