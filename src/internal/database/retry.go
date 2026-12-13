package database

import (
	"context"
	"errors"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxAttempts    = 15
	baseBackoff    = 20 * time.Millisecond
	maxBackoff     = 2 * time.Second
	attemptTimeout = 6 * time.Second
)

// RetryReason classifies why a failed attempt is safe to run again.
type RetryReason string

const (
	NotRetryable  RetryReason = ""
	Serialization RetryReason = "serialization" // SQLSTATE 40001 (RETRY_SERIALIZABLE, RETRY_WRITE_TOO_OLD, ...)
	Ambiguous     RetryReason = "ambiguous"     // SQLSTATE 40003: commit outcome unknown
	Connection    RetryReason = "connection"    // node died / drained / network error
	Timeout       RetryReason = "timeout"       // a single attempt exceeded attemptTimeout
)

// Counters exposed on /metrics so retries are observable during stress tests.
var stats struct {
	attempts, committed, failed                      atomic.Int64
	serialization, ambiguous, connection, timeoutCnt atomic.Int64
}

type StatsSnapshot struct {
	Attempts             int64 `json:"attempts"`
	Committed            int64 `json:"committed"`
	FailedAfterRetries   int64 `json:"failed"`
	RetriesSerialization int64 `json:"retries_serialization"`
	RetriesAmbiguous     int64 `json:"retries_ambiguous"`
	RetriesConnection    int64 `json:"retries_connection"`
	RetriesTimeout       int64 `json:"retries_timeout"`
}

func Stats() StatsSnapshot {
	return StatsSnapshot{
		Attempts:             stats.attempts.Load(),
		Committed:            stats.committed.Load(),
		FailedAfterRetries:   stats.failed.Load(),
		RetriesSerialization: stats.serialization.Load(),
		RetriesAmbiguous:     stats.ambiguous.Load(),
		RetriesConnection:    stats.connection.Load(),
		RetriesTimeout:       stats.timeoutCnt.Load(),
	}
}

// Classify decides whether err is a transient failure that warrants retrying
// the whole operation. Business errors (constraint violations, not found, ...)
// are never retried.
//
// Retrying after Ambiguous / Connection errors may re-run an operation whose
// commit actually succeeded; every write in this app is keyed by an
// idempotency key, so the second run detects the first and returns its result.
func Classify(parent context.Context, err error) RetryReason {
	if err == nil || parent.Err() != nil {
		return NotRetryable
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch {
		case pgErr.Code == "40001":
			return Serialization
		case pgErr.Code == "40003":
			return Ambiguous
		case strings.HasPrefix(pgErr.Code, "08"), // connection_exception class
			pgErr.Code == "57P01", // admin_shutdown (node draining)
			pgErr.Code == "57P02", // crash_shutdown
			pgErr.Code == "57P03": // cannot_connect_now
			return Connection
		}
		return NotRetryable
	}

	if errors.Is(err, context.DeadlineExceeded) || pgconn.Timeout(err) {
		return Timeout
	}

	var netErr net.Error
	var connectErr *pgconn.ConnectError
	switch {
	case pgconn.SafeToRetry(err),
		errors.As(err, &connectErr),
		errors.As(err, &netErr),
		errors.Is(err, io.EOF),
		errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.ECONNRESET),
		errors.Is(err, syscall.ECONNREFUSED),
		errors.Is(err, syscall.EPIPE),
		errors.Is(err, pgx.ErrTxClosed),
		strings.Contains(err.Error(), "conn closed"),
		strings.Contains(err.Error(), "unexpected EOF"),
		strings.Contains(err.Error(), "broken pipe"):
		return Connection
	}
	return NotRetryable
}

// Retry runs op until it succeeds, fails with a non-retryable error, the
// attempt budget is spent, or ctx is done. Each attempt gets its own deadline
// so a request stuck on a dead node is abandoned and retried elsewhere.
// Backoff is exponential with full jitter to avoid synchronized retry storms.
func Retry(ctx context.Context, op func(ctx context.Context) error) error {
	var err error
	for attempt := 1; ; attempt++ {
		stats.attempts.Add(1)
		actx, cancel := context.WithTimeout(ctx, attemptTimeout)
		err = op(actx)
		cancel()
		if err == nil {
			stats.committed.Add(1)
			return nil
		}

		reason := Classify(ctx, err)
		if reason == NotRetryable {
			return err
		}
		if attempt >= maxAttempts {
			stats.failed.Add(1)
			log.Printf("giving up after %d attempts: %v", attempt, err)
			return err
		}
		countRetry(reason)

		backoff := baseBackoff << min(attempt-1, 10)
		backoff = time.Duration(rand.Int64N(int64(min(backoff, maxBackoff)))) + time.Millisecond
		select {
		case <-ctx.Done():
			stats.failed.Add(1)
			return errors.Join(ctx.Err(), err)
		case <-time.After(backoff):
		}
	}
}

// ExecuteTx runs fn inside a SERIALIZABLE transaction and retries the whole
// transaction on serialization conflicts and connection failures. fn must be
// safe to run more than once: it must not have side effects outside tx.
func ExecuteTx(ctx context.Context, pool *pgxpool.Pool, fn func(ctx context.Context, tx pgx.Tx) error) error {
	return Retry(ctx, func(ctx context.Context) error {
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if err != nil {
			return err
		}
		defer func() {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			_ = tx.Rollback(rctx)
		}()

		if err := fn(ctx, tx); err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
}

func countRetry(r RetryReason) {
	switch r {
	case Serialization:
		stats.serialization.Add(1)
	case Ambiguous:
		stats.ambiguous.Add(1)
	case Connection:
		stats.connection.Add(1)
	case Timeout:
		stats.timeoutCnt.Add(1)
	}
}
