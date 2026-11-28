//go:build linux && (amd64 || arm64 || loong64 || ppc64le || riscv64 || s390x)

package sqlite

import (
	"syscall"
	"testing"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
	"github.com/stretchr/testify/require"
)

func TestOversizedCallbackResults(t *testing.T) {
	data, err := syscall.Mmap(-1, 0, 1<<31, syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Skipf("cannot reserve oversized buffer: %v", err)
	}
	defer func() { require.NoError(t, syscall.Munmap(data)) }()
	var token byte
	c := &Context{ptr: unsafe.Pointer(&token), scope: &callbackScope{}}
	stub(t, &capi.Sqlite3ResultBlob, func(unsafe.Pointer, unsafe.Pointer, int32, uintptr) { t.Fatal("called blob setter") })
	stub(t, &capi.Sqlite3ResultText, func(unsafe.Pointer, string, int32, uintptr) { t.Fatal("called text setter") })
	stub(t, &capi.Sqlite3ResultError, func(unsafe.Pointer, string, int32) { t.Fatal("called error setter") })
	calls := 0
	stub(t, &capi.Sqlite3ResultErrorToobig, func(p unsafe.Pointer) { require.Equal(t, c.ptr, p); calls++ })
	c.ResultBlob(data)
	s := unsafe.String(unsafe.SliceData(data), len(data))
	c.ResultText(s)
	c.ResultError(s)
	require.Equal(t, 3, calls)
}
