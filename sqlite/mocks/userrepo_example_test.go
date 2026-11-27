package mocks_test

import (
	"fmt"
	"testing"

	"bnema.dev/purego-sqlite/sqlite/mocks"
	"bnema.dev/purego-sqlite/sqlite/sqliteiface"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type UserRepo struct {
	db sqliteiface.DB
}

func New(db sqliteiface.DB) *UserRepo {
	return &UserRepo{db: db}
}

func (r *UserRepo) GetName(id int) (string, error) {
	rows, err := r.db.Query("SELECT name FROM users WHERE id = ?", id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("user %d not found", id)
	}
	var name string
	if err := rows.Scan(&name); err != nil {
		return "", err
	}
	return name, nil
}

func TestGetName(t *testing.T) {
	// Create mocks — expectations are auto-asserted on cleanup
	mockDB := mocks.NewMockDB(t)
	mockRows := mocks.NewMockRows(t)

	// Set up the call chain
	mockDB.EXPECT().
		Query("SELECT name FROM users WHERE id = ?", []any{42}).
		Return(mockRows, nil)
	mockRows.EXPECT().Next().Return(true)
	mockRows.EXPECT().Scan(mock.Anything).RunAndReturn(func(dest ...any) error {
		*(dest[0].(*string)) = "Alice"
		return nil
	})
	mockRows.EXPECT().Close().Return(nil)

	// Test
	repo := New(mockDB)
	name, err := repo.GetName(42)
	require.NoError(t, err)
	require.Equal(t, "Alice", name)
}
