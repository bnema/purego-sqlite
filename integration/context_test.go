//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "github.com/bnema/purego-sqlite/driver"
	"github.com/stretchr/testify/require"
)

func singleConnectionDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

func TestContextCancellationLeavesSingleConnectionHealthy(t *testing.T) {
	db := singleConnectionDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	rows, err := db.QueryContext(ctx, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n) SELECT x FROM n`)
	require.NoError(t, err)

	result := make(chan error, 1)
	go func() {
		for rows.Next() {
			var n int
			if err := rows.Scan(&n); err != nil {
				result <- err
				return
			}
		}
		result <- rows.Err()
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
	require.NoError(t, rows.Close())

	var one int
	require.NoError(t, db.QueryRowContext(context.Background(), "SELECT 1").Scan(&one))
	require.Equal(t, 1, one)
}

func TestContextRowsCloseAndExhaustionReleaseConnection(t *testing.T) {
	db := singleConnectionDB(t)

	rows, err := db.QueryContext(context.Background(), "SELECT 1 UNION ALL SELECT 2")
	require.NoError(t, err)
	require.NoError(t, rows.Close())
	var one int
	require.NoError(t, db.QueryRowContext(context.Background(), "SELECT 1").Scan(&one))

	rows, err = db.QueryContext(context.Background(), "SELECT 1")
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.False(t, rows.Next()) // exhaustion must release the driver's operation token.
	require.NoError(t, rows.Err())
	require.NoError(t, db.QueryRowContext(context.Background(), "SELECT 1").Scan(&one))
}

func TestCompletedContextCannotInterruptReusedConnection(t *testing.T) {
	db := singleConnectionDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	rows, err := db.QueryContext(ctx, "SELECT 1")
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())

	// Cancellation races with a later operation on the same pooled connection.
	// The completed query has unregistered, so this cannot interrupt SELECT 1.
	cancel()
	var one int
	err = db.QueryRowContext(context.Background(), "SELECT 1").Scan(&one)
	require.False(t, errors.Is(err, context.Canceled))
	require.NoError(t, err)
	require.Equal(t, 1, one)
}
