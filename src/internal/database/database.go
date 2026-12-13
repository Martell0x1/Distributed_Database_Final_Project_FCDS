package database

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/martell0x1/goroach/migrations"
)

// Connect builds a connection pool tuned for a multi-node CockroachDB cluster.
//
// Failover happens at three layers:
//  1. DATABASE_URL normally points at HAProxy, which only routes to nodes whose
//     /health?ready=1 endpoint is OK and kills sessions on nodes that go down.
//  2. DATABASE_URL may list several hosts (host1:26257,host2:26257,...). pgx
//     tries them in order when opening a connection, so the app can still
//     connect if the load balancer itself is unavailable.
//  3. Broken connections are discarded by the pool and the operation is
//     retried on a fresh connection by Retry / ExecuteTx.
func Connect(ctx context.Context) (*pgxpool.Pool, error) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is not set")
	}

	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database config: %w", err)
	}

	config.MaxConns = int32(envInt("DB_MAX_CONNS", 40))
	config.MinConns = int32(envInt("DB_MIN_CONNS", 4))
	config.HealthCheckPeriod = 5 * time.Second
	config.MaxConnIdleTime = time.Minute
	// Recycling connections lets the pool rebalance onto a node that has
	// rejoined after a failure; the jitter avoids reconnecting all at once.
	config.MaxConnLifetime = 5 * time.Minute
	config.MaxConnLifetimeJitter = time.Minute
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	if config.ConnConfig.RuntimeParams["application_name"] == "" {
		config.ConnConfig.RuntimeParams["application_name"] = "roachbank"
	}

	if err := migrate(ctx, config.ConnConfig); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create connection pool: %w", err)
	}

	if err := Retry(ctx, func(ctx context.Context) error { return pool.Ping(ctx) }); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return pool, nil
}

// migrate creates the target database if needed and applies the embedded SQL
// files in lexical order. All statements are idempotent.
func migrate(ctx context.Context, target *pgx.ConnConfig) error {
	dbName := target.Database
	if dbName == "" {
		return fmt.Errorf("DATABASE_URL must name a database")
	}

	bootstrap := target.Copy()
	bootstrap.Database = "defaultdb"
	err := Retry(ctx, func(ctx context.Context) error {
		conn, err := pgx.ConnectConfig(ctx, bootstrap)
		if err != nil {
			return err
		}
		defer conn.Close(ctx)
		_, err = conn.Exec(ctx, "CREATE DATABASE IF NOT EXISTS "+pgx.Identifier{dbName}.Sanitize())
		return err
	})
	if err != nil {
		return fmt.Errorf("create database %q: %w", dbName, err)
	}

	files, err := fs.Glob(migrations.FS, "[0-9]*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)

	for _, name := range files {
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		err = Retry(ctx, func(ctx context.Context) error {
			conn, err := pgx.ConnectConfig(ctx, target)
			if err != nil {
				return err
			}
			defer conn.Close(ctx)
			_, err = conn.Exec(ctx, string(body))
			return err
		})
		if err != nil {
			return fmt.Errorf("apply %s: %w", name, err)
		}
		log.Printf("migration applied: %s", name)
	}
	return nil
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil && v > 0 {
		return v
	}
	return def
}
