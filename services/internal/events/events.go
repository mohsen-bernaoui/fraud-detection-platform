// Package events is what the services tell each other through the broker.
package events

import "time"

const (
	PaymentScoredKey = "payment.scored"
	CaseResolvedKey  = "case.resolved"
)

type Reason struct {
	Rule   string `json:"rule"`
	Detail string `json:"detail"`
	Points int32  `json:"points"`
}

// PaymentScored is published once per payment, after it is stored.
type PaymentScored struct {
	PaymentID  string    `json:"payment_id"`
	MerchantID string    `json:"merchant_id"`
	Category   string    `json:"merchant_category"`
	CardToken  string    `json:"card_token"`
	CardLast4  string    `json:"card_last4"`
	DeviceID   string    `json:"device_id"`
	Country    string    `json:"country"`
	Amount     int64     `json:"amount_cents"`
	At         time.Time `json:"at"`
	Action     string    `json:"action"`
	Score      int32     `json:"score"`
	Reasons    []Reason  `json:"reasons"`
	// Advisory only. Absent when the engine could not be asked.
	ModelRisk *int32 `json:"model_risk,omitempty"`
}

// CaseResolved carries an analyst's verdict, "fraud" or "legitimate", back to the engine.
type CaseResolved struct {
	PaymentID string `json:"payment_id"`
	CardToken string `json:"card_token"`
	DeviceID  string `json:"device_id"`
	Verdict   string `json:"verdict"`
	Analyst   string `json:"analyst"`
}
