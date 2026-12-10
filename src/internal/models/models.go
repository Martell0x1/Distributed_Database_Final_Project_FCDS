package models

import "time"

// Customer represents a bank customer.
type Customer struct {
	ID        string    `db:"id" json:"id"`
	Name      string    `db:"name" json:"name"`
	Email     string    `db:"email" json:"email"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// Account represents a customer's bank account with a current balance.
type Account struct {
	ID        string    `db:"id" json:"id"`
	CustomerID string   `db:"customer_id" json:"customer_id"`
	Balance   float64   `db:"balance" json:"balance"` // backed by DECIMAL in Postgres; use shopspring/decimal in production
	Currency  string    `db:"currency" json:"currency"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// Transfer represents an atomic money transfer between two accounts.
type Transfer struct {
	ID               string    `db:"id" json:"id"`
	SourceAccountID  string    `db:"source_account_id" json:"source_account_id"`
	DestinationAccountID string `db:"destination_account_id" json:"destination_account_id"`
	Amount           float64   `db:"amount" json:"amount"`
	IdempotencyKey   string    `db:"idempotency_key" json:"idempotency_key"`
	CreatedAt        time.Time `db:"created_at" json:"created_at"`
}

// AccountTransaction represents a single ledger entry (debit or credit).
type AccountTransaction struct {
	ID         string     `db:"id" json:"id"`
	AccountID  string     `db:"account_id" json:"account_id"`
	TransferID *string    `db:"transfer_id" json:"transfer_id,omitempty"` // nullable; nil for deposits/withdrawals
	Type       string     `db:"type" json:"type"` // DEBIT | CREDIT
	Amount     float64    `db:"amount" json:"amount"`
	CreatedAt  time.Time  `db:"created_at" json:"created_at"`
}