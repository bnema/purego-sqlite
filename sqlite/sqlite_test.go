package sqlite

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorString(t *testing.T) {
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

func TestErrorIs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		receiver *Error
		target   error
		want     bool
	}{
		{"same code, different message", ErrBusy, &Error{Code: ErrBusy.Code, Msg: "another message"}, true},
		{"different code", ErrBusy, ErrLocked, false},
		{"extended code", &Error{Code: ErrBusy.Code | (1 << 8)}, ErrBusy, false},
		{"typed nil target", ErrBusy, (*Error)(nil), false},
		{"nil target", ErrBusy, nil, false},
		{"nil receiver", nil, ErrBusy, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.receiver.Is(tc.target))
		})
	}
}
