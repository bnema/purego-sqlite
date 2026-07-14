package driver

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/bnema/purego-sqlite/sqlite/mocks"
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
	db := &contextBenchmarkDB{}
	c := &conn{db: db}
	ctx, cancel := context.WithCancel(context.Background())
	op, err := c.beginOperation(ctx)
	require.NoError(t, err)
	c.finishOperation(op)
	reused, err := c.beginOperation(context.Background())
	require.NoError(t, err)
	cancel()
	require.Never(t, func() bool { return db.interrupts.Load() != 0 }, 20*time.Millisecond, time.Millisecond)
	c.finishOperation(reused)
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
