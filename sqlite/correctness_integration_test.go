//go:build integration

package sqlite_test

import (
	"math"
	"strconv"
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestLowLevelStatementExecution(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	stmt, err := db.Prepare("SELECT ?")
	require.NoError(t, err)
	defer stmt.Close()
	for _, want := range []int64{5, 10} {
		require.NoError(t, stmt.BindInt64(1, want))
		row, err := stmt.Step()
		require.NoError(t, err)
		require.True(t, row)
		require.Equal(t, want, stmt.ColumnInt64(0))
		row, err = stmt.Step()
		require.NoError(t, err)
		require.False(t, row)
		require.NoError(t, stmt.Reset())
	}
	require.NoError(t, stmt.ClearBindings())
	row, err := stmt.Step()
	require.NoError(t, err)
	require.True(t, row)
	require.Equal(t, sqlite.SQLITE_NULL, stmt.ColumnType(0))
}

func TestClosedHandlesRejectExecution(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	stmt, err := db.Prepare("SELECT 1")
	require.NoError(t, err)
	require.NoError(t, stmt.Close())
	require.NoError(t, db.Close())
	_, err = db.Prepare("SELECT 1")
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	_, err = db.Exec("SELECT 1")
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	_, err = db.Query("SELECT 1")
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	_, err = stmt.Exec()
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	_, err = stmt.Query()
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	_, err = stmt.Step()
	require.ErrorIs(t, err, sqlite.ErrMisuse)
	require.ErrorIs(t, stmt.Reset(), sqlite.ErrMisuse)
	require.ErrorIs(t, stmt.ClearBindings(), sqlite.ErrMisuse)
}

func TestInterruptConcurrentWithClose(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		db.Interrupt()
		close(started)
		for range 1000 {
			db.Interrupt()
		}
	}()
	<-started
	err = db.Close()
	<-done
	require.NoError(t, err)
}

func TestLimitRejectsOutOfRangeArgument(t *testing.T) {
	if strconv.IntSize <= 32 {
		t.Skip("all Go ints fit the C argument")
	}
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	id := sqlite.SQLITE_LIMIT_LENGTH
	before, err := db.Limit(id, -1)
	require.NoError(t, err)
	tooSmall := int64(math.MinInt32) - 1
	_, err = db.Limit(id, int(tooSmall))
	require.ErrorIs(t, err, sqlite.ErrRange)
	tooBig := int64(math.MaxInt32) + 1
	_, err = db.Limit(id, int(tooBig))
	require.ErrorIs(t, err, sqlite.ErrRange)
	after, err := db.Limit(id, -1)
	require.NoError(t, err)
	require.Equal(t, before, after)
}
