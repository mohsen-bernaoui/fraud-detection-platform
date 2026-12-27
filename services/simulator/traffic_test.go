package main

import (
	"math/rand/v2"
	"testing"
)

func random() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

func TestEveryAttackUsesOnlyAttackCards(t *testing.T) {
	for _, scenario := range scenarios {
		for card := range 250 {
			for _, p := range attack(scenario, card, random()) {
				if p.CardToken < "tok_demo_400" || p.CardToken > "tok_demo_499" {
					t.Fatalf("%s used %s", scenario, p.CardToken)
				}
			}
		}
	}
	if attack("nonsense", 1, random()) != nil {
		t.Fatal("an unknown scenario produced payments")
	}
}

func TestEverydayTrafficGivesEveryCardItsTurn(t *testing.T) {
	seen := map[int]bool{}
	for n := range everydayCards {
		seen[nth(n)] = true
	}
	if len(seen) != everydayCards {
		t.Fatalf("%d of %d cards were used", len(seen), everydayCards)
	}
}

func TestTheScenariosHaveTheShapeTheRulesLookFor(t *testing.T) {
	testing_ := attack("card_testing", 3, random())
	cards := map[string]bool{}
	for _, p := range testing_ {
		cards[p.CardToken] = true
		if p.DeviceID != testing_[0].DeviceID {
			t.Fatal("card testing must come from one device")
		}
	}
	if len(cards) != 6 {
		t.Fatalf("%d different cards", len(cards))
	}

	stolen := attack("stolen_abroad", 3, random())
	if stolen[0].Country == stolen[1].Country || stolen[0].DeviceID == stolen[1].DeviceID {
		t.Fatal("the thief must be elsewhere, on another device")
	}

	for _, p := range attack("spending_spree", 3, random()) {
		if p.Category != "gift_cards" || p.CardToken != "tok_demo_403" {
			t.Fatalf("spree payment %+v", p)
		}
	}
}
