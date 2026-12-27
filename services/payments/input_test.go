package main

import "testing"

func TestValidate(t *testing.T) {
	good := input{CardToken: "tok_1", CardLast4: "4242", DeviceID: "dev-1", Category: "travel", Country: "TN", Amount: 1}
	if err := good.validate(); err != nil {
		t.Fatalf("good payment refused: %v", err)
	}
	for name, change := range map[string]func(*input){
		"empty token":       func(in *input) { in.CardToken = "" },
		"a whole card":      func(in *input) { in.CardLast4 = "4111111111111111" },
		"NUL in device":     func(in *input) { in.DeviceID = "dev\x00" },
		"unknown category":  func(in *input) { in.Category = "weapons" },
		"lowercase country": func(in *input) { in.Country = "tn" },
		"zero":              func(in *input) { in.Amount = 0 },
		"negative":          func(in *input) { in.Amount = -5 },
		"absurd":            func(in *input) { in.Amount = 100_000_001 },
	} {
		bad := good
		change(&bad)
		if bad.validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
