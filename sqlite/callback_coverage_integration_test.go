//go:build integration

package sqlite

import (
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

func queryOne(t *testing.T, db *Conn, q string, dest ...any) {
	t.Helper()
	rows, err := db.Query(q)
	require.NoError(t, err)
	defer rows.Close()
	require.True(t, rows.Next(), "%v", rows.Err())
	require.NoError(t, rows.Scan(dest...))
}

// Value accessors and result setters against a real SQLite.
func TestFunctionValuesAndResults(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	// Variadic: report the argument count and each argument's type and value.
	require.NoError(t, db.CreateFunction("go_types", -1, SQLITE_DETERMINISTIC|SQLITE_INNOCUOUS, func(ctx *Context, args []*Value) {
		switch {
		case len(args) == 0:
			ctx.ResultErrorCode(int(capi.SQLITE_CONSTRAINT))
		case args[0].Type() == SQLITE_FLOAT:
			ctx.ResultDouble(args[0].Double() * 2)
		case args[0].Type() == SQLITE_TEXT && args[0].Text() == "nomem":
			ctx.ResultErrorNoMem()
		case args[0].Type() == SQLITE_TEXT && args[0].Text() == "big":
			ctx.ResultErrorTooBig()
		case args[0].Type() == SQLITE_TEXT:
			ctx.ResultError("bad " + args[0].Text())
		case args[0].Type() == SQLITE_BLOB:
			ctx.ResultInt64(int64(args[0].Bytes()))
		default:
			if err := ctx.ResultZeroBlob64(uint64(len(args))); err != nil {
				ctx.ResultError(err.Error())
			}
		}
	}))
	var f float64
	queryOne(t, db, "SELECT go_types(1.25)", &f)
	require.Equal(t, 2.5, f)
	var n int64
	queryOne(t, db, "SELECT go_types(x'0102')", &n)
	require.EqualValues(t, 2, n)
	var zero []byte
	queryOne(t, db, "SELECT go_types(NULL, 1, 2)", &zero)
	require.Equal(t, []byte{0, 0, 0}, zero)

	for _, tc := range []struct {
		sql  string
		want error
		msg  string
	}{
		{"SELECT go_types()", ErrConstraint, ""},
		{"SELECT go_types('x')", ErrError, "bad x"},
		{"SELECT go_types('nomem')", ErrNoMem, ""},
		{"SELECT go_types('big')", ErrToobig, ""},
	} {
		_, err := db.Exec(tc.sql)
		require.ErrorIs(t, err, tc.want, tc.sql)
		if tc.msg != "" {
			require.ErrorContains(t, err, tc.msg)
		}
	}
}

func TestFunctionRegistrationValidation(t *testing.T) {
	db, err := Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	noop := func(*Context, []*Value) {}
	before := scalarFunctions.len()
	require.ErrorIs(t, db.CreateFunction("f", -2, 0, noop), ErrRange)
	require.ErrorIs(t, db.CreateFunction("f", 0, 1<<30, noop), ErrRange)
	require.ErrorIs(t, db.CreateFunction("f\x00g", 0, 0, noop), ErrMisuse)
	require.ErrorIs(t, db.CreateCollation("c\x00d", nil), ErrMisuse)
	require.Equal(t, before, scalarFunctions.len())
}

func TestAuthorizerAndHandlerResults(t *testing.T) {
	hooksBefore := hookRegistry.len()
	db, err := Open(":memory:")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE t(a, secret); INSERT INTO t VALUES(1, 'x')")
	require.NoError(t, err)

	// IGNORE on a column read replaces its value with NULL; DENY fails Prepare.
	require.NoError(t, db.SetAuthorizer(func(action int, table, column, _, _ string) AuthResult {
		if action == capi.SQLITE_READ && column == "secret" {
			return AuthIgnore
		}
		if action == capi.SQLITE_DELETE {
			return AuthDeny
		}
		return AuthOK
	}))
	var a int64
	var secret any
	queryOne(t, db, "SELECT a, secret FROM t", &a, &secret)
	require.EqualValues(t, 1, a)
	require.Nil(t, secret)
	_, err = db.Prepare("DELETE FROM t")
	require.ErrorIs(t, err, ErrAuth)
	require.NoError(t, db.SetAuthorizer(nil))

	// The update hook reports UPDATE and DELETE operations.
	var ops []int
	require.NoError(t, db.UpdateHook(func(op int, _, _ string, _ int64) { ops = append(ops, op) }))
	// The WHERE clause avoids the truncate optimization, which skips the hook.
	_, err = db.Exec("UPDATE t SET a = 2; DELETE FROM t WHERE a = 2")
	require.NoError(t, err)
	require.Equal(t, []int{capi.SQLITE_UPDATE, capi.SQLITE_DELETE}, ops)
	require.NoError(t, db.UpdateHook(nil))

	// A progress handler returning true interrupts the statement.
	require.NoError(t, db.ProgressHandler(1, func() bool { return true }))
	_, err = db.Exec("SELECT count(*) FROM t")
	require.ErrorIs(t, err, ErrInterrupt)
	require.NoError(t, db.ProgressHandler(0, nil))
	require.Equal(t, hooksBefore, hookRegistry.len())
}
