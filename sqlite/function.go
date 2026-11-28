package sqlite

import (
	"sync/atomic"
	"unsafe"
)

// callbackScope is shared by all handles borrowed during one callback.
// Its zero value is valid; the trampoline invalidates it on return.
type callbackScope struct{ ended atomic.Bool }

func (s *callbackScope) invalidate() { s.ended.Store(true) }

// Context sets the result of a SQL function callback. It is only valid on
// the callback's goroutine during that callback. After return (or on a zero
// Context), void result methods do nothing and error-returning methods return ErrMisuse.
type Context struct {
	ptr   unsafe.Pointer
	scope *callbackScope
}

// Value is a borrowed SQL function argument. It is only valid on the
// callback's goroutine during that callback. After return (or on a zero
// Value), accessors return their Go zero values. Text and Blob return copies
// that remain valid after the callback.
type Value struct {
	ptr   unsafe.Pointer
	scope *callbackScope
}

func (c *Context) handle() (unsafe.Pointer, error) {
	if c == nil || c.ptr == nil || c.scope == nil || c.scope.ended.Load() {
		return nil, ErrMisuse
	}
	return c.ptr, nil
}

func (v *Value) handle() (unsafe.Pointer, error) {
	if v == nil || v.ptr == nil || v.scope == nil || v.scope.ended.Load() {
		return nil, ErrMisuse
	}
	return v.ptr, nil
}
