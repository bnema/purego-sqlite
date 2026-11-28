package sqlite

import (
	"sync/atomic"
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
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

// FunctionFlag describes properties of an application-defined SQL function.
type FunctionFlag int

const (
	SQLITE_DETERMINISTIC FunctionFlag = capi.SQLITE_DETERMINISTIC
	SQLITE_DIRECTONLY    FunctionFlag = capi.SQLITE_DIRECTONLY
	SQLITE_INNOCUOUS     FunctionFlag = capi.SQLITE_INNOCUOUS
	SQLITE_SUBTYPE       FunctionFlag = capi.SQLITE_SUBTYPE
)

type scalarFunction struct {
	owner *Conn
	call  func(*Context, []*Value)
}

var scalarFunctions registry[scalarFunction]

var scalarDestroy = newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback4](scalarFunctions.remove)
var scalarCallback = newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback1](callScalar)

// CreateFunction registers a UTF-8 scalar SQL function. Pass nil to remove
// the function for this name and arity. An arity of -1 accepts any number of
// arguments. The context and arguments must not be used after fn returns.
func (db *Conn) CreateFunction(name string, nArg int, flags FunctionFlag, fn func(ctx *Context, args []*Value)) error {
	ptr, n, err := db.functionRegistration(name, nArg, flags)
	if err != nil {
		return err
	}
	var id, call, destroy uintptr
	if fn != nil {
		if capi.Sqlite3UserData == nil {
			return notAvailable("sqlite3_user_data")
		}
		if capi.Sqlite3ResultError == nil {
			return notAvailable("sqlite3_result_error")
		}
		call, destroy = scalarCallback(), scalarDestroy()
		id = scalarFunctions.add(scalarFunction{owner: db, call: fn})
	}
	// SQLite owns cleanup via xDestroy even when registration fails.
	if rc := capi.Sqlite3CreateFunctionV2(ptr, name, n, int32(flags)|capi.SQLITE_UTF8, id, call, 0, 0, destroy); rc != capi.SQLITE_OK {
		return db.lastError(rc)
	}
	return nil
}

func (db *Conn) functionRegistration(name string, nArg int, flags FunctionFlag) (unsafe.Pointer, int32, error) {
	ptr, err := db.handle()
	if err != nil {
		return nil, 0, err
	}
	if err := checkCString("function name", name); err != nil {
		return nil, 0, err
	}
	n, ok := int32Arg(nArg)
	if !ok || n < -1 {
		return nil, 0, argRangeError("nArg")
	}
	if flags & ^(SQLITE_DETERMINISTIC|SQLITE_DIRECTONLY|SQLITE_INNOCUOUS|SQLITE_SUBTYPE) != 0 {
		return nil, 0, argRangeError("flags")
	}
	if capi.Sqlite3CreateFunctionV2 == nil {
		return nil, 0, notAvailable("sqlite3_create_function_v2")
	}
	return ptr, n, nil
}

func callScalar(ptr unsafe.Pointer, argc int32, argv uintptr) {
	entry, ok := scalarFunctions.get(capi.Sqlite3UserData(ptr))
	if !ok {
		setFunctionCallbackError(ptr, "missing Go function registration")
		return
	}
	scope := &callbackScope{}
	defer scope.invalidate()
	completed := false
	defer func() {
		if !completed {
			setFunctionCallbackError(ptr, "panic in Go function")
		}
	}()
	defer capturePanic(entry.owner, "scalar function")
	ctx := &Context{ptr: ptr, scope: scope}
	entry.call(ctx, callbackArgs(scope, argc, argv))
	completed = true
}

func callbackArgs(scope *callbackScope, argc int32, argv uintptr) []*Value {
	// argv is a C-owned array of sqlite3_value pointers, passed as a machine word.
	raw := unsafe.Slice(*(**unsafe.Pointer)(unsafe.Pointer(&argv)), argc)
	vals := make([]Value, len(raw))
	args := make([]*Value, len(raw))
	for i, p := range raw {
		vals[i] = Value{ptr: p, scope: scope}
		args[i] = &vals[i]
	}
	return args
}

func setFunctionCallbackError(ptr unsafe.Pointer, msg string) {
	capi.Sqlite3ResultError(ptr, msg, int32(len(msg)))
}
