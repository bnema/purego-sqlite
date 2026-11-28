package sqlite

import (
	"errors"
	"fmt"
	"sync"

	"bnema.dev/purego"
)

// registry stores Go callback payloads behind nonzero, nonreusable ABI IDs.
// A registry must not be copied after first use.
type registry[T any] struct {
	mu   sync.RWMutex
	last uint64
	vals map[uintptr]T
}

func (r *registry[T]) add(v T) uintptr {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == uint64(^uintptr(0)) {
		panic("sqlite3: callback registry IDs exhausted")
	}
	r.last++
	id := uintptr(r.last)
	if r.vals == nil {
		r.vals = make(map[uintptr]T)
	}
	r.vals[id] = v
	return id
}

func (r *registry[T]) get(id uintptr) (T, bool) {
	r.mu.RLock()
	v, ok := r.vals[id]
	r.mu.RUnlock()
	return v, ok
}

func (r *registry[T]) remove(id uintptr) {
	r.mu.Lock()
	delete(r.vals, id)
	r.mu.Unlock()
}

func (r *registry[T]) len() int {
	r.mu.RLock()
	n := len(r.vals)
	r.mu.RUnlock()
	return n
}

type hookKind uint8

var hookRegistry registry[any]

// releaseHook removes a connection-owned payload after SQLite has stopped
// using it. It does not unregister the native hook or free the trampoline.
func (db *Conn) releaseHook(kind hookKind) {
	if id, ok := db.ownedHooks[kind]; ok {
		delete(db.ownedHooks, kind)
		hookRegistry.remove(id)
	}
}

// CallbackPanicError reports a recovered panic from a SQLite callback.
type CallbackPanicError struct {
	Value any
	Where string
}

func (e *CallbackPanicError) Error() string {
	return fmt.Sprintf("sqlite3: panic in %s callback: %v", e.Where, e.Value)
}

func (e *CallbackPanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// capturePanic must be deferred directly by a trampoline. It records the
// first panic until the owning connection takes it.
func capturePanic(owner *Conn, where string) {
	if v := recover(); v != nil {
		owner.callbackMu.Lock()
		if owner.callbackErr == nil {
			owner.callbackErr = &CallbackPanicError{Value: v, Where: where}
		}
		owner.callbackMu.Unlock()
	}
}

func (db *Conn) takeCallbackErr() error {
	db.callbackMu.Lock()
	err := db.callbackErr
	db.callbackErr = nil
	db.callbackMu.Unlock()
	return err
}

func (db *Conn) withCallbackErr(err error) error {
	if callbackErr := db.takeCallbackErr(); callbackErr != nil {
		if err == nil {
			// SQLite can finish a short sort without checking its interrupt flag.
			if p, ok := callbackErr.(*CallbackPanicError); ok && p.Where == collationCallbackName {
				return errors.Join(ErrInterrupt, callbackErr)
			}
			return callbackErr
		}
		return errors.Join(err, callbackErr)
	}
	return err
}

// allocateCallback is a test seam for counting native trampoline allocations.
var allocateCallback = purego.NewCallback

// newCallbackOnce lazily allocates a shared native trampoline. Callers must
// assign fn to its generated callback type to check the native ABI.
func newCallbackOnce[F any](fn F) func() uintptr {
	return sync.OnceValue(func() uintptr { return allocateCallback(fn) })
}
