// Command loadtest drives the RoachBank API with concurrent traffic and checks
// the correctness guarantees the system is supposed to give:
//
//   - concurrent inserts: many customers/accounts created at once, plus races
//     where several clients insert the same email or reuse the same
//     idempotency key at the same instant;
//   - transfers: N workers move money between random accounts, resending
//     some requests with the same idempotency key (must be applied once) and
//     resending on 5xx / network errors like a real client would;
//   - per-node utilisation: SQL and KV metrics are read from every
//     CockroachDB node before and after, so the report shows how the work was
//     spread across the cluster;
//   - invariants: at the end, total money must equal total deposits and the
//     number of transfer rows must equal the number of distinct successful
//     transfer keys.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	mrand "math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	apiURLs     = flag.String("api", "http://localhost:3030", "comma-separated API base URLs (requests are round-robined)")
	numAccounts = flag.Int("accounts", 100, "number of accounts to create")
	workers     = flag.Int("workers", 32, "concurrent transfer workers")
	duration    = flag.Duration("duration", 60*time.Second, "transfer phase duration")
	initial     = flag.Int("initial", 1000, "initial deposit per account")
	dupRate     = flag.Float64("dup", 0.10, "fraction of transfers immediately resent with the same idempotency key")
	raceSize    = flag.Int("race", 20, "goroutines per same-email / same-key insertion race")
	nodeAddrs   = flag.String("nodes", "localhost:26258,localhost:26259,localhost:26260,localhost:26261", "direct CockroachDB node addresses for utilisation metrics (empty to skip)")
	hotAccounts = flag.Int("hot", 0, "if > 0, only transfer between the first N accounts (forces contention / serialization retries)")
)

var client = &http.Client{
	Timeout: 40 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        512,
		MaxIdleConnsPerHost: 512,
		IdleConnTimeout:     90 * time.Second,
	},
}

var (
	bases []string
	rr    atomic.Uint64
)

func base() string { return bases[rr.Add(1)%uint64(len(bases))] }

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type response struct {
	status   int
	replayed bool
	body     []byte
	err      error
}

func call(method, path, key string, body any) response {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, base()+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return response{err: err}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return response{status: resp.StatusCode, replayed: resp.Header.Get("Idempotent-Replayed") == "true", body: b}
}

// callIdempotent resends the same request (same key) on network errors and
// 5xx, which is safe precisely because the API is idempotent.
func callIdempotent(method, path, key string, body any, resends *atomic.Int64) response {
	var r response
	for attempt := range 8 {
		r = call(method, path, key, body)
		if r.err == nil && r.status < 500 {
			return r
		}
		if resends != nil {
			resends.Add(1)
		}
		time.Sleep(time.Duration(100*(attempt+1)) * time.Millisecond)
	}
	return r
}

func mustJSON[T any](r response, what string) T {
	var v T
	if r.err != nil || r.status >= 300 {
		log.Fatalf("%s failed: status=%d err=%v body=%s", what, r.status, r.err, r.body)
	}
	if err := json.Unmarshal(r.body, &v); err != nil {
		log.Fatalf("%s: decode: %v", what, err)
	}
	return v
}

type idObj struct {
	ID      string `json:"id"`
	Balance string `json:"balance"`
}

type stats struct {
	Customers  int64  `json:"customers"`
	Accounts   int64  `json:"accounts"`
	Transfers  int64  `json:"transfers"`
	Total      string `json:"total_balance"`
	Deposits   string `json:"total_deposits"`
	Consistent bool   `json:"consistent"`
}

func parallel(n, conc int, fn func(i int)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, conc)
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}()
	}
	wg.Wait()
}

func main() {
	flag.Parse()
	log.SetFlags(0)
	bases = strings.Split(*apiURLs, ",")
	ok := true

	nodes := strings.Split(*nodeAddrs, ",")
	if *nodeAddrs == "" {
		nodes = nil
	}
	before := readNodeMetrics(nodes)
	statsBefore := mustJSON[stats](callIdempotent("GET", "/stats", "", nil, nil), "GET /stats")
	run := uuid()[:8]

	// ------------------------------------------------ concurrent insertions
	section("Phase 1: concurrent insertions")
	t0 := time.Now()
	customers := make([]string, *numAccounts)
	accounts := make([]string, *numAccounts)
	parallel(*numAccounts, *workers, func(i int) {
		c := mustJSON[idObj](callIdempotent("POST", "/customers", run+"-cust-"+fmt.Sprint(i), map[string]any{
			"full_name": fmt.Sprintf("Load User %d", i),
			"email":     fmt.Sprintf("load-%s-%d@example.com", run, i),
		}, nil), "create customer")
		customers[i] = c.ID
		a := mustJSON[idObj](callIdempotent("POST", "/accounts", run+"-acct-"+fmt.Sprint(i),
			map[string]any{"customer_id": c.ID, "currency": "USD"}, nil), "create account")
		accounts[i] = a.ID
		mustJSON[idObj](callIdempotent("POST", "/accounts/"+a.ID+"/deposit", run+"-dep-"+fmt.Sprint(i),
			map[string]any{"amount": fmt.Sprint(*initial)}, nil), "deposit")
	})
	fmt.Printf("created %d customers + %d accounts + %d deposits concurrently (%d workers) in %s\n",
		*numAccounts, *numAccounts, *numAccounts, *workers, time.Since(t0).Round(time.Millisecond))

	ok = raceSameEmail(run) && ok
	ok = raceSameKey(run) && ok

	// ------------------------------------------------------------ transfers
	section(fmt.Sprintf("Phase 2: transfers (%d workers, %s, dup rate %.0f%%)", *workers, *duration, *dupRate*100))
	var (
		succeeded, insufficient, failed, dupOK, dupBad, resends atomic.Int64
		mu                                                      sync.Mutex
		window                                                  []time.Duration
		all                                                     []time.Duration
	)
	pool := accounts
	if *hotAccounts > 1 && *hotAccounts < len(accounts) {
		pool = accounts[:*hotAccounts]
	}

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	var wg sync.WaitGroup
	for range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				from := pool[mrand.IntN(len(pool))]
				to := pool[mrand.IntN(len(pool))]
				if from == to {
					continue
				}
				key := uuid()
				body := map[string]any{
					"from_account_id": from, "to_account_id": to,
					"amount": fmt.Sprintf("%d.%02d", 1+mrand.IntN(20), mrand.IntN(100)),
				}
				start := time.Now()
				r := callIdempotent("POST", "/transfers", key, body, &resends)
				lat := time.Since(start)
				switch {
				case r.status == http.StatusCreated:
					succeeded.Add(1)
				case r.status == http.StatusUnprocessableEntity:
					insufficient.Add(1)
					continue
				case r.status == http.StatusOK && r.replayed:
					// An earlier resend after a lost response already committed.
					succeeded.Add(1)
				default:
					failed.Add(1)
					log.Printf("transfer failed: status=%d err=%v body=%s", r.status, r.err, bytes.TrimSpace(r.body))
					continue
				}
				mu.Lock()
				window = append(window, lat)
				all = append(all, lat)
				mu.Unlock()

				if mrand.Float64() < *dupRate {
					orig := mustJSON[idObj](r, "transfer")
					d := callIdempotent("POST", "/transfers", key, body, &resends)
					var again idObj
					_ = json.Unmarshal(d.body, &again)
					if d.status == http.StatusOK && d.replayed && again.ID == orig.ID {
						dupOK.Add(1)
					} else {
						dupBad.Add(1)
						log.Printf("DUPLICATE NOT DETECTED: status=%d body=%s", d.status, d.body)
					}
				}
			}
		}()
	}

	fmt.Printf("%6s %8s %8s %8s %9s %9s %8s\n", "t(s)", "ok/s", "fail/s", "resend", "p50(ms)", "p99(ms)", "total")
	start := time.Now()
	ticker := time.NewTicker(time.Second)
	var lastOK, lastFail, lastResend int64
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
loop:
	for {
		select {
		case <-done:
			break loop
		case <-ticker.C:
			mu.Lock()
			w := window
			window = nil
			mu.Unlock()
			s, f, rs := succeeded.Load(), failed.Load(), resends.Load()
			fmt.Printf("%6.0f %8d %8d %8d %9.1f %9.1f %8d\n", time.Since(start).Seconds(),
				s-lastOK, f-lastFail, rs-lastResend, pct(w, 50), pct(w, 99), s)
			lastOK, lastFail, lastResend = s, f, rs
		}
	}
	ticker.Stop()
	elapsed := time.Since(start)

	section("Phase 2 results")
	fmt.Printf("successful transfers : %d (%.1f/s)\n", succeeded.Load(), float64(succeeded.Load())/elapsed.Seconds())
	fmt.Printf("insufficient funds   : %d (business rejection, expected)\n", insufficient.Load())
	fmt.Printf("failed               : %d\n", failed.Load())
	fmt.Printf("client resends (5xx/network, same key): %d\n", resends.Load())
	fmt.Printf("duplicate sends      : %d detected as replays, %d NOT detected\n", dupOK.Load(), dupBad.Load())
	fmt.Printf("latency p50/p95/p99/max: %.1f / %.1f / %.1f / %.1f ms\n", pct(all, 50), pct(all, 95), pct(all, 99), pct(all, 100))
	if failed.Load() > 0 || dupBad.Load() > 0 {
		ok = false
	}

	// ------------------------------------------------------------ invariants
	section("Invariant checks")
	var sum float64
	parallel(len(accounts), *workers, func(i int) {
		a := mustJSON[idObj](callIdempotent("GET", "/accounts/"+accounts[i], "", nil, nil), "get account")
		var v float64
		fmt.Sscan(a.Balance, &v)
		mu.Lock()
		sum += v
		mu.Unlock()
	})
	expected := float64(*numAccounts * *initial)
	statsAfter := mustJSON[stats](callIdempotent("GET", "/stats", "", nil, nil), "GET /stats")
	newTransfers := statsAfter.Transfers - statsBefore.Transfers

	ok = check(fmt.Sprintf("sum of test account balances = %.2f (expected %.2f)", sum, expected), fmt.Sprintf("%.2f", sum) == fmt.Sprintf("%.2f", expected)) && ok
	ok = check(fmt.Sprintf("transfer rows created = %d, successful transfer keys = %d (exactly-once)", newTransfers, succeeded.Load()), newTransfers == succeeded.Load()) && ok
	ok = check(fmt.Sprintf("global ledger consistent: total balance %s = deposits - withdrawals", statsAfter.Total), statsAfter.Consistent) && ok

	var m struct {
		Transactions map[string]int64 `json:"transactions"`
	}
	if r := call("GET", "/metrics", "", nil); r.err == nil {
		_ = json.Unmarshal(r.body, &m)
		section("Server-side transaction retries (API /metrics, cumulative)")
		keys := make([]string, 0, len(m.Transactions))
		for k := range m.Transactions {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Printf("  %-22s %d\n", k, m.Transactions[k])
		}
	}

	printNodeDelta(nodes, before, readNodeMetrics(nodes))

	if ok {
		section("RESULT: PASS")
	} else {
		section("RESULT: FAIL")
		os.Exit(1)
	}
}

// raceSameEmail fires N simultaneous inserts with the same email but different
// keys: the UNIQUE constraint must let exactly one win.
func raceSameEmail(run string) bool {
	email := fmt.Sprintf("race-%s@example.com", run)
	var created, conflict, other atomic.Int64
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i := range *raceSize {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			r := callIdempotent("POST", "/customers", fmt.Sprintf("%s-race-email-%d", run, i),
				map[string]any{"full_name": "Racer", "email": email}, nil)
			switch r.status {
			case http.StatusCreated:
				created.Add(1)
			case http.StatusConflict:
				conflict.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	close(gate)
	wg.Wait()
	return check(fmt.Sprintf("%d concurrent inserts, same email: %d created, %d rejected (409)", *raceSize, created.Load(), conflict.Load()),
		created.Load() == 1 && conflict.Load() == int64(*raceSize-1))
}

// raceSameKey fires N simultaneous identical requests with the same
// idempotency key: exactly one creates the row, the rest are replays of it.
func raceSameKey(run string) bool {
	key := run + "-race-key"
	var created, replayed, other atomic.Int64
	ids := sync.Map{}
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for range *raceSize {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			r := callIdempotent("POST", "/customers", key,
				map[string]any{"full_name": "Same Key", "email": fmt.Sprintf("samekey-%s@example.com", run)}, nil)
			var c idObj
			_ = json.Unmarshal(r.body, &c)
			ids.Store(c.ID, true)
			switch {
			case r.status == http.StatusCreated:
				created.Add(1)
			case r.status == http.StatusOK && r.replayed:
				replayed.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	close(gate)
	wg.Wait()
	distinct := 0
	ids.Range(func(_, _ any) bool { distinct++; return true })
	return check(fmt.Sprintf("%d concurrent sends, same idempotency key: %d created, %d replayed, %d distinct id(s)", *raceSize, created.Load(), replayed.Load(), distinct),
		created.Load() == 1 && replayed.Load() == int64(*raceSize-1) && distinct == 1)
}

// ------------------------------------------------------------ node metrics

var metricNames = []string{"sql.query.count", "sql.txn.commit.count", "exec.success", "replicas.leaseholders", "sys.cpu.combined.percent-normalized", "sys.uptime"}

type nodeMetrics struct {
	nodeID int
	up     bool
	values map[string]float64
}

func readNodeMetrics(addrs []string) []nodeMetrics {
	out := make([]nodeMetrics, len(addrs))
	parallel(len(addrs), len(addrs)+1, func(i int) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, fmt.Sprintf("postgresql://root@%s/defaultdb?sslmode=disable&connect_timeout=3", addrs[i]))
		if err != nil {
			return
		}
		defer conn.Close(ctx)
		m := nodeMetrics{up: true, values: map[string]float64{}}
		if err := conn.QueryRow(ctx, `SELECT crdb_internal.node_id()`).Scan(&m.nodeID); err != nil {
			return
		}
		rows, err := conn.Query(ctx, `SELECT name, sum(value) FROM crdb_internal.node_metrics WHERE name = ANY($1) GROUP BY name`, metricNames)
		if err != nil {
			return
		}
		for rows.Next() {
			var name string
			var v float64
			if rows.Scan(&name, &v) == nil {
				m.values[name] = v
			}
		}
		rows.Close()
		out[i] = m
	})
	return out
}

func printNodeDelta(addrs []string, before, after []nodeMetrics) {
	if len(addrs) == 0 {
		return
	}
	section("Per-node utilisation during this run (deltas)")
	fmt.Printf("%-18s %5s %12s %12s %14s %12s %8s\n", "node", "id", "SQL queries", "SQL commits", "KV batches", "leaseholders", "CPU%")
	var totQ float64
	for i := range addrs {
		if before[i].up && after[i].values["sys.uptime"] >= before[i].values["sys.uptime"] {
			totQ += after[i].values["sql.query.count"] - before[i].values["sql.query.count"]
		} else {
			totQ += after[i].values["sql.query.count"]
		}
	}
	for i, addr := range addrs {
		a, b := after[i], before[i]
		if !a.up {
			fmt.Printf("%-18s %5s   DOWN at end of run\n", addr, "-")
			continue
		}
		note := ""
		if !b.up || a.values["sys.uptime"] < b.values["sys.uptime"] {
			// Node (re)started during the run: its counters start from zero.
			b = nodeMetrics{values: map[string]float64{}}
			note = "  [restarted during run]"
		}
		q := a.values["sql.query.count"] - b.values["sql.query.count"]
		share := 0.0
		if totQ > 0 {
			share = 100 * q / totQ
		}
		fmt.Printf("%-18s %5d %12.0f %12.0f %14.0f %12.0f %7.1f%%   (%.1f%% of SQL)%s\n", addr, a.nodeID, q,
			a.values["sql.txn.commit.count"]-b.values["sql.txn.commit.count"],
			a.values["exec.success"]-b.values["exec.success"],
			a.values["replicas.leaseholders"],
			100*a.values["sys.cpu.combined.percent-normalized"], share, note)
	}
}

// ---------------------------------------------------------------- helpers

func pct(d []time.Duration, p float64) float64 {
	if len(d) == 0 {
		return 0
	}
	s := slices.Clone(d)
	slices.Sort(s)
	i := int(float64(len(s)-1) * p / 100)
	return float64(s[i].Microseconds()) / 1000
}

func section(title string) {
	fmt.Printf("\n=== %s %s\n", title, strings.Repeat("=", max(0, 70-len(title))))
}

func check(desc string, pass bool) bool {
	mark := "PASS"
	if !pass {
		mark = "FAIL"
	}
	fmt.Printf("[%s] %s\n", mark, desc)
	return pass
}
