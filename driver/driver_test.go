package driver

import (
	"database/sql/driver"
	"testing"
	"time"

	"github.com/bnema/purego-sqlite/sqlite/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDriver_ImplementsInterface verifies compile-time interface satisfaction.
func TestDriver_ImplementsInterface(t *testing.T) {
	var _ driver.Driver = (*Driver)(nil)
	var _ driver.Conn = (*conn)(nil)
	var _ driver.Stmt = (*stmt)(nil)
	var _ driver.Rows = (*driverRows)(nil)
	var _ driver.Tx = (*tx)(nil)
}

// TestConn_Prepare verifies that conn.Prepare delegates to DB.Prepare.
func TestConn_Prepare(t *testing.T) {
	mockDB := mocks.NewMockDB(t)
	mockStmt := mocks.NewMockStmt(t)

	mockDB.EXPECT().Prepare("SELECT 1").Return(mockStmt, nil)

	c := &conn{db: mockDB}
	s, err := c.Prepare("SELECT 1")
	require.NoError(t, err)
	assert.NotNil(t, s)
}

// TestConn_BeginCommit verifies that Begin issues BEGIN and Commit issues COMMIT.
func TestConn_BeginCommit(t *testing.T) {
	mockDB := mocks.NewMockDB(t)

	mockDB.EXPECT().Exec("BEGIN").Return(nil, nil)
	mockDB.EXPECT().Exec("COMMIT").Return(nil, nil)

	c := &conn{db: mockDB}
	tx, err := c.Begin()
	require.NoError(t, err)
	require.NotNil(t, tx)

	err = tx.Commit()
	assert.NoError(t, err)
}

// TestStmtQueryCapturesDeclaredColumnTypes verifies query metadata is retained for row decoding.
func TestStmtQueryCapturesDeclaredColumnTypes(t *testing.T) {
	mockStmt := mocks.NewMockStmt(t)
	mockRows := mocks.NewMockRows(t)
	mockStmt.EXPECT().Query().Return(mockRows, nil)
	mockRows.EXPECT().ColumnDeclTypes().Return([]string{"TEXT", "DATETIME"}, nil)

	rows, err := (&stmt{s: mockStmt}).Query(nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"TEXT", "DATETIME"}, rows.(*driverRows).declTypes)
}

// TestConn_BeginRollback verifies that Begin issues BEGIN and Rollback issues ROLLBACK.
func TestConn_BeginRollback(t *testing.T) {
	mockDB := mocks.NewMockDB(t)

	mockDB.EXPECT().Exec("BEGIN").Return(nil, nil)
	mockDB.EXPECT().Exec("ROLLBACK").Return(nil, nil)

	c := &conn{db: mockDB}
	tx, err := c.Begin()
	require.NoError(t, err)
	require.NotNil(t, tx)

	err = tx.Rollback()
	assert.NoError(t, err)
}

type testRows struct {
	values    [][]any
	declTypes []string
	index     int
}

func (r *testRows) Next() bool {
	if r.index >= len(r.values) {
		return false
	}
	r.index++
	return true
}

func (r *testRows) Scan(dest ...any) error {
	for i, value := range r.values[r.index-1] {
		*(dest[i].(*any)) = value
	}
	return nil
}

func (r *testRows) Columns() ([]string, error)         { return nil, nil }
func (r *testRows) ColumnDeclTypes() ([]string, error) { return r.declTypes, nil }
func (r *testRows) Err() error                         { return nil }
func (r *testRows) Close() error                       { return nil }

func TestDriverRowsReusesScratchAndUsesDeclaredDatetimeTypes(t *testing.T) {
	source := &testRows{
		declTypes: []string{"TEXT", "DATETIME", "TEXT", "DATETIME"},
		values: [][]any{
			{"2024-01-02", "2024-01-02 03:04:05", "2024-01-02T03:04:05Z", nil},
			{"second", "2024-01-03 04:05:06", "ordinary text", "2024-01-04 05:06:07"},
		},
	}
	r := &driverRows{rows: source, declTypes: source.declTypes}
	dest := make([]driver.Value, 4)

	require.NoError(t, r.Next(dest))
	require.IsType(t, "", dest[0])
	require.IsType(t, time.Time{}, dest[1])
	require.IsType(t, "", dest[2])
	require.Nil(t, dest[3])
	valuesPtr := &r.values[0]
	ptrsPtr := &r.ptrs[0]

	require.NoError(t, r.Next(dest))
	require.Same(t, valuesPtr, &r.values[0])
	require.Same(t, ptrsPtr, &r.ptrs[0])
	require.IsType(t, time.Time{}, dest[1])
	require.IsType(t, "", dest[2])
	require.IsType(t, time.Time{}, dest[3])
}
