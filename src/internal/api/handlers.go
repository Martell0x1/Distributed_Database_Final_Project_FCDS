// Package api exposes the bank service as a JSON REST API.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/martell0x1/goroach/internal/bank"
	"github.com/martell0x1/goroach/internal/database"
	"github.com/martell0x1/goroach/internal/models"
)

const requestTimeout = 25 * time.Second

type Handler struct {
	Bank *bank.Service
}

func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", h.health)
	mux.HandleFunc("GET /metrics", h.metrics)
	mux.HandleFunc("GET /cluster", h.cluster)
	mux.HandleFunc("GET /stats", h.stats)

	mux.HandleFunc("POST /customers", h.createCustomer)
	mux.HandleFunc("GET /customers/{id}", h.getCustomer)
	mux.HandleFunc("GET /customers/{id}/accounts", h.listCustomerAccounts)

	mux.HandleFunc("POST /accounts", h.createAccount)
	mux.HandleFunc("GET /accounts/{id}", h.getAccount)
	mux.HandleFunc("GET /accounts/{id}/transactions", h.listTransactions)
	mux.HandleFunc("POST /accounts/{id}/deposit", h.deposit)
	mux.HandleFunc("POST /accounts/{id}/withdraw", h.withdraw)

	mux.HandleFunc("POST /transfers", h.transfer)
	mux.HandleFunc("GET /transfers/{id}", h.getTransfer)

	return logRequests(mux)
}

// ------------------------------------------------------------------ helpers

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, bank.ErrValidation):
		status = http.StatusBadRequest
	case errors.Is(err, bank.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, bank.ErrEmailTaken), errors.Is(err, bank.ErrIdempotencyMismatch):
		status = http.StatusConflict
	case errors.Is(err, bank.ErrInsufficientFunds), errors.Is(err, bank.ErrAccountInactive),
		errors.Is(err, bank.ErrCurrencyMismatch):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, context.DeadlineExceeded), database.Classify(context.Background(), err) != database.NotRetryable:
		// Retries were exhausted: the client may safely resend with the same key.
		status = http.StatusServiceUnavailable
		w.Header().Set("Retry-After", "1")
	}
	msg := err.Error()
	if status == http.StatusInternalServerError {
		log.Printf("internal error: %v", err)
		msg = "internal error"
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeCreated answers 201 for a new resource and 200 (plus the
// Idempotent-Replayed header) when the idempotency key was already applied.
func writeCreated(w http.ResponseWriter, replayed bool, v any) {
	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
		writeJSON(w, http.StatusOK, v)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.Join(bank.ErrValidation, err)
	}
	return nil
}

func idempotencyKey(r *http.Request, bodyKey string) string {
	if k := r.Header.Get("Idempotency-Key"); k != "" {
		return k
	}
	return bodyKey
}

func reqCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), requestTimeout)
}

// Amounts may be sent as a JSON string ("12.50") or number (12.5).
type amount string

func (a *amount) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*a = amount(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*a = amount(n.String())
	return nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if rec.status >= 500 || time.Since(start) > 2*time.Second {
			log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
		}
	})
}

// ---------------------------------------------------------------- handlers

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var node int
	if err := h.Bank.DB.QueryRow(ctx, `SELECT crdb_internal.node_id()`).Scan(&node); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unhealthy", "database": "disconnected"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "healthy", "database": "connected", "gateway_node": node})
}

func (h *Handler) metrics(w http.ResponseWriter, r *http.Request) {
	ps := h.Bank.DB.Stat()
	writeJSON(w, http.StatusOK, map[string]any{
		"transactions": database.Stats(),
		"pool": map[string]any{
			"total_conns":    ps.TotalConns(),
			"idle_conns":     ps.IdleConns(),
			"acquired_conns": ps.AcquiredConns(),
			"new_conns":      ps.NewConnsCount(),
		},
	})
}

func (h *Handler) cluster(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := reqCtx(r)
	defer cancel()
	ci, err := h.Bank.Cluster(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ci)
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := reqCtx(r)
	defer cancel()
	st, err := h.Bank.Stats(ctx)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) createCustomer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FullName       string  `json:"full_name"`
		Email          string  `json:"email"`
		Phone          *string `json:"phone"`
		IdempotencyKey string  `json:"idempotency_key"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := reqCtx(r)
	defer cancel()
	c, replayed, err := h.Bank.CreateCustomer(ctx, idempotencyKey(r, body.IdempotencyKey), body.FullName, body.Email, body.Phone)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, replayed, c)
}

func (h *Handler) getCustomer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := reqCtx(r)
	defer cancel()
	c, err := h.Bank.GetCustomer(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (h *Handler) listCustomerAccounts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := reqCtx(r)
	defer cancel()
	accts, err := h.Bank.ListCustomerAccounts(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accts)
}

func (h *Handler) createAccount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CustomerID     string `json:"customer_id"`
		Currency       string `json:"currency"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := reqCtx(r)
	defer cancel()
	a, replayed, err := h.Bank.CreateAccount(ctx, idempotencyKey(r, body.IdempotencyKey), body.CustomerID, body.Currency)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, replayed, a)
}

func (h *Handler) getAccount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := reqCtx(r)
	defer cancel()
	a, err := h.Bank.GetAccount(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (h *Handler) listTransactions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := reqCtx(r)
	defer cancel()
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	txns, err := h.Bank.ListAccountTransactions(ctx, r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, txns)
}

type cashBody struct {
	Amount         amount `json:"amount"`
	IdempotencyKey string `json:"idempotency_key"`
}

func (h *Handler) deposit(w http.ResponseWriter, r *http.Request) {
	h.cash(w, r, h.Bank.Deposit)
}

func (h *Handler) withdraw(w http.ResponseWriter, r *http.Request) {
	h.cash(w, r, h.Bank.Withdraw)
}

func (h *Handler) cash(w http.ResponseWriter, r *http.Request, op func(context.Context, string, string, string) (models.AccountTransaction, bool, error)) {
	var body cashBody
	if err := decode(r, &body); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := reqCtx(r)
	defer cancel()
	t, replayed, err := op(ctx, idempotencyKey(r, body.IdempotencyKey), r.PathValue("id"), string(body.Amount))
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, replayed, t)
}

func (h *Handler) transfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FromAccountID  string `json:"from_account_id"`
		ToAccountID    string `json:"to_account_id"`
		Amount         amount `json:"amount"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := reqCtx(r)
	defer cancel()
	t, replayed, err := h.Bank.Transfer(ctx, idempotencyKey(r, body.IdempotencyKey), body.FromAccountID, body.ToAccountID, string(body.Amount))
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, replayed, t)
}

func (h *Handler) getTransfer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := reqCtx(r)
	defer cancel()
	t, err := h.Bank.GetTransfer(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}
