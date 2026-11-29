package sqlite

import (
	"unsafe"

	"bnema.dev/purego-sqlite/internal/capi"
)

// Aggregate is one invocation of a Go aggregate function. Step receives each
// input row; Final sets the result, including when there were no input rows.
// Context and Value arguments are valid only during the respective method call.
type Aggregate interface {
	Step(ctx *Context, args []*Value)
	Final(ctx *Context)
}

type aggregateFunction struct {
	owner  *Conn
	newAgg func() Aggregate
}

type aggregateInstance struct {
	owner  *Conn
	agg    Aggregate
	failed bool // suppress user Final after a failed factory or Step
}

var aggregateFunctions registry[aggregateFunction]
var aggregateInstances registry[*aggregateInstance]

var aggregateStep = newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback2](callAggregateStep)
var aggregateFinal = newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback3](callAggregateFinal)
var aggregateDestroy = newCallbackOnce[capi.Sqlite3CreateFunctionV2Callback4](aggregateFunctions.remove)

// CreateAggregate registers a UTF-8 SQL aggregate. newAgg must return a fresh
// instance per invocation (including each group). Pass nil to remove the
// function for this name and arity; -1 accepts any number of arguments.
// The aggregate cannot be used as a window function.
func (db *Conn) CreateAggregate(name string, nArg int, flags FunctionFlag, newAgg func() Aggregate) error {
	ptr, n, err := db.functionRegistration(name, nArg, flags)
	if err != nil {
		return err
	}
	var id, step, final, destroy uintptr
	if newAgg != nil {
		if capi.Sqlite3UserData == nil {
			return notAvailable("sqlite3_user_data")
		}
		if capi.Sqlite3ResultError == nil {
			return notAvailable("sqlite3_result_error")
		}
		if capi.Sqlite3ResultErrorNomem == nil {
			return notAvailable("sqlite3_result_error_nomem")
		}
		if capi.Sqlite3AggregateContext == nil {
			return notAvailable("sqlite3_aggregate_context")
		}
		step, final, destroy = aggregateStep(), aggregateFinal(), aggregateDestroy()
		id = aggregateFunctions.add(aggregateFunction{owner: db, newAgg: newAgg})
	}
	// SQLite invokes xDestroy even if registration fails.
	if rc := capi.Sqlite3CreateFunctionV2(ptr, name, n, int32(flags)|capi.SQLITE_UTF8, id, 0, step, final, destroy); rc != capi.SQLITE_OK {
		return db.lastError(rc)
	}
	return nil
}

func callAggregateStep(ptr unsafe.Pointer, argc int32, argv uintptr) {
	entry, ok := aggregateFunctions.get(capi.Sqlite3UserData(ptr))
	if !ok {
		setFunctionCallbackError(ptr, "missing Go aggregate registration")
		return
	}
	slot := (*uintptr)(capi.Sqlite3AggregateContext(ptr, int32(unsafe.Sizeof(uintptr(0)))))
	if slot == nil {
		capi.Sqlite3ResultErrorNomem(ptr)
		return
	}
	var state *aggregateInstance
	if *slot == 0 {
		state = &aggregateInstance{owner: entry.owner}
		*slot = aggregateInstances.add(state)
		if entry.owner.ownedAggregates == nil {
			entry.owner.ownedAggregates = make(map[uintptr]struct{})
		}
		entry.owner.ownedAggregates[*slot] = struct{}{}
	} else if state, ok = aggregateInstances.get(*slot); !ok || state.failed {
		setFunctionCallbackError(ptr, "unavailable Go aggregate instance")
		return
	}
	scope := &callbackScope{}
	defer scope.invalidate()
	state.failed = true
	defer func() {
		if state.failed {
			setFunctionCallbackError(ptr, "panic in Go aggregate step")
		}
	}()
	defer capturePanic(entry.owner, "aggregate step")
	if state.agg == nil {
		state.agg = entry.newAgg()
		if state.agg == nil {
			panic("Go aggregate factory returned nil")
		}
	}
	state.agg.Step(&Context{ptr: ptr, scope: scope}, callbackArgs(scope, argc, argv))
	state.failed = false
}

func callAggregateFinal(ptr unsafe.Pointer) {
	// The sqlite3_aggregate_context docs describe normal and empty-input
	// finalization but do not promise xFinal on reset or finalize. Integration
	// tests verify cleanup on both paths, and Conn.Close drops any leftovers.
	slot := (*uintptr)(capi.Sqlite3AggregateContext(ptr, 0))
	var agg Aggregate
	if slot != nil && *slot != 0 {
		id := *slot
		*slot = 0
		defer aggregateInstances.remove(id)
		state, ok := aggregateInstances.get(id)
		if !ok {
			return
		}
		defer delete(state.owner.ownedAggregates, id)
		if state.failed {
			return
		}
		agg = state.agg
	}
	entry, ok := aggregateFunctions.get(capi.Sqlite3UserData(ptr))
	if !ok {
		setFunctionCallbackError(ptr, "missing Go aggregate registration")
		return
	}
	scope := &callbackScope{}
	defer scope.invalidate()
	completed := false
	defer func() {
		if !completed {
			setFunctionCallbackError(ptr, "panic in Go aggregate final")
		}
	}()
	defer capturePanic(entry.owner, "aggregate final")
	if agg == nil {
		agg = entry.newAgg()
		if agg == nil {
			panic("Go aggregate factory returned nil")
		}
	}
	agg.Final(&Context{ptr: ptr, scope: scope})
	completed = true
}
