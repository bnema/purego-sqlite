package sqlite

import (
	"testing"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

func TestCallbackScope(t *testing.T) {
	var token byte
	scope := &callbackScope{}
	c := &Context{ptr: unsafe.Pointer(&token), scope: scope}
	v := &Value{ptr: c.ptr, scope: scope}
	stub(t, &capi.Sqlite3ValueInt64, func(unsafe.Pointer) int64 { return 42 })
	require.EqualValues(t, 42, v.Int64())
	scope.invalidate()
	// An ended scope must not reach SQLite.
	fail := func(name string) func() { return func() { t.Fatalf("%s called on an ended scope", name) } }
	stub(t, &capi.Sqlite3ResultInt64, func(unsafe.Pointer, int64) { fail("result_int64")() })
	stub(t, &capi.Sqlite3ResultDouble, func(unsafe.Pointer, float64) { fail("result_double")() })
	stub(t, &capi.Sqlite3ResultNull, func(unsafe.Pointer) { fail("result_null")() })
	stub(t, &capi.Sqlite3ResultText, func(unsafe.Pointer, string, int32, uintptr) { fail("result_text")() })
	stub(t, &capi.Sqlite3ResultBlob, func(unsafe.Pointer, unsafe.Pointer, int32, uintptr) { fail("result_blob")() })
	stub(t, &capi.Sqlite3ResultError, func(unsafe.Pointer, string, int32) { fail("result_error")() })
	stub(t, &capi.Sqlite3ResultErrorCode, func(unsafe.Pointer, int32) { fail("result_error_code")() })
	stub(t, &capi.Sqlite3ResultErrorNomem, func(unsafe.Pointer) { fail("result_error_nomem")() })
	stub(t, &capi.Sqlite3ResultErrorToobig, func(unsafe.Pointer) { fail("result_error_toobig")() })
	for _, v := range []*Value{v, {}, nil} {
		require.Zero(t, v.Type())
		require.Zero(t, v.NumericType())
		require.Zero(t, v.Int64())
		require.Zero(t, v.Double())
		require.Empty(t, v.Text())
		require.Nil(t, v.Blob())
		require.Zero(t, v.Bytes())
		require.False(t, v.NoChange())
		require.False(t, v.FromBind())
	}
	for _, c := range []*Context{c, {}, nil} {
		c.ResultInt64(1)
		c.ResultDouble(1)
		c.ResultNull()
		c.ResultText("x")
		c.ResultBlob([]byte{1})
		c.ResultError("x")
		c.ResultErrorCode(1)
		c.ResultErrorNoMem()
		c.ResultErrorTooBig()
		require.ErrorIs(t, c.ResultZeroBlob64(1), ErrMisuse)
	}
}

func TestCallbackValueCopies(t *testing.T) {
	var token byte
	v := &Value{ptr: unsafe.Pointer(&token), scope: &callbackScope{}}
	data := []byte{'a', 0, 'b'}
	stub(t, &capi.Sqlite3ValueText, func(unsafe.Pointer) *byte { return &data[0] })
	stub(t, &capi.Sqlite3ValueBlob, func(unsafe.Pointer) unsafe.Pointer { return unsafe.Pointer(&data[0]) })
	stub(t, &capi.Sqlite3ValueBytes, func(unsafe.Pointer) int32 { return int32(len(data)) })
	text, blob := v.Text(), v.Blob()
	data[0] = 'z'
	v.scope.invalidate()
	require.Equal(t, "a\x00b", text)
	require.Equal(t, []byte{'a', 0, 'b'}, blob)
}

func TestCallbackSizedResults(t *testing.T) {
	var token byte
	c := &Context{ptr: unsafe.Pointer(&token), scope: &callbackScope{}}
	textCalls, blobCalls, errorCalls, tooBig := 0, 0, 0, 0
	stub(t, &capi.Sqlite3ResultText, func(ctx unsafe.Pointer, s string, n int32, dtor uintptr) {
		textCalls++
		require.Equal(t, c.ptr, ctx)
		require.Equal(t, "a\x00b", s)
		require.EqualValues(t, 3, n)
		require.Equal(t, transientDestructor, dtor)
	})
	stub(t, &capi.Sqlite3ResultBlob, func(ctx, p unsafe.Pointer, n int32, dtor uintptr) {
		blobCalls++
		require.Equal(t, c.ptr, ctx)
		require.Equal(t, transientDestructor, dtor)
		switch blobCalls {
		case 1:
			require.Equal(t, []byte{1, 0, 2}, unsafe.Slice((*byte)(p), n))
		case 2:
			require.Nil(t, p)
			require.Zero(t, n)
		case 3:
			require.NotNil(t, p)
			require.Zero(t, n)
		}
	})
	stub(t, &capi.Sqlite3ResultError, func(ctx unsafe.Pointer, s string, n int32) {
		errorCalls++
		require.Equal(t, c.ptr, ctx)
		require.Equal(t, "a\x00b", s)
		require.EqualValues(t, 3, n)
	})
	stub(t, &capi.Sqlite3ResultErrorToobig, func(ctx unsafe.Pointer) { require.Equal(t, c.ptr, ctx); tooBig++ })
	c.ResultText("a\x00b")
	c.ResultBlob([]byte{1, 0, 2})
	c.ResultBlob(nil)
	c.ResultBlob([]byte{})
	c.ResultError("a\x00b")
	require.Equal(t, 1, textCalls)
	require.Equal(t, 3, blobCalls)
	require.Equal(t, 1, errorCalls)
	require.Zero(t, tooBig)
}

func TestCloseReleasesLeftoverAggregate(t *testing.T) {
	db := fakeConn()
	id := aggregateInstances.add(&aggregateInstance{owner: db})
	other := aggregateInstances.add(&aggregateInstance{})
	t.Cleanup(func() { aggregateInstances.remove(id); aggregateInstances.remove(other) })
	db.ownedAggregates = map[uintptr]struct{}{id: {}}
	stub(t, &capi.Sqlite3CloseV2, func(unsafe.Pointer) int32 { return capi.SQLITE_OK })
	require.NoError(t, db.Close())
	_, ok := aggregateInstances.get(id)
	require.False(t, ok)
	_, ok = aggregateInstances.get(other)
	require.True(t, ok)
	require.Empty(t, db.ownedAggregates)
}
