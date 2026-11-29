package sqlite

import (
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// Blob is an open incremental BLOB handle created by Conn.BlobOpen. A Blob
// must not be copied. Close it before closing its Conn.
type Blob struct {
	noCopy noCopy
	db     *Conn
	ptr    unsafe.Pointer // sqlite3_blob* handle
}

func errBlobClosed() error { return &Error{Code: SQLITE_MISUSE, Msg: "blob is closed"} }

// handle returns the open sqlite3_blob* handle of a blob whose connection is
// still open.
func (b *Blob) handle() (unsafe.Pointer, error) {
	if b == nil || b.ptr == nil || b.db == nil || b.db.ptr == nil {
		return nil, errBlobClosed()
	}
	return b.ptr, nil
}

// lastError creates an Error from the last SQLite error on the blob's connection.
func (b *Blob) lastError(rc int32) error {
	return b.db.lastError(rc)
}

func (b *Blob) withCallbackErr(err error) error { return b.db.withCallbackErr(err) }

// Close closes the blob handle. Closing a closed Blob returns nil.
func (b *Blob) Close() error {
	if b == nil || b.ptr == nil {
		return nil
	}
	rc := capi.Sqlite3BlobClose(b.ptr)
	b.ptr = nil
	// Closing can commit an autocommit write, which runs commit hooks.
	if rc != capi.SQLITE_OK {
		return b.db.withCallbackErr(b.db.lastError(rc))
	}
	return b.db.withCallbackErr(nil)
}
