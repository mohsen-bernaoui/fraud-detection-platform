package main

import (
	"errors"
	"regexp"
	"slices"
)

var (
	identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	lastFour   = regexp.MustCompile(`^[0-9]{4}$`)
	country    = regexp.MustCompile(`^[A-Z]{2}$`)
	categories = []string{"groceries", "restaurants", "fuel", "electronics", "travel", "gift_cards", "crypto", "money_transfer"}
)

// input is what a merchant sends. A card is only ever a token and its last four digits.
type input struct {
	CardToken string `json:"card_token"`
	CardLast4 string `json:"card_last4"`
	DeviceID  string `json:"device_id"`
	Category  string `json:"merchant_category"`
	Country   string `json:"country"`
	Amount    int64  `json:"amount_cents"`
}

func (in input) validate() error {
	switch {
	case !identifier.MatchString(in.CardToken):
		return errors.New("card_token must be 1 to 64 letters, digits, - or _")
	case !lastFour.MatchString(in.CardLast4):
		return errors.New("card_last4 must be four digits")
	case !identifier.MatchString(in.DeviceID):
		return errors.New("device_id must be 1 to 64 letters, digits, - or _")
	case !slices.Contains(categories, in.Category):
		return errors.New("merchant_category is not one we know")
	case !country.MatchString(in.Country):
		return errors.New("country must be two capital letters")
	case in.Amount < 1 || in.Amount > 100_000_000:
		return errors.New("amount_cents must be between 1 and 100000000")
	}
	return nil
}
