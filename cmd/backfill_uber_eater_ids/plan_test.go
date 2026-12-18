package main

import (
	"strings"
	"testing"
)

func TestBuildPlan_OneEaterPerCustomer(t *testing.T) {
	p := buildPlan([]link{
		{customerID: 10, eaterID: "eater-a"},
		{customerID: 11, eaterID: "eater-a"}, // 2 fiches, même convive : à fusionner ensuite
		{customerID: 12, eaterID: "eater-b"},
	})
	if len(p.assign) != 3 || p.assign[10] != "eater-a" || p.assign[11] != "eater-a" || p.assign[12] != "eater-b" {
		t.Fatalf("assign = %v", p.assign)
	}
	if len(p.ambiguous) != 0 || len(p.tooLong) != 0 {
		t.Fatalf("rien d'ambigu attendu : %v %v", p.ambiguous, p.tooLong)
	}
}

func TestBuildPlan_SameEaterSeenSeveralTimesIsNotAmbiguous(t *testing.T) {
	// La même commande relue par plusieurs webhooks : même fiche, même convive.
	p := buildPlan([]link{
		{customerID: 10, eaterID: "eater-a"},
		{customerID: 10, eaterID: "eater-a"},
	})
	if p.assign[10] != "eater-a" || len(p.ambiguous) != 0 {
		t.Fatalf("assign=%v ambiguous=%v", p.assign, p.ambiguous)
	}
}

func TestBuildPlan_SeveralEatersOnOneCustomerWritesNothing(t *testing.T) {
	p := buildPlan([]link{
		{customerID: 10, eaterID: "eater-b"},
		{customerID: 10, eaterID: "eater-a"},
	})
	if _, ok := p.assign[10]; ok {
		t.Fatal("une fiche à deux convives ne doit rien recevoir")
	}
	got := p.ambiguous[10]
	if len(got) != 2 || got[0] != "eater-a" || got[1] != "eater-b" {
		t.Fatalf("ambiguous = %v (triés attendus)", got)
	}
}

func TestBuildPlan_TooLongIDIsReportedNotWritten(t *testing.T) {
	long := strings.Repeat("x", maxBrandIDLen+1)
	exact := strings.Repeat("y", maxBrandIDLen)
	p := buildPlan([]link{{customerID: 1, eaterID: long}, {customerID: 2, eaterID: exact}})
	if _, ok := p.assign[1]; ok || p.tooLong[1] != long {
		t.Fatalf("trop long : assign=%v tooLong=%v", p.assign, p.tooLong)
	}
	if p.assign[2] != exact {
		t.Fatal("un identifiant de la longueur exacte de la colonne doit passer")
	}
}

func TestBuildPlan_IgnoresIncompleteLinks(t *testing.T) {
	p := buildPlan([]link{{customerID: 0, eaterID: "a"}, {customerID: 5, eaterID: ""}})
	if len(p.assign)+len(p.ambiguous)+len(p.tooLong) != 0 {
		t.Fatalf("lien incomplet ignoré attendu : %+v", p)
	}
}
