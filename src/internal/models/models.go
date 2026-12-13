package models

import "time"

// Monetary values are carried as decimal strings end to end (DECIMAL(19,4) in
// the database) so no precision is lost to float64 rounding.

// Customer represents a bank customer.
type Customer struct {
	ID        string    `json:"id"`
	FullName  string    `json:"full_name"`
	Email     string    `json:"email"`
	Phone     *string   `json:"phone,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Account represents a customer's bank account with a current balance.
type Account struct {
	ID            string    `json:"id"`
	CustomerID    string    `json:"customer_id"`
	AccountNumber string    `json:"account_number"`
	Balance       string    `json:"balance"`
	Currency      string    `json:"currency"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Transfer represents an atomic money transfer between two accounts.
type Transfer struct {
	ID             string    `json:"id"`
	IdempotencyKey string    `json:"idempotency_key"`
	FromAccountID  string    `json:"from_account_id"`
	ToAccountID    string    `json:"to_account_id"`
	Amount         string    `json:"amount"`
	Currency       string    `json:"currency"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

// AccountTransaction is a single ledger entry.
type AccountTransaction struct {
	ID             string    `json:"id"`
	AccountID      string    `json:"account_id"`
	TransferID     *string   `json:"transfer_id,omitempty"`
	IdempotencyKey *string   `json:"idempotency_key,omitempty"`
	Type           string    `json:"type"` // debit | credit | deposit | withdrawal
	Amount         string    `json:"amount"`
	BalanceAfter   string    `json:"balance_after"`
	CreatedAt      time.Time `json:"created_at"`
}

// BankStats summarises the whole database; total_balance must always equal
// total_deposits - total_withdrawals (money is never created or destroyed by
// transfers).
type BankStats struct {
	Customers        int64  `json:"customers"`
	Accounts         int64  `json:"accounts"`
	Transfers        int64  `json:"transfers"`
	TotalBalance     string `json:"total_balance"`
	TotalDeposits    string `json:"total_deposits"`
	TotalWithdrawals string `json:"total_withdrawals"`
	Consistent       bool   `json:"consistent"`
}
