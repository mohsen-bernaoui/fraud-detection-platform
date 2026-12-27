package main

import (
	"fmt"
	"math/rand/v2"
)

// Demo cards. The engine seeds a month of history for the same 500, using the same formulas
// (risk-engine/src/store.rs, seed_demo). Everyday traffic uses the first 400; attacks use the
// rest, so a card blocked after an attack does not spoil the everyday stream.
const (
	everydayCards = 400
	attackCards   = 100
)

var (
	countries = []string{"TN", "FR", "DE", "IT", "ES"}
	everyday  = []string{"groceries", "groceries", "groceries", "restaurants", "restaurants", "fuel", "electronics", "travel"}
)

type payment struct {
	CardToken string `json:"card_token"`
	CardLast4 string `json:"card_last4"`
	DeviceID  string `json:"device_id"`
	Category  string `json:"merchant_category"`
	Country   string `json:"country"`
	Amount    int64  `json:"amount_cents"`
}

func home(card int) string { return countries[card%len(countries)] }

func base(card int) int64 { return 2000 + int64(card*3700)%18000 }

// usual is what this card's owner would buy, give or take ten percent.
func usual(card int, random *rand.Rand) payment {
	return payment{
		CardToken: fmt.Sprintf("tok_demo_%03d", card),
		CardLast4: fmt.Sprintf("%04d", (card*7919)%10000),
		DeviceID:  fmt.Sprintf("dev_demo_%03d", card),
		Category:  everyday[random.IntN(len(everyday))],
		Country:   home(card),
		Amount:    base(card) * int64(90+random.IntN(21)) / 100,
	}
}

// abroad is a country that is not the card's own.
func abroad(card int) string { return countries[(card+2)%len(countries)] }

// nth is the card of the n-th everyday payment. Going round all of them, rather than picking at
// random, means an honest card never pays often enough to look like a burst. The step is coprime
// with the number of cards, so every card gets its turn.
func nth(n int) int { return n * 7 % everydayCards }

// unusual is an honest purchase that looks wrong: a new phone and a much bigger amount than
// usual. It gives analysts something to clear.
func unusual(card int, random *rand.Rand) payment {
	p := usual(card, random)
	p.DeviceID = fmt.Sprintf("dev_new_%08x", random.Uint32())
	p.Category, p.Amount = "electronics", 30_000+6*base(card)
	return p
}

// attack returns the payments of one scenario, in the order they are sent.
func attack(scenario string, card int, random *rand.Rand) []payment {
	switch scenario {
	case "card_testing":
		// One new device tries six stolen cards for tiny amounts.
		device := fmt.Sprintf("dev_attack_%08x", random.Uint32())
		var tries []payment
		for i := range 6 {
			p := usual(everydayCards+(card+i)%attackCards, random)
			p.DeviceID, p.Category, p.Amount = device, "electronics", int64(100+random.IntN(200))
			tries = append(tries, p)
		}
		return tries
	case "stolen_abroad":
		// The owner buys at home, then the card turns up in another country on a new device.
		card = everydayCards + card%attackCards
		device := fmt.Sprintf("dev_attack_%08x", random.Uint32())
		owner := usual(card, random)
		thief := owner
		thief.DeviceID, thief.Country, thief.Category = device, abroad(card), "electronics"
		spree := thief
		spree.Amount = 90_000
		return []payment{owner, thief, spree}
	case "spending_spree":
		// One card emptied into gift cards.
		card = everydayCards + card%attackCards
		var tries []payment
		for range 8 {
			p := usual(card, random)
			p.Category, p.Amount = "gift_cards", 15_000
			tries = append(tries, p)
		}
		return tries
	}
	return nil
}
