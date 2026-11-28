//go:build integration

package sqlite

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/capi"

	"github.com/stretchr/testify/require"
)

func TestScalarFunction(t *testing.T) {
	baseline := scalarFunctions.len()
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()); require.Equal(t, baseline, scalarFunctions.len()) })
	var savedCtx *Context
	var savedValue *Value
	require.NoError(t, db.CreateFunction("go_echo", 2, SQLITE_DETERMINISTIC, func(ctx *Context, args []*Value) {
		savedCtx, savedValue = ctx, args[1]
		switch args[0].Int64() {
		case 1:
			ctx.ResultInt64(args[1].Int64())
		case 2:
			ctx.ResultText(args[1].Text())
		case 3:
			ctx.ResultBlob(args[1].Blob())
		default:
			ctx.ResultNull()
		}
	}))
	rows, err := db.Query("SELECT go_echo(1, 42), go_echo(2, ?), go_echo(3, x'610062'), go_echo(0, NULL)", "a\x00b")
	require.NoError(t, err)
	require.True(t, rows.Next(), "%v", rows.Err())
	var n int64
	var text string
	var blob []byte
	var null any
	require.NoError(t, rows.Scan(&n, &text, &blob, &null))
	require.Equal(t, int64(42), n)
	require.Equal(t, "a\x00b", text)
	require.Equal(t, []byte{'a', 0, 'b'}, blob)
	require.Nil(t, null)
	require.Zero(t, savedValue.Type())
	require.ErrorIs(t, savedCtx.ResultZeroBlob64(0), ErrMisuse)
	require.NoError(t, rows.Close())

	require.NoError(t, db.CreateFunction("go_echo", 2, 0, func(ctx *Context, _ []*Value) {
		inner, err := db.Query("SELECT 1")
		if err != nil {
			panic(err)
		}
		defer inner.Close()
		if !inner.Next() {
			panic("missing nested row")
		}
		var n int64
		if err := inner.Scan(&n); err != nil {
			panic(err)
		}
		ctx.ResultInt64(n)
	}))
	require.Equal(t, baseline+1, scalarFunctions.len())
	rows, err = db.Query("SELECT go_echo(0,NULL)")
	require.NoError(t, err)
	require.True(t, rows.Next(), "%v", rows.Err())
	require.NoError(t, rows.Scan(&n))
	require.Equal(t, int64(1), n)
	require.NoError(t, rows.Close())
	require.NoError(t, db.CreateFunction("go_echo", 2, 0, nil))
	require.Equal(t, baseline, scalarFunctions.len())
	require.Error(t, db.CreateFunction(strings.Repeat("x", 256), 0, 0, func(*Context, []*Value) {}))
	require.Equal(t, baseline, scalarFunctions.len())

	cause := errors.New("scalar panic")
	require.NoError(t, db.CreateFunction("go_fail", 0, 0, func(ctx *Context, _ []*Value) {
		ctx.ResultInt64(7)
		panic(cause)
	}))
	stmt, err := db.Prepare("SELECT go_fail()")
	require.NoError(t, err)
	defer stmt.Close()
	row, err := stmt.Step()
	require.False(t, row)
	var panicErr *CallbackPanicError
	var sqliteErr *Error
	require.ErrorAs(t, err, &panicErr)
	require.ErrorAs(t, err, &sqliteErr)
	require.ErrorIs(t, err, cause)
	require.Contains(t, sqliteErr.Msg, "panic in Go function")
}

func TestScalarFunctionRegistrationScale(t *testing.T) {
	// Start cold even when other tests have already used the shared callbacks.
	stub(t, &scalarCallback, newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback1](callScalar))
	stub(t, &scalarDestroy, newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback4](scalarFunctions.remove))
	allocate := allocateCallback
	allocations := 0
	stub(t, &allocateCallback, func(fn any) uintptr {
		allocations++
		return allocate(fn)
	})
	db, err := Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.Zero(t, scalarFunctions.len())
	for i := range 5000 {
		require.NoError(t, db.CreateFunction(fmt.Sprintf("go_scale_%d", i), 0, 0, func(*Context, []*Value) {}))
	}
	require.Equal(t, 5000, scalarFunctions.len())
	require.Equal(t, 2, allocations, "one scalar trampoline and one destructor")
	require.NoError(t, db.Close())
	require.Zero(t, scalarFunctions.len())
}
