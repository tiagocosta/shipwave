package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	Postgres = "postgres"
	Mysql    = "mysql"
	MariaDB  = "mariadb"
)

const pingTimeout = 5 * time.Second

// The pool of the apps (DATABASE_MAX_OPEN_CONNS and the rest in .env). With
// no limit, database/sql opens a connection for each concurrent query: a few
// instances under load pass max_connections (100 by default on PostgreSQL,
// 151 on MySQL), and the database refuses every client. Keep the instances
// times DefaultMaxOpenConns below it, with room for the instances a rollout
// adds and for the migrations: a load test of 5 instances of 25 on a
// PostgreSQL of 100 had 1-2% of its requests refused.
const (
	DefaultMaxOpenConns = 25
	// DefaultMaxIdleConns keeps them all open: a burst does not open new ones.
	DefaultMaxIdleConns = 25
	// DefaultConnMaxLifetime renews the connections, so they move to a new
	// server after a failover or behind a proxy (PgBouncer, RDS Proxy).
	DefaultConnMaxLifetime = 30 * time.Minute
	// DefaultConnMaxIdleTime closes the idle ones a minute after a burst, so
	// they do not hold the connections of the database the migrations of the
	// next deploy need.
	DefaultConnMaxIdleTime = time.Minute
)

// Pool is the pool of connections of a database. A zero value keeps the
// default of database/sql: no limit of open connections, 2 idle ones, and
// connections that live and idle forever.
type Pool struct {
	// MaxOpen is the most connections open at once: a query past it waits
	// for one to be free, until its context ends.
	MaxOpen int
	// MaxIdle is the most idle connections kept, no more than MaxOpen.
	MaxIdle int
	// MaxLifetime is the age at which a connection is closed and replaced.
	MaxLifetime time.Duration
	// MaxIdleTime is how long a connection may stay idle.
	MaxIdleTime time.Duration
}

// DefaultPool is the pool of the apps.
func DefaultPool() Pool {
	return Pool{
		MaxOpen:     DefaultMaxOpenConns,
		MaxIdle:     DefaultMaxIdleConns,
		MaxLifetime: DefaultConnMaxLifetime,
		MaxIdleTime: DefaultConnMaxIdleTime,
	}
}

// apply sets the values of p that are not zero on db.
func (p Pool) apply(db *sql.DB) {
	if p.MaxOpen > 0 {
		db.SetMaxOpenConns(p.MaxOpen)
	}
	if p.MaxIdle > 0 {
		db.SetMaxIdleConns(p.MaxIdle)
	}
	if p.MaxLifetime > 0 {
		db.SetConnMaxLifetime(p.MaxLifetime)
	}
	if p.MaxIdleTime > 0 {
		db.SetConnMaxIdleTime(p.MaxIdleTime)
	}
}

type Database struct {
	DBType    string
	Pool      *sql.DB
	QueryType string
}

// OpenDB opens the database of s, with the pool of s.Pool, and checks that it
// answers.
func OpenDB(s Settings, queryType string) (*Database, error) {
	var db *sql.DB

	switch s.Type {
	case Postgres:
		// parsed, not connected: the pool opens the connections
		cfg, err := pgx.ParseConfig(s.DSN())
		if err != nil {
			return nil, fmt.Errorf("invalid postgres settings: %w", err)
		}
		db = stdlib.OpenDB(*cfg)
	case Mysql, MariaDB:
		var err error
		db, err = sql.Open("mysql", s.DSN())
		if err != nil {
			return nil, fmt.Errorf("failed to open %s database: %w", s.Type, err)
		}
	default:
		return nil, fmt.Errorf("unsupported database type %q", s.Type)
	}
	s.Pool.apply(db)

	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to connect to %s database: %w", s.Type, err)
	}

	return &Database{
		DBType:    s.Type,
		Pool:      db,
		QueryType: queryType,
	}, nil
}

// Ping checks that the database answers, as the readiness of the app does:
// it waits for a free connection of the pool when they are all in use, up to
// the deadline of ctx.
func (d *Database) Ping(ctx context.Context) error {
	if err := d.Pool.PingContext(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	return nil
}
