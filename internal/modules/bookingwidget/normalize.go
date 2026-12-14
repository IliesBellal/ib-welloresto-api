package bookingwidget

import (
	"net"
	"regexp"
	"strings"
	"unicode/utf8"
)

// sourcePattern : source d'une visite (data-source du widget, utm_source…).
var sourcePattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// hostLabel : une étiquette de nom de domaine (lettres, chiffres, tirets).
var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeChannel : "widget" pour le parcours affiché dans le widget, "web"
// pour toute autre valeur.
func NormalizeChannel(channel string) string {
	if strings.EqualFold(strings.TrimSpace(channel), ChannelWidget) {
		return ChannelWidget
	}
	return ChannelWeb
}

// NormalizeSource : source en minuscules, 32 caractères [a-z0-9_-] au plus ;
// vide si invalide.
func NormalizeSource(source string) string {
	s := strings.ToLower(strings.TrimSpace(source))
	if !sourcePattern.MatchString(s) {
		return ""
	}
	return s
}

// NormalizeHost : nom de domaine seul (sans schéma, port, chemin ni
// paramètres), en minuscules ; vide si ce n'est pas un nom de domaine. Une
// adresse IP est refusée (elle peut désigner une personne).
func NormalizeHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	if i := strings.IndexAny(h, "/?#"); i >= 0 {
		h = h[:i]
	}
	if i := strings.LastIndex(h, "@"); i >= 0 {
		h = h[i+1:]
	}
	if hostOnly, _, err := net.SplitHostPort(h); err == nil {
		h = hostOnly
	}
	h = strings.TrimSuffix(h, ".")
	if h == "" || len(h) > 255 || net.ParseIP(h) != nil {
		return ""
	}
	for _, label := range strings.Split(h, ".") {
		if !hostLabel.MatchString(label) {
			return ""
		}
	}
	return h
}

// ValidColor : couleur #RRGGBB.
func ValidColor(color string) bool {
	return colorPattern.MatchString(color)
}

// normalizeSettings valide et nettoie des réglages envoyés par le
// back-office : couleur et texte vides = valeurs par défaut.
func normalizeSettings(in Settings) (Settings, error) {
	out := in
	if out.Color != nil {
		c := strings.TrimSpace(*out.Color)
		switch {
		case c == "":
			out.Color = nil
		case !ValidColor(c):
			return Settings{}, ErrInvalidColor
		default:
			c = strings.ToUpper(c)
			out.Color = &c
		}
	}
	if out.ButtonText != nil {
		t := strings.Join(strings.Fields(*out.ButtonText), " ")
		switch {
		case t == "":
			out.ButtonText = nil
		case utf8.RuneCountInString(t) > MaxButtonTextLength:
			return Settings{}, ErrInvalidButtonText
		default:
			out.ButtonText = &t
		}
	}
	switch strings.TrimSpace(out.Position) {
	case "":
		out.Position = PositionBottomRight
	case PositionBottomRight, PositionBottomLeft:
		out.Position = strings.TrimSpace(out.Position)
	default:
		return Settings{}, ErrInvalidPosition
	}
	if out.AutoOpenSeconds < 0 || out.AutoOpenSeconds > MaxAutoOpenSeconds {
		return Settings{}, ErrInvalidAutoOpen
	}
	return out, nil
}

// merchantColor : couleur de l'établissement si elle est au format #RRGGBB,
// sinon DefaultColor.
func merchantColor(color string) string {
	c := strings.TrimSpace(color)
	if ValidColor(c) {
		return strings.ToUpper(c)
	}
	return DefaultColor
}
