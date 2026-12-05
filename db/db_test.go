package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	web "github.com/codedbyshoe/go-web"
)

type fakeDBConfig struct {
	pingErr     error
	beginErr    error
	commitErr   error
	rollbackErr error
	queryErr    error
	rowsNextErr error
	columns     []string
	rows        [][]driver.Value

	mu          sync.Mutex
	commits     int
	rollbacks   int
	lastExecSQL string
}

var (
	fakeDBMu  sync.Mutex
	fakeDBMap = map[string]*fakeDBConfig{}
	fakeDBSeq int
)

func init() {
	sql.Register("dbtest", &fakeDriver{})
}

func registerFakeDB(t *testing.T, cfg *fakeDBConfig) string {
	t.Helper()

	fakeDBMu.Lock()
	fakeDBSeq++
	dsn := fmt.Sprintf("dbtest-%d", fakeDBSeq)
	fakeDBMap[dsn] = cfg
	fakeDBMu.Unlock()

	t.Cleanup(func() {
		fakeDBMu.Lock()
		delete(fakeDBMap, dsn)
		fakeDBMu.Unlock()
	})

	return dsn
}

type fakeDriver struct{}

func (d *fakeDriver) Open(name string) (driver.Conn, error) {
	fakeDBMu.Lock()
	cfg := fakeDBMap[name]
	fakeDBMu.Unlock()
	return &fakeConn{cfg: cfg}, nil
}

type fakeConn struct {
	cfg *fakeDBConfig
}

func (c *fakeConn) Prepare(query string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *fakeConn) Close() error                              { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)                 { return c.BeginTx(context.Background(), driver.TxOptions{}) }

func (c *fakeConn) Ping(ctx context.Context) error {
	return c.cfg.pingErr
}

func (c *fakeConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.cfg.beginErr != nil {
		return nil, c.cfg.beginErr
	}
	return &fakeTx{cfg: c.cfg}, nil
}

func (c *fakeConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.cfg.mu.Lock()
	c.cfg.lastExecSQL = query
	c.cfg.mu.Unlock()
	return driver.RowsAffected(1), nil
}

func (c *fakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.cfg.queryErr != nil {
		return nil, c.cfg.queryErr
	}
	return &fakeRows{
		columns: c.cfg.columns,
		rows:    c.cfg.rows,
		nextErr: c.cfg.rowsNextErr,
	}, nil
}

type fakeTx struct {
	cfg *fakeDBConfig
}

func (tx *fakeTx) Commit() error {
	tx.cfg.mu.Lock()
	tx.cfg.commits++
	tx.cfg.mu.Unlock()
	return tx.cfg.commitErr
}

func (tx *fakeTx) Rollback() error {
	tx.cfg.mu.Lock()
	tx.cfg.rollbacks++
	tx.cfg.mu.Unlock()
	return tx.cfg.rollbackErr
}

type fakeRows struct {
	columns []string
	rows    [][]driver.Value
	idx     int
	nextErr error
}

func (r *fakeRows) Columns() []string { return r.columns }
func (r *fakeRows) Close() error      { return nil }

func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx < len(r.rows) {
		copy(dest, r.rows[r.idx])
		r.idx++
		return nil
	}
	if r.nextErr != nil {
		return r.nextErr
	}
	return io.EOF
}

func TestOpen(t *testing.T) {
	t.Run("SuccessWithDefaultsAndOptions", func(t *testing.T) {
		dsn := registerFakeDB(t, &fakeDBConfig{})

		sqlDB, err := Open(
			context.Background(),
			"dbtest",
			dsn,
			nil,
			WithMaxOpenConns(10),
			WithMaxIdleConns(5),
			WithConnMaxLifetime(time.Minute),
			WithConnMaxIdleTime(30*time.Second),
			WithPingTimeout(0),
		)
		if err != nil {
			t.Fatalf("unexpected Open error: %v", err)
		}
		defer func() { _ = sqlDB.Close() }()

		if stats := sqlDB.Stats(); stats.MaxOpenConnections != 10 {
			t.Errorf("expected MaxOpenConnections=10, got %d", stats.MaxOpenConnections)
		}
	})

	t.Run("UnknownDriverError", func(t *testing.T) {
		_, err := Open(context.Background(), "nonexistent-driver", "")
		if err == nil {
			t.Fatal("expected sql.Open error for unknown driver")
		}
	})

	t.Run("PingFailureClosesDB", func(t *testing.T) {
		dsn := registerFakeDB(t, &fakeDBConfig{pingErr: errors.New("ping refused")})

		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err == nil || err.Error() != "ping refused" {
			t.Fatalf("expected ping refused error, got db=%v err=%v", sqlDB, err)
		}
	})
}

func TestWithTxAndWithTxOptions(t *testing.T) {
	t.Run("CommitSuccess", func(t *testing.T) {
		cfg := &fakeDBConfig{}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		err = WithTx(context.Background(), sqlDB, func(tx *sql.Tx) error {
			_, execErr := tx.ExecContext(context.Background(), "INSERT INTO t VALUES (1)")
			return execErr
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.commits != 1 || cfg.rollbacks != 0 || cfg.lastExecSQL != "INSERT INTO t VALUES (1)" {
			t.Errorf("unexpected tx state: commits=%d rollbacks=%d sql=%q", cfg.commits, cfg.rollbacks, cfg.lastExecSQL)
		}
	})

	t.Run("BeginTxError", func(t *testing.T) {
		cfg := &fakeDBConfig{beginErr: errors.New("begin failed")}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		err = WithTxOptions(context.Background(), sqlDB, &sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) error {
			return nil
		})
		if err == nil || err.Error() != "begin failed" {
			t.Fatalf("expected begin failed error, got %v", err)
		}
	})

	t.Run("CallbackErrorRollsBack", func(t *testing.T) {
		cfg := &fakeDBConfig{}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		boom := errors.New("constraint failed")
		err = WithTx(context.Background(), sqlDB, func(tx *sql.Tx) error {
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("expected boom error, got %v", err)
		}
		if cfg.rollbacks != 1 || cfg.commits != 0 {
			t.Errorf("expected 1 rollback and 0 commits, got rollbacks=%d commits=%d", cfg.rollbacks, cfg.commits)
		}
	})

	t.Run("CallbackAndRollbackErrorsJoined", func(t *testing.T) {
		fnErr := errors.New("insert failed")
		rbErr := errors.New("rollback failed")
		cfg := &fakeDBConfig{rollbackErr: rbErr}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		err = WithTx(context.Background(), sqlDB, func(tx *sql.Tx) error {
			return fnErr
		})
		if !errors.Is(err, fnErr) || !errors.Is(err, rbErr) {
			t.Fatalf("expected joined fnErr and rbErr, got %v", err)
		}
	})

	t.Run("PanicRollsBackAndRepanics", func(t *testing.T) {
		cfg := &fakeDBConfig{}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		defer func() {
			r := recover()
			if r != "tx panic" {
				t.Fatalf("expected re-panic 'tx panic', got %v", r)
			}
			if cfg.rollbacks != 1 || cfg.commits != 0 {
				t.Errorf("expected rollback on panic, got rollbacks=%d commits=%d", cfg.rollbacks, cfg.commits)
			}
		}()

		_ = WithTx(context.Background(), sqlDB, func(tx *sql.Tx) error {
			panic("tx panic")
		})
	})

	t.Run("CommitError", func(t *testing.T) {
		cfg := &fakeDBConfig{commitErr: errors.New("commit failed")}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		err = WithTx(context.Background(), sqlDB, func(tx *sql.Tx) error {
			return nil
		})
		if err == nil || err.Error() != "commit failed" {
			t.Fatalf("expected commit failed, got %v", err)
		}
	})
}

func TestQueryOneQueryAllAndMapNotFound(t *testing.T) {
	type user struct {
		ID   int64
		Name string
	}
	scanUser := func(s Scanner) (user, error) {
		var u user
		err := s.Scan(&u.ID, &u.Name)
		return u, err
	}

	t.Run("QueryOneOnDBAndTx", func(t *testing.T) {
		cfg := &fakeDBConfig{
			columns: []string{"id", "name"},
			rows:    [][]driver.Value{{int64(1), "Ada"}},
		}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		u, err := QueryOne(context.Background(), sqlDB, scanUser, "SELECT id, name FROM users WHERE id = 1")
		if err != nil || u.ID != 1 || u.Name != "Ada" {
			t.Fatalf("unexpected QueryOne result: %+v err=%v", u, err)
		}

		// Reset rows by updating cfg.rows and testing inside WithTx (DBTX compatibility).
		err = WithTx(context.Background(), sqlDB, func(tx *sql.Tx) error {
			txUser, txErr := QueryOne(context.Background(), tx, scanUser, "SELECT id, name FROM users WHERE id = 1")
			if txErr != nil || txUser.Name != "Ada" {
				t.Errorf("unexpected tx QueryOne: %+v err=%v", txUser, txErr)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("QueryOneNoRows", func(t *testing.T) {
		cfg := &fakeDBConfig{columns: []string{"id", "name"}}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		_, err = QueryOne(context.Background(), sqlDB, scanUser, "SELECT id, name FROM users WHERE id = 99")
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("expected sql.ErrNoRows, got %v", err)
		}
	})

	t.Run("QueryAllSuccessAndEmpty", func(t *testing.T) {
		cfg := &fakeDBConfig{
			columns: []string{"id", "name"},
			rows:    [][]driver.Value{{int64(1), "Ada"}, {int64(2), "Grace"}},
		}
		dsn := registerFakeDB(t, cfg)
		sqlDB, err := Open(context.Background(), "dbtest", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sqlDB.Close() }()

		users, err := QueryAll(context.Background(), sqlDB, scanUser, "SELECT id, name FROM users")
		if err != nil || len(users) != 2 || users[1].Name != "Grace" {
			t.Fatalf("unexpected QueryAll result: %+v err=%v", users, err)
		}

		cfg.rows = nil
		empty, err := QueryAll(context.Background(), sqlDB, scanUser, "SELECT id, name FROM users")
		if err != nil || len(empty) != 0 {
			t.Fatalf("expected empty slice, got %+v err=%v", empty, err)
		}
	})

	t.Run("QueryAllErrors", func(t *testing.T) {
		cfgQueryErr := &fakeDBConfig{queryErr: errors.New("syntax error")}
		db1, err := Open(context.Background(), "dbtest", registerFakeDB(t, cfgQueryErr))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db1.Close() }()

		if _, err := QueryAll(context.Background(), db1, scanUser, "BAD SQL"); err == nil || err.Error() != "syntax error" {
			t.Fatalf("expected query error, got %v", err)
		}

		cfgScanErr := &fakeDBConfig{
			columns: []string{"id", "name"},
			rows:    [][]driver.Value{{int64(1), "Ada"}},
		}
		db2, err := Open(context.Background(), "dbtest", registerFakeDB(t, cfgScanErr))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db2.Close() }()

		scanFail := func(s Scanner) (user, error) {
			return user{}, errors.New("scan failed")
		}
		if _, err := QueryAll(context.Background(), db2, scanFail, "SELECT 1"); err == nil || err.Error() != "scan failed" {
			t.Fatalf("expected scan error, got %v", err)
		}

		cfgIterErr := &fakeDBConfig{
			columns:     []string{"id", "name"},
			rows:        [][]driver.Value{{int64(1), "Ada"}},
			rowsNextErr: errors.New("stream broken"),
		}
		db3, err := Open(context.Background(), "dbtest", registerFakeDB(t, cfgIterErr))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db3.Close() }()

		if _, err := QueryAll(context.Background(), db3, scanUser, "SELECT 1"); err == nil || err.Error() != "stream broken" {
			t.Fatalf("expected rows.Err() error, got %v", err)
		}
	})

	t.Run("MapNotFound", func(t *testing.T) {
		if err := MapNotFound(nil, "missing"); err != nil {
			t.Errorf("expected nil, got %v", err)
		}

		mapped := MapNotFound(fmt.Errorf("query user: %w", sql.ErrNoRows), "user not found")
		if web.ErrorStatus(mapped) != 404 || mapped.Error() != "user not found" {
			t.Errorf("expected 404 StatusError, got %v", mapped)
		}

		other := errors.New("connection reset")
		if err := MapNotFound(other, "user not found"); !errors.Is(err, other) {
			t.Errorf("expected original error unchanged, got %v", err)
		}
	})
}
