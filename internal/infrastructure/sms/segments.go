package sms

import "unicode/utf16"

// SendResult est ce que le prestataire renvoie d'un SMS accepté.
type SendResult struct {
	MessageID string
	// Segments : nombre de SMS facturés par le prestataire (smsCount chez
	// Brevo). 0 = inconnu : l'appelant l'estime avec Segments(message).
	Segments int
}

// Limites d'un segment (3GPP TS 23.038 / 23.040) : un message long est
// découpé en segments plus courts, chacun portant un en-tête de concaténation.
const (
	gsmSingleSegment  = 160
	gsmMultiSegment   = 153
	ucs2SingleSegment = 70
	ucs2MultiSegment  = 67
)

// gsmBasic : alphabet GSM 7 bits par défaut (1 septet par caractère).
var gsmBasic = runeSet("@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?" +
	"¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà")

// gsmExtended : table d'extension GSM (2 septets : échappement + caractère).
var gsmExtended = runeSet("\f^{}\\[~]|€")

func runeSet(s string) map[rune]bool {
	set := make(map[rune]bool, len(s))
	for _, r := range s {
		set[r] = true
	}
	return set
}

// Segments estime le nombre de segments d'un SMS, comme un opérateur le
// facture : 160 caractères (153 par segment au-delà) si tout le texte tient
// dans l'alphabet GSM 7 bits, sinon 70 (67 par segment) en Unicode (UCS-2).
// Un caractère de la table d'extension (€, [, ]…) compte double et n'est
// jamais coupé entre deux segments, pas plus qu'un emoji (paire UTF-16).
// Sert quand le prestataire ne renvoie pas le nombre réel ; un message vide
// compte pour 1.
func Segments(message string) int {
	units, gsm := encodedUnits(message)
	single, multi := gsmSingleSegment, gsmMultiSegment
	if !gsm {
		single, multi = ucs2SingleSegment, ucs2MultiSegment
	}

	total := 0
	for _, u := range units {
		total += u
	}
	if total <= single {
		return 1
	}

	segments, used := 1, 0
	for _, u := range units {
		if used+u > multi {
			segments++
			used = 0
		}
		used += u
	}
	return segments
}

// encodedUnits renvoie la taille de chaque caractère dans l'encodage que le
// message impose (septets GSM, ou unités UTF-16 en UCS-2) et si cet encodage
// est GSM.
func encodedUnits(message string) ([]int, bool) {
	units := make([]int, 0, len(message))
	for _, r := range message {
		switch {
		case gsmBasic[r]:
			units = append(units, 1)
		case gsmExtended[r]:
			units = append(units, 2)
		default:
			return ucs2Units(message), false
		}
	}
	return units, true
}

func ucs2Units(message string) []int {
	units := make([]int, 0, len(message))
	for _, r := range message {
		units = append(units, utf16.RuneLen(r))
	}
	return units
}
