package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

type PostgresSQL struct {
	DB *bun.DB
}

type PostgresSQLConfig struct {
	Host            string
	Port            int
	User            string
	Password        string
	DBName          string
	SSLMode         string
	MaxConns        int
	MinConns        int
	MaxIdleConns    int
	MaxConnLifetime int
	// PingTimeout bounds the initial connection check, in seconds.
	PingTimeout int
	// DialTimeout bounds connection establishment, in seconds. It must stay
	// below PingTimeout so the check does not expire before dialing finishes.
	DialTimeout int
}

const defaultDialTimeout = 10 * time.Second

func NewPostgresSQL(config *PostgresSQLConfig) (*PostgresSQL, error) {
	// TODO: Implement PostgreSQL connection
	databaseDNS := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s",
		config.User,
		config.Password,
		config.Host,
		config.Port,
		config.DBName,
		config.SSLMode,
	)
	dialTimeout := time.Duration(config.DialTimeout) * time.Second
	if dialTimeout <= 0 {
		dialTimeout = defaultDialTimeout
	}
	databaseConnection := sql.OpenDB(pgdriver.NewConnector(
		pgdriver.WithDSN(databaseDNS),
		pgdriver.WithDialTimeout(dialTimeout),
	))
	databaseConnection.SetMaxOpenConns(config.MaxConns)
	databaseConnection.SetMaxIdleConns(config.MaxIdleConns)
	databaseConnection.SetConnMaxLifetime(time.Duration(config.MaxConnLifetime) * time.Minute)

	bunDB := bun.NewDB(databaseConnection, pgdialect.New())

	pingTimeout := time.Duration(config.PingTimeout) * time.Second
	if pingTimeout <= dialTimeout {
		pingTimeout = dialTimeout + 5*time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()

	if err := bunDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &PostgresSQL{DB: bunDB}, nil
}
