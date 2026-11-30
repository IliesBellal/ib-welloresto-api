package loyaltymessages

import (
	"fmt"
	"strings"
	"time"

	"welloresto-api/internal/infrastructure/mailer"
)

// location : fuseau de l'établissement, Europe/Paris par défaut.
func location(timezone string) *time.Location {
	if loc, err := time.LoadLocation(strings.TrimSpace(timezone)); err == nil && strings.TrimSpace(timezone) != "" {
		return loc
	}
	if loc, err := time.LoadLocation("Europe/Paris"); err == nil {
		return loc
	}
	return time.UTC
}

// sendingHours : vrai du lundi au samedi, de SendFromHour à SendUntilHour,
// heure de l'établissement. Hors plage, le message attend le passage suivant.
func sendingHours(now time.Time, loc *time.Location) bool {
	local := now.In(loc)
	if local.Weekday() == time.Sunday {
		return false
	}
	return local.Hour() >= SendFromHour && local.Hour() < SendUntilHour
}

func euros(cents int) string {
	s := fmt.Sprintf("%d,%02d €", cents/100, cents%100)
	return s
}

// rewardLabel : « Dessert offert » (libellé de l'étape du parcours),
// « Produit offert : Tiramisu ou Panna cotta », « 5,00 € offerts »,
// « -10 % sur votre commande ».
func rewardLabel(r dueReward) string {
	if label := strings.TrimSpace(r.StepLabel); label != "" {
		return label
	}
	switch r.RewardType {
	case "fixed_discount":
		return euros(r.RewardValue) + " offerts"
	case "percent_discount":
		return fmt.Sprintf("-%d %% sur votre commande", r.RewardValue)
	default:
		names := make([]string, 0, len(r.ProductNames))
		for _, n := range r.ProductNames {
			if n = strings.TrimSpace(n); n != "" {
				names = append(names, n)
			}
		}
		switch {
		case len(names) == 0:
			return "Produit offert"
		case len(names) <= 3:
			return "Produit offert : " + strings.Join(names, " ou ")
		default:
			return "Produit offert : " + strings.Join(names[:2], ", ") + " ou un autre au choix"
		}
	}
}

// untilLabel : « jusqu'au 28/01/2027 », vide sans date de fin.
func untilLabel(expiresAt *time.Time, loc *time.Location) string {
	if expiresAt == nil {
		return ""
	}
	return "jusqu'au " + expiresAt.In(loc).Format("02/01/2006")
}

// shortUntil : « jusqu'au 28/01 » (SMS).
func shortUntil(expiresAt *time.Time, loc *time.Location) string {
	if expiresAt == nil {
		return ""
	}
	return "jusqu'au " + expiresAt.In(loc).Format("02/01")
}

// smsRewards : « Dessert offert (jusqu'au 28/01) + 5,00 € offerts ».
func smsRewards(rewards []dueReward, loc *time.Location) string {
	parts := make([]string, 0, len(rewards))
	for _, r := range rewards {
		part := rewardLabel(r)
		if until := shortUntil(r.ExpiresAt, loc); until != "" {
			part += " (" + until + ")"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " + ")
}

// smsText : texte du SMS, en GSM-7 (un segment coûte 160 caractères ; un
// caractère hors GSM-7 ferait passer tout le message en Unicode, 70
// caractères par segment).
func smsText(kind, merchantName string, rewards []dueReward, loc *time.Location, stopURL string) string {
	name := strings.TrimSpace(merchantName)
	var body string
	if kind == KindReminder {
		body = fmt.Sprintf("%s : votre récompense arrive à sa fin : %s. À bientôt !", name, smsRewards(rewards, loc))
	} else {
		body = fmt.Sprintf("%s : merci ! À votre prochaine visite : %s.", name, smsRewards(rewards, loc))
	}
	return gsm7(body + " Stop : " + stopURL)
}

// emailContent : sujet, titre et texte de l'e-mail.
func emailContent(kind string, firstName, merchantName string, rewards []dueReward, loc *time.Location) mailer.LoyaltyMessageEmailData {
	name := strings.TrimSpace(merchantName)
	first := strings.TrimSpace(firstName)
	data := mailer.LoyaltyMessageEmailData{MerchantName: name, CustomerName: first}
	for _, r := range rewards {
		until := untilLabel(r.ExpiresAt, loc)
		if until == "" {
			until = "sans date de fin"
		}
		data.Rewards = append(data.Rewards, mailer.LoyaltyMessageReward{Label: rewardLabel(r), Until: until})
	}
	plural := len(rewards) > 1
	if kind == KindReminder {
		data.Subject = "Votre récompense chez " + name + " arrive à sa fin"
		if plural {
			data.Subject = "Vos récompenses chez " + name + " arrivent à leur fin"
		}
		data.Title = "N'oubliez pas votre récompense"
		if plural {
			data.Title = "N'oubliez pas vos récompenses"
		}
		if first != "" {
			data.Title += ", " + first
		}
		data.Sub = "Elle vous attend chez " + name
		if plural {
			data.Sub = "Elles vous attendent chez " + name
		}
		data.Body = "Elle s'applique toute seule à votre prochaine commande, au restaurant comme en ligne, avant sa date de fin."
		if plural {
			data.Body = "Elles s'appliquent toutes seules à vos prochaines commandes, au restaurant comme en ligne, avant leur date de fin."
		}
		return data
	}
	data.Subject = "Une récompense vous attend chez " + name
	if plural {
		data.Subject = "Des récompenses vous attendent chez " + name
	}
	data.Title = "Merci !"
	if first != "" {
		data.Title = "Merci, " + first + " !"
	}
	data.Sub = "À votre prochaine visite chez " + name
	data.Body = "Elle s'appliquera toute seule à votre prochaine commande, au restaurant comme en ligne."
	if plural {
		data.Body = "Elles s'appliqueront toutes seules à vos prochaines commandes, au restaurant comme en ligne."
	}
	return data
}

// gsm7Replacements : caractères courants hors de l'alphabet GSM-7.
var gsm7Replacements = strings.NewReplacer(
	"À", "A", "Â", "A", "Á", "A", "â", "a", "á", "a", "ã", "a",
	"È", "E", "Ê", "E", "Ë", "E", "ê", "e", "ë", "e",
	"Î", "I", "Ï", "I", "î", "i", "ï", "i", "í", "i",
	"Ô", "O", "Ó", "O", "ô", "o", "ó", "o", "õ", "o",
	"Û", "U", "Ù", "U", "Ú", "U", "û", "u", "ú", "u",
	"ç", "c", "œ", "oe", "Œ", "OE", "ÿ", "y",
	"’", "'", "‘", "'", "“", "\"", "”", "\"", "«", "\"", "»", "\"",
	"–", "-", "—", "-", "…", "...", " ", " ", " ", " ",
)

// gsm7Basic : alphabet GSM 03.38 de base, plus l'extension (€, [, ], …).
const gsm7Basic = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà^{}\\[~]|€"

// gsm7 remplace les caractères courants hors GSM-7 et supprime les autres
// (emojis…).
func gsm7(s string) string {
	s = gsm7Replacements.Replace(s)
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(gsm7Basic, r) {
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
