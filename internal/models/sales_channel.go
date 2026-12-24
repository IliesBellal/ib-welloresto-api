package models

import (
	"fmt"
	"strings"
)

// Canaux de vente d'une commande. Le canal se déduit du point d'entrée du
// pricing (route de la caisse, de la borne ou de ScanNOrder), jamais d'une
// valeur envoyée par le client : PricingRequest.Channel n'est pas lu dans le
// JSON. Une promotion peut être limitée à certains canaux
// (discounts.discount_channels, docs/promotions-canaux.md).
const (
	ChannelPOS   = "POS"   // caisse
	ChannelKiosk = "KIOSK" // borne
	ChannelSNO   = "SNO"   // ScanNOrder
)

// AllSalesChannels : ordre canonique, utilisé pour stocker et afficher.
var AllSalesChannels = []string{ChannelPOS, ChannelKiosk, ChannelSNO}

// ChannelListHasChannel indique si une promotion limitée aux canaux de list
// (jetons séparés par des espaces) s'applique au canal donné. Une liste vide
// vaut « tous les canaux », comme un canal inconnu (appelant qui ne le précise
// pas) : dans les deux cas, rien n'est filtré.
func ChannelListHasChannel(list, channel string) bool {
	if channel == "" {
		return true
	}
	fields := strings.Fields(list)
	if len(fields) == 0 {
		return true
	}
	for _, f := range fields {
		if strings.EqualFold(f, channel) {
			return true
		}
	}
	return false
}

// NormalizeChannels valide une sélection de canaux et la met sous la forme
// stockée : jetons en majuscules, sans doublon, dans l'ordre canonique, séparés
// par des espaces. Une sélection vide ou qui contient les trois canaux donne ""
// (tous les canaux, stocké NULL). Un canal inconnu est une erreur.
func NormalizeChannels(channels []string) (string, error) {
	selected := map[string]bool{}
	for _, c := range channels {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c == "" {
			continue
		}
		known := false
		for _, k := range AllSalesChannels {
			if c == k {
				known = true
				break
			}
		}
		if !known {
			return "", fmt.Errorf("unknown sales channel %q", c)
		}
		selected[c] = true
	}
	if len(selected) == 0 || len(selected) == len(AllSalesChannels) {
		return "", nil
	}
	out := make([]string, 0, len(selected))
	for _, k := range AllSalesChannels {
		if selected[k] {
			out = append(out, k)
		}
	}
	return strings.Join(out, " "), nil
}

// SplitChannels est l'inverse de NormalizeChannels pour l'affichage : la liste
// des canaux d'une promotion, nil quand elle s'applique à tous.
func SplitChannels(list string) []string {
	fields := strings.Fields(strings.ToUpper(list))
	if len(fields) == 0 {
		return nil
	}
	return fields
}
