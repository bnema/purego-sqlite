package sqlite

import (
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// Backup copies a database between connections, created by Conn.Backup.
// A Backup must not be copied. Close it before closing either Conn.
type Backup struct {
	noCopy noCopy
	dst    *Conn // reports initialization and finish errors
	src    *Conn
	ptr    unsafe.Pointer // sqlite3_backup* handle
}

func errBackupClosed() error { return &Error{Code: SQLITE_MISUSE, Msg: "backup is closed"} }

// Backup starts copying database srcName of src into database dstName of
// the receiver, for example "main" to "main". Copy pages with Step, then Close.
func (dst *Conn) Backup(dstName string, src *Conn, srcName string) (*Backup, error) {
	dstPtr, err := dst.handle()
	if err != nil {
		return nil, err
	}
	srcPtr, err := src.handle()
	if err != nil {
		return nil, err
	}
	if err := checkCString("destination schema", dstName); err != nil {
		return nil, err
	}
	if err := checkCString("source schema", srcName); err != nil {
		return nil, err
	}
	ptr := capi.Sqlite3BackupInit(dstPtr, dstName, srcPtr, srcName)
	if ptr == nil {
		// sqlite3_backup_init reports its failure on the destination.
		return nil, dst.lastError(capi.Sqlite3ExtendedErrcode(dstPtr))
	}
	return &Backup{dst: dst, src: src, ptr: ptr}, nil
}

// withCallbackErr adds callback errors from either connection; a backup step
// can run the busy handler of the source or the destination.
func (bk *Backup) withCallbackErr(err error) error {
	return bk.src.withCallbackErr(bk.dst.withCallbackErr(err))
}

// handle returns the open sqlite3_backup* handle while both connections are open.
func (bk *Backup) handle() (unsafe.Pointer, error) {
	if bk == nil || bk.ptr == nil || bk.dst == nil || bk.dst.ptr == nil || bk.src == nil || bk.src.ptr == nil {
		return nil, errBackupClosed()
	}
	return bk.ptr, nil
}

// Close releases the backup and reports an error from an earlier Step, if
// any. Closing a closed Backup returns nil.
func (bk *Backup) Close() error {
	if bk == nil || bk.ptr == nil {
		return nil
	}
	rc := capi.Sqlite3BackupFinish(bk.ptr)
	bk.ptr = nil
	if rc != capi.SQLITE_OK {
		return bk.dst.lastError(rc)
	}
	return nil
}
