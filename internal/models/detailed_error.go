package models

import (
	"errors"
	"strings"
)

// DetailedError enrobe une erreur sentinelle (celle qui décide du code HTTP et
// du code d'erreur) avec la liste lisible de ce qui ne va pas : « Table A12 :
// largeur 10 hors limites (40 à 300) ». errors.Is continue de reconnaître la
// sentinelle ; SendErrorJSON ajoute la liste à la réponse (champ "details").
//
// À réserver aux refus de validation portant sur les données saisies par
// l'appelant lui-même : rien de ce qui est listé ici n'est un secret serveur.
type DetailedError struct {
	Err     error
	Details []string
}

// NewDetailedError renvoie la sentinelle seule quand il n'y a aucun détail.
func NewDetailedError(sentinel error, details []string) error {
	if len(details) == 0 {
		return sentinel
	}
	return &DetailedError{Err: sentinel, Details: details}
}

func (e *DetailedError) Error() string {
	return e.Err.Error() + ": " + strings.Join(e.Details, " ; ")
}

func (e *DetailedError) Unwrap() error { return e.Err }

// ErrorDetails renvoie les détails portés par err (ou par une erreur qu'il enrobe).
func ErrorDetails(err error) []string {
	var d *DetailedError
	if errors.As(err, &d) {
		return d.Details
	}
	return nil
}
