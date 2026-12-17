package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Querier interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func NewPool(ctx context.Context, databaseUrl string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, databaseUrl)
	if err != nil {
		return nil, fmt.Errorf("creando el pool inicial: %w", err)
	}

	ctxPing, cancelPing := context.WithTimeout(ctx, time.Second*5)
	defer cancelPing()
	err = pool.Ping(ctxPing) // pool.New() es lazy
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("conectandose al pool: %w", err)
	}

	return pool, nil
}
