package driver

import (
	"context"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"bnema.dev/purego-sqlite/sqlite/mocks"
	"bnema.dev/purego-sqlite/sqlite/sqliteiface"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestContextInterfaces(t *testing.T) {
	var _ driver.ConnPrepareContext = (*conn)(nil)
	var _ driver.QueryerContext = (*conn)(nil)
	var _ driver.ExecerContext = (*conn)(nil)
	var _ driver.ConnBeginTx = (*conn)(nil)
	var _ driver.StmtExecContext = (*stmt)(nil)
	var _ driver.StmtQueryContext = (*stmt)(nil)
}

func TestContextMethodsRouteDirectly(t *testing.T) {
	ctx := context.Background()

	t.Run("prepare", func(t *testing.T) {
		db := mocks.NewMockDB(t)
		s := mocks.NewMockStmt(t)
		db.EXPECT().Prepare("SELECT 1").Return(s, nil)
		s.EXPECT().Close().Return(nil)
		got, err := (&conn{db: db}).PrepareContext(ctx, "SELECT 1")
		require.NoError(t, err)
		require.NoError(t, got.Close())
	})
	t.Run("exec", func(t *testing.T) {
		db := mocks.NewMockDB(t)
		db.EXPECT().Exec("DELETE FROM t", []any{7}).Return(nil, nil)
		_, err := (&conn{db: db}).ExecContext(ctx, "DELETE FROM t", []driver.NamedValue{{Ordinal: 1, Value: 7}})
		require.NoError(t, err)
	})
	t.Run("query", func(t *testing.T) {
		db := mocks.NewMockDB(t)
		rows := mocks.NewMockRows(t)
		db.EXPECT().Query("SELECT 1").Return(rows, nil)
		rows.EXPECT().ColumnDeclTypes().Return(nil, nil)
		rows.EXPECT().Close().Return(nil)
		got, err := (&conn{db: db}).QueryContext(ctx, "SELECT 1", nil)
		require.NoError(t, err)
		require.NoError(t, got.Close())
	})
	t.Run("begin", func(t *testing.T) {
		db := mocks.NewMockDB(t)
		db.EXPECT().Exec("BEGIN").Return(nil, nil)
		got, err := (&conn{db: db}).BeginTx(ctx, driver.TxOptions{})
		require.NoError(t, err)
		require.NotNil(t, got)
	})
	t.Run("statement", func(t *testing.T) {
		s := mocks.NewMockStmt(t)
		s.EXPECT().Exec([]any{8}).Return(nil, nil)
		_, err := (&stmt{s: s}).ExecContext(ctx, []driver.NamedValue{{Ordinal: 1, Value: 8}})
		require.NoError(t, err)
	})
	t.Run("statement query", func(t *testing.T) {
		s := mocks.NewMockStmt(t)
		rows := mocks.NewMockRows(t)
		s.EXPECT().Query([]any{8}).Return(rows, nil)
		rows.EXPECT().ColumnDeclTypes().Return(nil, nil)
		rows.EXPECT().Close().Return(nil)
		got, err := (&stmt{s: s}).QueryContext(ctx, []driver.NamedValue{{Ordinal: 1, Value: 8}})
		require.NoError(t, err)
		require.NoError(t, got.Close())
	})
}

func TestPreCanceledContextDoesNotCallSQLite(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &conn{db: mocks.NewMockDB(t)}
	_, err := c.ExecContext(ctx, "DELETE FROM t", nil)
	require.ErrorIs(t, err, context.Canceled)
	_, err = c.QueryContext(ctx, "SELECT 1", nil)
	require.ErrorIs(t, err, context.Canceled)
	_, err = c.PrepareContext(ctx, "SELECT 1")
	require.ErrorIs(t, err, context.Canceled)
	_, err = c.BeginTx(ctx, driver.TxOptions{})
	require.ErrorIs(t, err, context.Canceled)
}

func TestCancellationTokenCannotInterruptReusedOperation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &contextBenchmarkDB{}
		c := &conn{db: db}
		ctx, cancel := context.WithCancel(context.Background())
		op, err := c.beginOperation(ctx)
		require.NoError(t, err)
		c.finishOperation(op)
		reused, err := c.beginOperation(context.Background())
		require.NoError(t, err)
		cancel()
		synctest.Wait()
		require.Zero(t, db.interrupts.Load())
		c.finishOperation(reused)
	})
}

func TestPreCanceledStatementContextDoesNotCallSQLite(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &stmt{s: mocks.NewMockStmt(t)}
	_, err := s.ExecContext(ctx, nil)
	require.True(t, errors.Is(err, context.Canceled))
	_, err = s.QueryContext(ctx, nil)
	require.True(t, errors.Is(err, context.Canceled))
}

func TestConcurrentOperationsSerializeAndCanceledWaiterCannotInterrupt(t *testing.T) {
	db := newControlledOperationDB()
	c := &conn{db: db}

	ownerDone := make(chan error, 1)
	go func() {
		_, err := c.ExecContext(context.Background(), "owner", nil)
		ownerDone <- err
	}()
	awaitOperation(t, db.ownerStarted)

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	checked := make(chan struct{})
	waiterDone := make(chan error, 1)
	go func() {
		_, err := c.ExecContext(&gateContext{Context: waiterCtx, checked: checked}, "waiter", nil)
		waiterDone <- err
	}()
	// The waiter has observed a live context before entering the operation gate.
	awaitOperation(t, checked)
	if c.opMu.TryLock() {
		c.opMu.Unlock()
		t.Error("owner did not hold the operation gate")
	}
	cancelWaiter()
	close(db.ownerRelease)
	require.NoError(t, awaitOperation(t, ownerDone))
	require.ErrorIs(t, awaitOperation(t, waiterDone), context.Canceled)
	require.False(t, db.waiterReached.Load(), "canceled waiter reached SQLite")

	reusedDone := make(chan error, 1)
	go func() {
		_, err := c.ExecContext(context.Background(), "reused", nil)
		reusedDone <- err
	}()
	awaitOperation(t, db.reusedStarted)
	require.Zero(t, db.interrupts.Load())
	close(db.reusedRelease)
	require.NoError(t, awaitOperation(t, reusedDone))
	require.Zero(t, db.interrupts.Load())
}

func TestDriverRowsScanErrorClosesAndReleasesExactlyOnce(t *testing.T) {
	scanErr := errors.New("scan failed")
	closeErr := errors.New("close failed")
	rows := mocks.NewMockRows(t)
	rows.EXPECT().Next().Return(true).Once()
	rows.EXPECT().Scan(mock.Anything).Return(scanErr).Once()
	rows.EXPECT().Close().Return(closeErr).Once()

	var releases atomic.Int32
	r := &driverRows{rows: rows, release: func() { releases.Add(1) }}
	err := r.Next(make([]driver.Value, 1))
	require.ErrorIs(t, err, scanErr)
	require.ErrorIs(t, err, closeErr)
	require.EqualValues(t, 1, releases.Load())
	require.ErrorIs(t, r.Close(), closeErr)
	require.EqualValues(t, 1, releases.Load())
}

func TestContextQueryColumnDeclTypesCleanupJoinsErrorAndReleases(t *testing.T) {
	declErr := errors.New("declaration types failed")
	closeErr := errors.New("close failed")
	db := mocks.NewMockDB(t)
	rows := mocks.NewMockRows(t)
	db.EXPECT().Query("SELECT 1").Return(rows, nil).Once()
	rows.EXPECT().ColumnDeclTypes().Return(nil, declErr).Once()
	rows.EXPECT().Close().Return(closeErr).Once()
	c := &conn{db: db}

	_, err := c.QueryContext(context.Background(), "SELECT 1", nil)
	require.ErrorIs(t, err, declErr)
	require.ErrorIs(t, err, closeErr)
	assertOperationReleased(t, c)
}

func TestContextStatementQueryColumnDeclTypesCleanupJoinsErrorAndReleases(t *testing.T) {
	declErr := errors.New("declaration types failed")
	closeErr := errors.New("close failed")
	sqliteStmt := mocks.NewMockStmt(t)
	rows := mocks.NewMockRows(t)
	sqliteStmt.EXPECT().Query().Return(rows, nil).Once()
	rows.EXPECT().ColumnDeclTypes().Return(nil, declErr).Once()
	rows.EXPECT().Close().Return(closeErr).Once()
	c := &conn{db: mocks.NewMockDB(t)}
	s := &stmt{s: sqliteStmt, conn: c}

	_, err := s.QueryContext(context.Background(), nil)
	require.ErrorIs(t, err, declErr)
	require.ErrorIs(t, err, closeErr)
	assertOperationReleased(t, c)
}

func TestDriverRowsEOFJoinsCleanupErrorAndReleasesExactlyOnce(t *testing.T) {
	rowsErr := errors.New("rows failed")
	closeErr := errors.New("close failed")
	rows := mocks.NewMockRows(t)
	rows.EXPECT().Next().Return(false).Once()
	rows.EXPECT().Err().Return(rowsErr).Once()
	rows.EXPECT().Close().Return(closeErr).Once()

	var releases atomic.Int32
	r := &driverRows{rows: rows, release: func() { releases.Add(1) }}
	err := r.Next(nil)
	require.ErrorIs(t, err, rowsErr)
	require.ErrorIs(t, err, closeErr)
	require.EqualValues(t, 1, releases.Load())
	require.ErrorIs(t, r.Close(), closeErr)
	require.EqualValues(t, 1, releases.Load())
}

func assertOperationReleased(t *testing.T, c *conn) {
	t.Helper()
	op, err := c.beginOperation(context.Background())
	require.NoError(t, err)
	c.finishOperation(op)
}

// gateContext signals after the initial context check has captured its result,
// so canceling the waiter cannot short-circuit that check.
type gateContext struct {
	context.Context
	checked chan struct{}
}

func (c *gateContext) Err() error {
	err := c.Context.Err()
	if c.checked != nil {
		close(c.checked)
		c.checked = nil
	}
	return err
}

func awaitOperation[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for operation")
		var zero T
		return zero
	}
}

type controlledOperationDB struct {
	ownerStarted, ownerRelease   chan struct{}
	reusedStarted, reusedRelease chan struct{}
	interrupts                   atomic.Int64
	waiterReached                atomic.Bool
}

func newControlledOperationDB() *controlledOperationDB {
	return &controlledOperationDB{
		ownerStarted:  make(chan struct{}),
		ownerRelease:  make(chan struct{}),
		reusedStarted: make(chan struct{}),
		reusedRelease: make(chan struct{}),
	}
}

func (d *controlledOperationDB) Prepare(string) (sqliteiface.Stmt, error) {
	return nil, errors.New("unexpected Prepare")
}
func (d *controlledOperationDB) Query(string, ...any) (sqliteiface.Rows, error) {
	return nil, errors.New("unexpected Query")
}
func (d *controlledOperationDB) Close() error { return nil }
func (d *controlledOperationDB) Interrupt()   { d.interrupts.Add(1) }
func (d *controlledOperationDB) Exec(query string, _ ...any) (sqliteiface.Result, error) {
	switch query {
	case "owner":
		close(d.ownerStarted)
		<-d.ownerRelease
	case "reused":
		close(d.reusedStarted)
		<-d.reusedRelease
	default:
		d.waiterReached.Store(true)
		return nil, errors.New("non-owner reached SQLite")
	}
	return contextBenchmarkResult{}, nil
}
