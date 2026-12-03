package web

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	// DefaultDBMaxOpenConns is the default maximum number of open connections to the database.
	DefaultDBMaxOpenConns = 25
	// DefaultDBMaxIdleConns is the default maximum number of idle connections in the pool.
	DefaultDBMaxIdleConns = 25
	// DefaultDBConnMaxLifetime is the default maximum lifetime of a database connection.
	DefaultDBConnMaxLifetime = 5 * time.Minute
	// DefaultDBConnMaxIdleTime is the default maximum idle time of a database connection.
	DefaultDBConnMaxIdleTime = 5 * time.Minute
	// DefaultDBPingTimeout is the default timeout for the initial OpenDB PingContext check.
	DefaultDBPingTimeout = 5 * time.Second
)

type dbConfig struct {
	maxOpenConns    int
	maxIdleConns    int
	connMaxLifetime time.Duration
	connMaxIdleTime time.Duration
	pingTimeout     time.Duration
}

// DBOption configures pool and ping settings for OpenDB.
type DBOption func(*dbConfig)

// WithMaxOpenConns sets db.SetMaxOpenConns.
func WithMaxOpenConns(n int) DBOption {
	return func(cfg *dbConfig) {
		cfg.maxOpenConns = n
	}
}

// WithMaxIdleConns sets db.SetMaxIdleConns.
func WithMaxIdleConns(n int) DBOption {
	return func(cfg *dbConfig) {
		cfg.maxIdleConns = n
	}
}

// WithConnMaxLifetime sets db.SetConnMaxLifetime.
func WithConnMaxLifetime(d time.Duration) DBOption {
	return func(cfg *dbConfig) {
		cfg.connMaxLifetime = d
	}
}

// WithConnMaxIdleTime sets db.SetConnMaxIdleTime.
func WithConnMaxIdleTime(d time.Duration) DBOption {
	return func(cfg *dbConfig) {
		cfg.connMaxIdleTime = d
	}
}

// WithPingTimeout sets the timeout applied to the initial PingContext in OpenDB.
// A non-positive duration disables the extra timeout and uses ctx directly.
func WithPingTimeout(d time.Duration) DBOption {
	return func(cfg *dbConfig) {
		cfg.pingTimeout = d
	}
}

// OpenDB opens a *sql.DB with sensible pool defaults and verifies connectivity
// via PingContext, closing the handle if the ping fails.
func OpenDB(ctx context.Context, driver, dsn string, opts ...DBOption) (*sql.DB, error) {
	cfg := &dbConfig{
		maxOpenConns:    DefaultDBMaxOpenConns,
		maxIdleConns:    DefaultDBMaxIdleConns,
		connMaxLifetime: DefaultDBConnMaxLifetime,
		connMaxIdleTime: DefaultDBConnMaxIdleTime,
		pingTimeout:     DefaultDBPingTimeout,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}

	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(cfg.maxOpenConns)
	db.SetMaxIdleConns(cfg.maxIdleConns)
	db.SetConnMaxLifetime(cfg.connMaxLifetime)
	db.SetConnMaxIdleTime(cfg.connMaxIdleTime)

	pingCtx := ctx
	if cfg.pingTimeout > 0 {
		var cancel context.CancelFunc
		pingCtx, cancel = context.WithTimeout(ctx, cfg.pingTimeout)
		defer cancel()
	}

	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, err
	}

	return db, nil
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
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	return WithTxOptions(ctx, db, nil, fn)
}

// WithTxOptions executes fn inside a database transaction configured with opts,
// rolling back on error or panic and committing otherwise.
func WithTxOptions(ctx context.Context, db *sql.DB, opts *sql.TxOptions, fn func(tx *sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, opts)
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
func QueryOne[T any](ctx context.Context, db DBTX, scan func(Scanner) (T, error), query string, args ...any) (T, error) {
	return scan(db.QueryRowContext(ctx, query, args...))
}

// QueryAll executes query and scans every row via scan, ensuring rows are
// closed and rows.Err() is checked.
func QueryAll[T any](ctx context.Context, db DBTX, scan func(Scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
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
// *StatusError with msg, leaving nil and all other errors unchanged.
func MapNotFound(err error, msg string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return NotFound(msg)
	}

	return err
}
