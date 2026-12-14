package misequote

// Closure is safe for customers. Never include supplier IDs, prices, or raw errors.
type Closure struct {
	Reason       string `json:"reason"`
	RefundStatus string `json:"refund_status"`
	Amount       string `json:"amount"`
	Currency     string `json:"currency"`
}
