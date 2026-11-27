package sqlite

import (
	"errors"
	"fmt"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// Error represents a SQLite error. Generated sentinels such as ErrBusy and
// ErrConstraintUnique identify result codes for use with errors.Is.
type Error struct {
	// Code is the primary SQLite result code.
	Code int
	// ExtendedCode is the extended result code, or zero when unknown.
	ExtendedCode int
	// Msg is the SQLite error message.
	Msg string
}

// Error formats the SQLite message and result code, followed by the extended
// code when it adds information.
func (e *Error) Error() string {
	if e.ExtendedCode != 0 && e.ExtendedCode != e.Code {
		return fmt.Sprintf("sqlite3: %s (%d, extended %d)", e.Msg, e.Code, e.ExtendedCode)
	}
	return fmt.Sprintf("sqlite3: %s (%d)", e.Msg, e.Code)
}

// Is reports whether target is a non-nil *Error with the same result code.
// A target with an ExtendedCode matches only that extended code; otherwise
// the target matches any error with the same primary Code. Messages are
// ignored, so errors.Is(err, ErrConstraint) and
// errors.Is(err, ErrConstraintUnique) both hold for a UNIQUE violation.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if e == nil || !ok || t == nil {
		return false
	}
	if t.ExtendedCode != 0 {
		return e.ExtendedCode == t.ExtendedCode
	}
	return e.Code == t.Code
}

// ErrNotAvailable reports that the loaded SQLite library lacks an optional
// function. Errors wrapping it name the missing C symbol.
var ErrNotAvailable = errors.New("sqlite: function not available in the loaded library")

func notAvailable(symbol string) error {
	return fmt.Errorf("%w: %s", ErrNotAvailable, symbol)
}

// staticError builds an Error for rc without a connection.
func staticError(rc int32) error {
	return newError(nil, rc)
}

// newError builds an Error for the result code rc, which is extended when
// Conn.ExtendedResultCodes is enabled. With a non-nil
// connection it reads the message and extended code of the most recent
// failure on that connection; otherwise it uses the static description of rc.
// When the connection's recorded error differs from rc, its message and
// extended code belong to another failure, so the static description is used.
func newError(db unsafe.Pointer, rc int32) *Error {
	if db == nil {
		err := &Error{Code: int(rc & 0xff), Msg: capi.Sqlite3Errstr(rc)}
		if rc > 0xff {
			err.ExtendedCode = int(rc)
		}
		return err
	}
	ext := capi.Sqlite3ExtendedErrcode(db)
	if ext&0xff != rc&0xff {
		// Some APIs fail without recording the error on the connection.
		return newError(nil, rc)
	}
	return &Error{Code: int(rc & 0xff), ExtendedCode: int(ext), Msg: capi.Sqlite3Errmsg(db)}
}
