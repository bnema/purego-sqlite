package sqlite

import (
	"strings"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// C string helpers used by hand-written and generated wrappers.

// nullableCString returns nil for "" and otherwise a NUL-terminated copy of s.
// Callers keep the result alive until the C call returns.
func nullableCString(s string) *byte {
	if s == "" {
		return nil
	}
	b := make([]byte, len(s)+1)
	copy(b, s)
	return &b[0]
}

// goString copies a NUL-terminated C string borrowed from SQLite; nil gives "".
func goString(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

// goStringAddr is goString for C strings returned as addresses.
func goStringAddr(addr uintptr) string {
	// Convert through a pointer-sized load so go vet does not flag the
	// uintptr conversion; the address points to C memory, not the Go heap.
	return goString(*(**byte)(unsafe.Pointer(&addr)))
}

// ownedString copies a C string allocated by SQLite, then frees it with sqlite3_free.
func ownedString(p *byte) string {
	if p == nil {
		return ""
	}
	s := goString(p)
	capi.Sqlite3Free(unsafe.Pointer(p))
	return s
}

// withErrmsg frees an error message allocated by SQLite. If err is a SQLite
// Error, the message replaces its generic connection message.
func withErrmsg(err error, msg *byte) error {
	text := ownedString(msg)
	if e, ok := err.(*Error); ok && e != nil && text != "" {
		copy := *e
		copy.Msg = text
		return &copy
	}
	return err
}

func checkCString(name, value string) error {
	if strings.IndexByte(value, 0) >= 0 {
		return &Error{Code: SQLITE_MISUSE, Msg: name + " contains an embedded NUL"}
	}
	return nil
}
