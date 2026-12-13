// Package bank implements the RoachBank business operations. Every write runs
// through database.ExecuteTx (automatic retries) and is keyed by a client
// supplied idempotency key, so a request can be resent any number of times —
// by the client, or by the retry loop after an ambiguous commit — and takes
// effect exactly once.
package bank

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/martell0x1/goroach/internal/database"
	"github.com/martell0x1/goroach/internal/models"
)

var (
	ErrNotFound            = errors.New("not found")
	ErrValidation          = errors.New("validation failed")
	ErrInsufficientFunds   = errors.New("insufficient funds")
	ErrAccountInactive     = errors.New("account is not active")
	ErrCurrencyMismatch    = errors.New("accounts use different currencies")
	ErrEmailTaken          = errors.New("email already registered")
	ErrIdempotencyMismatch = errors.New("idempotency key was already used with a different request")
)

var (
	amountRe   = regexp.MustCompile(`^[0-9]{1,15}(\.[0-9]{1,4})?$`)
	uuidRe     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
)

type Service struct {
	DB *pgxpool.Pool
}

func validationErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrValidation, fmt.Sprintf(format, args...))
}

func validAmount(a string) error {
	if !amountRe.MatchString(a) || strings.Trim(strings.ReplaceAll(a, ".", ""), "0") == "" {
		return validationErr("amount must be a positive decimal with at most 4 fraction digits, got %q", a)
	}
	return nil
}

func validID(field, id string) error {
	if !uuidRe.MatchString(id) {
		return validationErr("%s must be a UUID", field)
	}
	return nil
}

func validKey(key string) error {
	if key == "" || len(key) > 200 {
		return validationErr("an Idempotency-Key header (1-200 chars) is required")
	}
	return nil
}

// idFromKey derives a deterministic UUID from an idempotency key, so inserting
// the same logical entity twice collides on the primary key instead of
// creating a duplicate. The random-looking output keeps inserts spread over
// the keyspace like gen_random_uuid().
func idFromKey(kind, key string) string {
	h := sha256.Sum256([]byte(kind + "\x00" + key))
	h[6] = (h[6] & 0x0f) | 0x40
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func uniqueViolation(err error) (constraint string, ok bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName, true
	}
	return "", false
}

// isCheckViolation reports a CHECK failure; in a transfer the only CHECK that
// can fire after input validation is accounts_balance_non_negative.
func isCheckViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514"
}

func fkViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// ---------------------------------------------------------------- customers

const customerCols = `id::STRING, full_name, email, phone, created_at, updated_at`

func scanCustomer(row pgx.Row) (models.Customer, error) {
	var c models.Customer
	err := row.Scan(&c.ID, &c.FullName, &c.Email, &c.Phone, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

// CreateCustomer inserts a customer. With an idempotency key the row id is
// derived from the key, so a resend returns the original row (replayed=true).
func (s *Service) CreateCustomer(ctx context.Context, key, fullName, email string, phone *string) (c models.Customer, replayed bool, err error) {
	fullName, email = strings.TrimSpace(fullName), strings.ToLower(strings.TrimSpace(email))
	if fullName == "" || !strings.Contains(email, "@") {
		return c, false, validationErr("full_name and a valid email are required")
	}
	id := ""
	if key != "" {
		id = idFromKey("customer", key)
	}

	run := func() error {
		return database.ExecuteTx(ctx, s.DB, func(ctx context.Context, tx pgx.Tx) error {
			if id != "" {
				existing, err := scanCustomer(tx.QueryRow(ctx, `SELECT `+customerCols+` FROM customers WHERE id = $1`, id))
				if err == nil {
					if existing.Email != email {
						return ErrIdempotencyMismatch
					}
					c, replayed = existing, true
					return nil
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			}
			c, err = scanCustomer(tx.QueryRow(ctx, `
				INSERT INTO customers (id, full_name, email, phone)
				VALUES (COALESCE($1::UUID, gen_random_uuid()), $2, $3, $4)
				RETURNING `+customerCols,
				nullIfEmpty(id), fullName, email, phone))
			replayed = false
			return err
		})
	}

	err = run()
	if name, ok := uniqueViolation(err); ok {
		if name == "customers_pkey" {
			err = run() // lost a race against a concurrent request with the same key
		} else {
			err = ErrEmailTaken
		}
	}
	return c, replayed, err
}

func (s *Service) GetCustomer(ctx context.Context, id string) (c models.Customer, err error) {
	if err := validID("customer id", id); err != nil {
		return c, err
	}
	err = database.Retry(ctx, func(ctx context.Context) error {
		c, err = scanCustomer(s.DB.QueryRow(ctx, `SELECT `+customerCols+` FROM customers WHERE id = $1`, id))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return c, err
}

// ----------------------------------------------------------------- accounts

const accountCols = `id::STRING, customer_id::STRING, account_number, balance::STRING, currency, status, created_at, updated_at`

func scanAccount(row pgx.Row) (models.Account, error) {
	var a models.Account
	err := row.Scan(&a.ID, &a.CustomerID, &a.AccountNumber, &a.Balance, &a.Currency, &a.Status, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

func randomAccountNumber() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(9e11))
	return fmt.Sprintf("%012d", n.Int64()+1e11)
}

// CreateAccount opens an empty account; money enters through Deposit so that
// every unit of balance is backed by a ledger row.
func (s *Service) CreateAccount(ctx context.Context, key, customerID, currency string) (a models.Account, replayed bool, err error) {
	if err := validID("customer_id", customerID); err != nil {
		return a, false, err
	}
	if currency == "" {
		currency = "USD"
	}
	currency = strings.ToUpper(currency)
	if !currencyRe.MatchString(currency) {
		return a, false, validationErr("currency must be a 3-letter ISO code")
	}
	id := ""
	if key != "" {
		id = idFromKey("account", key)
	}

	for range 5 {
		number := randomAccountNumber()
		err = database.ExecuteTx(ctx, s.DB, func(ctx context.Context, tx pgx.Tx) error {
			if id != "" {
				existing, err := scanAccount(tx.QueryRow(ctx, `SELECT `+accountCols+` FROM accounts WHERE id = $1`, id))
				if err == nil {
					if existing.CustomerID != customerID || existing.Currency != currency {
						return ErrIdempotencyMismatch
					}
					a, replayed = existing, true
					return nil
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			}
			a, err = scanAccount(tx.QueryRow(ctx, `
				INSERT INTO accounts (id, customer_id, account_number, currency)
				VALUES (COALESCE($1::UUID, gen_random_uuid()), $2, $3, $4)
				RETURNING `+accountCols,
				nullIfEmpty(id), customerID, number, currency))
			replayed = false
			return err
		})
		if fkViolation(err) {
			return a, false, fmt.Errorf("customer: %w", ErrNotFound)
		}
		// account_number collision or a same-key race: try again.
		if _, ok := uniqueViolation(err); !ok {
			return a, replayed, err
		}
	}
	return a, false, err
}

func (s *Service) GetAccount(ctx context.Context, id string) (a models.Account, err error) {
	if err := validID("account id", id); err != nil {
		return a, err
	}
	err = database.Retry(ctx, func(ctx context.Context) error {
		a, err = scanAccount(s.DB.QueryRow(ctx, `SELECT `+accountCols+` FROM accounts WHERE id = $1`, id))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return a, err
}

func (s *Service) ListCustomerAccounts(ctx context.Context, customerID string) ([]models.Account, error) {
	if err := validID("customer id", customerID); err != nil {
		return nil, err
	}
	var out []models.Account
	err := database.Retry(ctx, func(ctx context.Context) error {
		rows, err := s.DB.Query(ctx, `SELECT `+accountCols+` FROM accounts WHERE customer_id = $1 ORDER BY created_at`, customerID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (models.Account, error) { return scanAccount(r) })
		return err
	})
	return out, err
}

// ------------------------------------------------------------------- ledger

const txnCols = `id::STRING, account_id::STRING, transfer_id::STRING, idempotency_key, type, amount::STRING, balance_after::STRING, created_at`

func scanTxn(row pgx.Row) (models.AccountTransaction, error) {
	var t models.AccountTransaction
	err := row.Scan(&t.ID, &t.AccountID, &t.TransferID, &t.IdempotencyKey, &t.Type, &t.Amount, &t.BalanceAfter, &t.CreatedAt)
	return t, err
}

func (s *Service) ListAccountTransactions(ctx context.Context, accountID string, limit int) ([]models.AccountTransaction, error) {
	if err := validID("account id", accountID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	var out []models.AccountTransaction
	err := database.Retry(ctx, func(ctx context.Context) error {
		rows, err := s.DB.Query(ctx, `SELECT `+txnCols+` FROM account_transactions
			WHERE account_id = $1 ORDER BY created_at DESC LIMIT $2`, accountID, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (models.AccountTransaction, error) { return scanTxn(r) })
		return err
	})
	return out, err
}

// Deposit adds money to an account.
func (s *Service) Deposit(ctx context.Context, key, accountID, amount string) (models.AccountTransaction, bool, error) {
	return s.cashMovement(ctx, key, accountID, amount, "deposit")
}

// Withdraw removes money from an account; it never drives the balance below 0.
func (s *Service) Withdraw(ctx context.Context, key, accountID, amount string) (models.AccountTransaction, bool, error) {
	return s.cashMovement(ctx, key, accountID, amount, "withdrawal")
}

func (s *Service) cashMovement(ctx context.Context, key, accountID, amount, kind string) (t models.AccountTransaction, replayed bool, err error) {
	if err := validKey(key); err != nil {
		return t, false, err
	}
	if err := validID("account id", accountID); err != nil {
		return t, false, err
	}
	if err := validAmount(amount); err != nil {
		return t, false, err
	}

	run := func() error {
		return database.ExecuteTx(ctx, s.DB, func(ctx context.Context, tx pgx.Tx) error {
			var sameRequest bool
			err := tx.QueryRow(ctx, `SELECT `+txnCols+`, (account_id = $2 AND type = $3 AND amount = $4::DECIMAL)
				FROM account_transactions WHERE idempotency_key = $1`, key, accountID, kind, amount).
				Scan(&t.ID, &t.AccountID, &t.TransferID, &t.IdempotencyKey, &t.Type, &t.Amount, &t.BalanceAfter, &t.CreatedAt, &sameRequest)
			if err == nil {
				if !sameRequest {
					return ErrIdempotencyMismatch
				}
				replayed = true
				return nil
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			replayed = false

			delta := `balance + $2::DECIMAL`
			guard := ``
			if kind == "withdrawal" {
				delta, guard = `balance - $2::DECIMAL`, ` AND balance >= $2::DECIMAL`
			}
			var balance string
			err = tx.QueryRow(ctx, `UPDATE accounts SET balance = `+delta+`, updated_at = now()
				WHERE id = $1 AND status = 'active'`+guard+` RETURNING balance::STRING`, accountID, amount).Scan(&balance)
			if errors.Is(err, pgx.ErrNoRows) {
				return explainAccount(ctx, tx, accountID)
			} else if err != nil {
				return err
			}

			t, err = scanTxn(tx.QueryRow(ctx, `
				INSERT INTO account_transactions (id, account_id, idempotency_key, type, amount, balance_after)
				VALUES ($1, $2, $3, $4, $5::DECIMAL, $6::DECIMAL)
				RETURNING `+txnCols,
				idFromKey(kind, key), accountID, key, kind, amount, balance))
			return err
		})
	}

	err = run()
	if _, ok := uniqueViolation(err); ok {
		err = run()
	}
	return t, replayed, err
}

// explainAccount turns "UPDATE matched no row" into a precise business error.
func explainAccount(ctx context.Context, tx pgx.Tx, accountID string) error {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM accounts WHERE id = $1`, accountID).Scan(&status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("account: %w", ErrNotFound)
	case err != nil:
		return err
	case status != "active":
		return ErrAccountInactive
	default:
		return ErrInsufficientFunds
	}
}

// ---------------------------------------------------------------- transfers

const transferCols = `id::STRING, idempotency_key, from_account_id::STRING, to_account_id::STRING, amount::STRING, currency, status, created_at`

func scanTransfer(row pgx.Row) (models.Transfer, error) {
	var t models.Transfer
	err := row.Scan(&t.ID, &t.IdempotencyKey, &t.FromAccountID, &t.ToAccountID, &t.Amount, &t.Currency, &t.Status, &t.CreatedAt)
	return t, err
}

// Transfer atomically moves amount from one account to another and writes the
// two ledger entries, all in one serializable transaction.
func (s *Service) Transfer(ctx context.Context, key, from, to, amount string) (t models.Transfer, replayed bool, err error) {
	if err := validKey(key); err != nil {
		return t, false, err
	}
	if err := validID("from_account_id", from); err != nil {
		return t, false, err
	}
	if err := validID("to_account_id", to); err != nil {
		return t, false, err
	}
	if strings.EqualFold(from, to) {
		return t, false, validationErr("cannot transfer to the same account")
	}
	if err := validAmount(amount); err != nil {
		return t, false, err
	}
	transferID := idFromKey("transfer", key)

	run := func() error {
		return database.ExecuteTx(ctx, s.DB, func(ctx context.Context, tx pgx.Tx) error {
			// 1. Idempotency: has this key already been applied?
			var sameRequest bool
			err := tx.QueryRow(ctx, `SELECT `+transferCols+`,
					(from_account_id = $2 AND to_account_id = $3 AND amount = $4::DECIMAL)
				FROM transfers WHERE idempotency_key = $1`, key, from, to, amount).
				Scan(&t.ID, &t.IdempotencyKey, &t.FromAccountID, &t.ToAccountID, &t.Amount, &t.Currency, &t.Status, &t.CreatedAt, &sameRequest)
			if err == nil {
				if !sameRequest {
					return ErrIdempotencyMismatch
				}
				replayed = true
				return nil
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			replayed = false

			// 2. Debit, credit, transfer row and both ledger rows in ONE
			// statement. Row locks are taken by the UPDATE and held only for
			// this statement plus COMMIT, which keeps contention on hot
			// accounts low. A negative balance is rejected by the
			// accounts_balance_non_negative CHECK, aborting the statement.
			rows, err := tx.Query(ctx, transferSQL, transferID, from, to, amount, key)
			if isCheckViolation(err) {
				return ErrInsufficientFunds
			} else if err != nil {
				return err
			}
			type acct struct {
				currency, status string
			}
			accts := map[string]acct{}
			for rows.Next() {
				var id string
				var a acct
				if err := rows.Scan(&id, &a.currency, &a.status, &t.CreatedAt, &t.Amount); err != nil {
					rows.Close()
					return err
				}
				accts[strings.ToLower(id)] = a
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				if isCheckViolation(err) {
					return ErrInsufficientFunds
				}
				return err
			}

			// 3. Business rules; returning an error rolls everything back.
			src, okFrom := accts[strings.ToLower(from)]
			dst, okTo := accts[strings.ToLower(to)]
			switch {
			case !okFrom:
				return fmt.Errorf("from account: %w", ErrNotFound)
			case !okTo:
				return fmt.Errorf("to account: %w", ErrNotFound)
			case src.status != "active" || dst.status != "active":
				return ErrAccountInactive
			case src.currency != dst.currency:
				return ErrCurrencyMismatch
			}
			t = models.Transfer{
				ID: transferID, IdempotencyKey: key, FromAccountID: strings.ToLower(from), ToAccountID: strings.ToLower(to),
				Amount: t.Amount, Currency: src.currency, Status: "completed", CreatedAt: t.CreatedAt,
			}
			return nil
		})
	}

	err = run()
	if _, ok := uniqueViolation(err); ok {
		err = run() // a concurrent request with the same key committed first
	}
	return t, replayed, err
}

const transferSQL = `
WITH upd AS (
    UPDATE accounts
    SET balance = CASE WHEN id = $2 THEN balance - $4::DECIMAL ELSE balance + $4::DECIMAL END,
        updated_at = now()
    WHERE id IN ($2, $3)
    RETURNING id, balance, currency, status
),
src AS (SELECT * FROM upd WHERE id = $2),
dst AS (SELECT * FROM upd WHERE id = $3),
t AS (
    INSERT INTO transfers (id, idempotency_key, from_account_id, to_account_id, amount, currency)
    SELECT $1, $5, $2, $3, $4::DECIMAL, src.currency FROM src, dst
    RETURNING id, amount, created_at
),
l AS (
    INSERT INTO account_transactions (account_id, transfer_id, type, amount, balance_after)
    SELECT src.id, t.id, 'debit', $4::DECIMAL, src.balance FROM src, t
    UNION ALL
    SELECT dst.id, t.id, 'credit', $4::DECIMAL, dst.balance FROM dst, t
    RETURNING 1
)
SELECT upd.id::STRING, upd.currency, upd.status,
       COALESCE((SELECT created_at FROM t), now()), COALESCE((SELECT amount::STRING FROM t), '')
FROM upd`

func (s *Service) GetTransfer(ctx context.Context, id string) (t models.Transfer, err error) {
	if err := validID("transfer id", id); err != nil {
		return t, err
	}
	err = database.Retry(ctx, func(ctx context.Context) error {
		t, err = scanTransfer(s.DB.QueryRow(ctx, `SELECT `+transferCols+` FROM transfers WHERE id = $1`, id))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return t, err
}

// -------------------------------------------------------------- cluster info

// Stats computes global totals in a single statement (one consistent MVCC
// snapshot), which is how the load tests verify that no money was lost or
// duplicated while nodes were failing.
func (s *Service) Stats(ctx context.Context) (st models.BankStats, err error) {
	err = database.Retry(ctx, func(ctx context.Context) error {
		return s.DB.QueryRow(ctx, `
			WITH b AS (SELECT count(*) AS n, COALESCE(sum(balance), 0) AS total FROM accounts),
			     l AS (SELECT COALESCE(sum(amount) FILTER (WHERE type = 'deposit'), 0) AS dep,
			                  COALESCE(sum(amount) FILTER (WHERE type = 'withdrawal'), 0) AS wd
			           FROM account_transactions WHERE transfer_id IS NULL)
			SELECT (SELECT count(*) FROM customers), b.n, (SELECT count(*) FROM transfers),
			       b.total::STRING, l.dep::STRING, l.wd::STRING, b.total = l.dep - l.wd
			FROM b, l`).
			Scan(&st.Customers, &st.Accounts, &st.Transfers, &st.TotalBalance, &st.TotalDeposits, &st.TotalWithdrawals, &st.Consistent)
	})
	return st, err
}

type NodeInfo struct {
	NodeID  int    `json:"node_id"`
	Address string `json:"address"`
	IsLive  bool   `json:"is_live"`
	Ranges  int    `json:"ranges"`
	Leases  int    `json:"leases"`
}

type ClusterInfo struct {
	GatewayNode int        `json:"gateway_node"`
	Nodes       []NodeInfo `json:"nodes"`
}

// Cluster reports which node served this request and each node's liveness,
// replica count and leaseholder count.
func (s *Service) Cluster(ctx context.Context) (ci ClusterInfo, err error) {
	err = database.Retry(ctx, func(ctx context.Context) error {
		conn, err := s.DB.Acquire(ctx)
		if err != nil {
			return err
		}
		defer conn.Release()
		if err := conn.QueryRow(ctx, `SELECT crdb_internal.node_id()`).Scan(&ci.GatewayNode); err != nil {
			return err
		}
		rows, err := conn.Query(ctx, `SELECT n.node_id, n.address, COALESCE(l.membership = 'active' AND n.is_live, false), n.ranges, n.leases
			FROM crdb_internal.gossip_nodes n LEFT JOIN crdb_internal.gossip_liveness l USING (node_id)
			ORDER BY n.node_id`)
		if err != nil {
			return err
		}
		ci.Nodes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (NodeInfo, error) {
			var n NodeInfo
			err := r.Scan(&n.NodeID, &n.Address, &n.IsLive, &n.Ranges, &n.Leases)
			return n, err
		})
		return err
	})
	return ci, err
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
