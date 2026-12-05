package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	web "github.com/codedbyshoe/go-web"
)

const (
	// DefaultMaxOpenConns is the default maximum number of open connections to the database.
	DefaultMaxOpenConns = 25
	// DefaultMaxIdleConns is the default maximum number of idle connections in the pool.
	DefaultMaxIdleConns = 25
	// DefaultConnMaxLifetime is the default maximum lifetime of a database connection.
	DefaultConnMaxLifetime = 5 * time.Minute
	// DefaultConnMaxIdleTime is the default maximum idle time of a database connection.
	DefaultConnMaxIdleTime = 5 * time.Minute
	// DefaultPingTimeout is the default timeout for the initial Open PingContext check.
	DefaultPingTimeout = 5 * time.Second
)

type config struct {
	maxOpenConns    int
	maxIdleConns    int
	connMaxLifetime time.Duration
	connMaxIdleTime time.Duration
	pingTimeout     time.Duration
}

// Option configures pool and ping settings for Open.
type Option func(*config)

// WithMaxOpenConns sets db.SetMaxOpenConns.
func WithMaxOpenConns(n int) Option {
	return func(cfg *config) {
		cfg.maxOpenConns = n
	}
}

// WithMaxIdleConns sets db.SetMaxIdleConns.
func WithMaxIdleConns(n int) Option {
	return func(cfg *config) {
		cfg.maxIdleConns = n
	}
}

// WithConnMaxLifetime sets db.SetConnMaxLifetime.
func WithConnMaxLifetime(d time.Duration) Option {
	return func(cfg *config) {
		cfg.connMaxLifetime = d
	}
}

// WithConnMaxIdleTime sets db.SetConnMaxIdleTime.
func WithConnMaxIdleTime(d time.Duration) Option {
	return func(cfg *config) {
		cfg.connMaxIdleTime = d
	}
}

// WithPingTimeout sets the timeout applied to the initial PingContext in Open.
// A non-positive duration disables the extra timeout and uses ctx directly.
func WithPingTimeout(d time.Duration) Option {
	return func(cfg *config) {
		cfg.pingTimeout = d
	}
}

// Open opens a *sql.DB with sensible pool defaults and verifies connectivity
// via PingContext, closing the handle if the ping fails.
func Open(ctx context.Context, driver, dsn string, opts ...Option) (*sql.DB, error) {
	cfg := &config{
		maxOpenConns:    DefaultMaxOpenConns,
		maxIdleConns:    DefaultMaxIdleConns,
		connMaxLifetime: DefaultConnMaxLifetime,
		connMaxIdleTime: DefaultConnMaxIdleTime,
		pingTimeout:     DefaultPingTimeout,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}

	sqlDB, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}

	sqlDB.SetMaxOpenConns(cfg.maxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.maxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.connMaxLifetime)
	sqlDB.SetConnMaxIdleTime(cfg.connMaxIdleTime)

	pingCtx := ctx
	if cfg.pingTimeout > 0 {
		var cancel context.CancelFunc
		pingCtx, cancel = context.WithTimeout(ctx, cfg.pingTimeout)
		defer cancel()
	}

	if err := sqlDB.PingContext(pingCtx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}

	return sqlDB, nil
}

// DBTX abstracts *sql.DB, *sql.Tx, and *sql.Conn so query helpers work
// interchangeably inside and outside transactions.
type DBTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Scanner abstracts *sql.Row and *sql.Rows for generic scan callbacks.
type Scanner interface {
	Scan(dest ...any) error
}

// WithTx executes fn inside a database transaction, rolling back on error or
// panic and committing otherwise.
func WithTx(ctx context.Context, sqlDB *sql.DB, fn func(tx *sql.Tx) error) error {
	return WithTxOptions(ctx, sqlDB, nil, fn)
}

// WithTxOptions executes fn inside a database transaction configured with opts,
// rolling back on error or panic and committing otherwise.
func WithTxOptions(ctx context.Context, sqlDB *sql.DB, opts *sql.TxOptions, fn func(tx *sql.Tx) error) (err error) {
	tx, err := sqlDB.BeginTx(ctx, opts)
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if committed {
			return
		}
		if recovered := recover(); recovered != nil {
			_ = tx.Rollback()
			panic(recovered)
		}
		if rbErr := tx.Rollback(); rbErr != nil {
			err = errors.Join(err, rbErr)
		}
	}()

	if err = fn(tx); err != nil {
		return err
	}

	committed = true
	return tx.Commit()
}

// QueryOne executes query expecting a single row and maps it via scan.
func QueryOne[T any](ctx context.Context, q DBTX, scan func(Scanner) (T, error), query string, args ...any) (T, error) {
	return scan(q.QueryRowContext(ctx, query, args...))
}

// QueryAll executes query and scans every row via scan, ensuring rows are
// closed and rows.Err() is checked.
func QueryAll[T any](ctx context.Context, q DBTX, scan func(Scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	var results []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		results = append(results, item)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return results, nil
}

// MapNotFound converts sql.ErrNoRows (direct or wrapped) into a 404 Not Found
// *web.StatusError with msg, leaving nil and all other errors unchanged.
func MapNotFound(err error, msg string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return web.NotFound(msg)
	}

	return err
}
