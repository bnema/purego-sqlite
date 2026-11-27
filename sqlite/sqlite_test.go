package sqlite

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorPrimaryString(t *testing.T) {
	e := &Error{Code: 1, Msg: "SQL logic error"}
	assert.Equal(t, "sqlite3: SQL logic error (1)", e.Error())
}

func TestErrorInterface(t *testing.T) {
	var err error = &Error{Code: 14, Msg: "unable to open database file"}
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sqlite3:")
	assert.Contains(t, err.Error(), "14")
}

func TestResultValues(t *testing.T) {
	r := &Result{lastID: 42, changes: 3}

	lastID, err := r.LastInsertId()
	require.NoError(t, err)
	assert.Equal(t, int64(42), lastID)

	affected, err := r.RowsAffected()
	require.NoError(t, err)
	assert.Equal(t, int64(3), affected)
}

func TestResultZero(t *testing.T) {
	r := &Result{}

	lastID, err := r.LastInsertId()
	require.NoError(t, err)
	assert.Equal(t, int64(0), lastID)

	affected, err := r.RowsAffected()
	require.NoError(t, err)
	assert.Equal(t, int64(0), affected)
}

func TestErrorString(t *testing.T) {
	assert.Equal(t, "sqlite3: UNIQUE constraint failed: t.id (19, extended 2067)",
		(&Error{Code: SQLITE_CONSTRAINT, ExtendedCode: SQLITE_CONSTRAINT_UNIQUE, Msg: "UNIQUE constraint failed: t.id"}).Error())
	assert.Equal(t, "sqlite3: database is locked (5)", (&Error{Code: SQLITE_BUSY, ExtendedCode: SQLITE_BUSY, Msg: "database is locked"}).Error())
}

func TestErrorIs(t *testing.T) {
	unique := &Error{Code: SQLITE_CONSTRAINT, ExtendedCode: SQLITE_CONSTRAINT_UNIQUE, Msg: "UNIQUE constraint failed"}
	for _, tc := range []struct {
		name     string
		receiver *Error
		target   error
		want     bool
	}{
		{"same code, different message", ErrBusy, &Error{Code: ErrBusy.Code, Msg: "another message"}, true},
		{"different code", ErrBusy, ErrLocked, false},
		{"extended error matches primary target", &Error{Code: SQLITE_BUSY, ExtendedCode: SQLITE_BUSY_SNAPSHOT}, ErrBusy, true},
		{"extended error matches its extended target", unique, ErrConstraintUnique, true},
		{"extended error matches its primary target", unique, ErrConstraint, true},
		{"extended error rejects another extended target", unique, ErrConstraintForeignKey, false},
		{"primary-only error rejects extended target", &Error{Code: SQLITE_CONSTRAINT}, ErrConstraintUnique, false},
		{"typed nil target", ErrBusy, (*Error)(nil), false},
		{"nil target", ErrBusy, nil, false},
		{"nil receiver", nil, ErrBusy, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.receiver.Is(tc.target))
		})
	}
	assert.True(t, errors.Is(fmt.Errorf("wrapped: %w", unique), ErrConstraintUnique))
}

func TestGeneratedSentinels(t *testing.T) {
	assert.Equal(t, SQLITE_NOMEM, ErrNoMem.Code)
	assert.Zero(t, ErrNoMem.ExtendedCode)
	assert.Equal(t, SQLITE_CONSTRAINT, ErrConstraintUnique.Code)
	assert.Equal(t, SQLITE_CONSTRAINT_UNIQUE, ErrConstraintUnique.ExtendedCode)
	assert.Equal(t, SQLITE_IOERR_SHORT_READ, ErrIoerrShortRead.ExtendedCode)
}
