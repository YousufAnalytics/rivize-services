package db

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

var Pool *pgxpool.Pool

func Connect() error {

	dsn := os.Getenv("DATABASE_URL")

	if dsn == "" {
		return fmt.Errorf("DATABASE url is not set in .env")
	}

	config, err := pgxpool.ParseConfig(dsn)

	if err != nil {
		return fmt.Errorf("UNABLE to parse DATABASE_URL:%w", err)
	}

	pool, err := pgxpool.NewWithConfig(context.Background(), config)

	if err != nil {
		return fmt.Errorf("failed to connect to neondb: %w", err)
	}

	if err := pool.Ping(context.Background()); err != nil {
		return fmt.Errorf("neon ping failed: %w", err)
	}

	Pool = pool

	return nil
}
