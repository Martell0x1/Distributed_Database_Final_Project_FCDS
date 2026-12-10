package models

import "time"

// Customer represents a bank customer.
type Customer struct {
	ID        string     `db:"id" json:"id"`
	FullName  string     `db:"full_name" json:"full_name"`
	Email     string     `db:"email" json:"email"`
	Phone     *string    `db:"phone" json:"phone,omitempty"` // nullable
	CreatedAt time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt time.Time  `db:"updated_at" json:"updated_at"`
}

// Account represents a customer's bank account with a current balance.
type Account struct {
	ID          string     `db:"id" json:"id"`
	CustomerID  string     `db:"customer_id" json:"customer_id"`
	AccountNumber string   `db:"account_number" json:"account_number"`
	Balance     float64    `db:"balance" json:"balance"` // backed by DECIMAL in Postgres; use shopspring/decimal in production
	Currency    string     `db:"currency" json:"currency"`
	Status      string     `db:"status" json:"status"`
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at" json:"updated_at"`
}

// Transfer represents an atomic money transfer between two accounts.
type Transfer struct {
	ID               string     `db:"id" json:"id"`
	FromAccountID    string     `db:"from_account_id" json:"from_account_id"`
	ToAccountID      string     `db:"to_account_id" json:"to_account_id"`
	Amount           float64    `db:"amount" json:"amount"`
	Currency         string     `db:"currency" json:"currency"`
	Status           string     `db:"status" json:"status"`
	ReferenceID      *string    `db:"reference_id" json:"reference_id,omitempty"` // nullable
	CreatedAt        time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at" json:"updated_at"`
}

// AccountTransaction represents a single ledger entry (debit or credit).
type AccountTransaction struct {
	ID          string     `db:"id" json:"id"`
	AccountID   string     `db:"account_id" json:"account_id"`
	TransferID  *string    `db:"transfer_id" json:"transfer_id,omitempty"` // nullable; nil for deposits/withdrawals
	Type        string     `db:"type" json:"type"` // debit | credit
	Amount      float64    `db:"amount" json:"amount"`
	BalanceAfter *float64  `db:"balance_after" json:"balance_after,omitempty"` // nullable
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
}
