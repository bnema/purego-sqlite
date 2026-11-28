package capi

import (
	"reflect"
	"testing"
	"unsafe"
)

func TestFunctionSignatures(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  any
		want reflect.Type
	}{
		{"Sqlite3StrAppendchar", Sqlite3StrAppendchar, reflect.TypeFor[func(unsafe.Pointer, int32, int8)]()},
		{"Sqlite3UserData", Sqlite3UserData, reflect.TypeFor[func(unsafe.Pointer) uintptr]()},
		{"Sqlite3TraceV2", Sqlite3TraceV2, reflect.TypeFor[func(unsafe.Pointer, uint32, uintptr, unsafe.Pointer) int32]()},
		{"Sqlite3Win32SetDirectory", Sqlite3Win32SetDirectory, reflect.TypeFor[func(uint, unsafe.Pointer) int32]()},
		{"Sqlite3BindText", Sqlite3BindText, reflect.TypeFor[func(unsafe.Pointer, int32, string, int32, uintptr) int32]()},
		{"Sqlite3ExpandedSQL", Sqlite3ExpandedSQL, reflect.TypeFor[func(unsafe.Pointer) *byte]()},
		{"Sqlite3Exec", Sqlite3Exec, reflect.TypeFor[func(unsafe.Pointer, string, uintptr, uintptr, unsafe.Pointer) int32]()},
		{"Sqlite3BusyHandler", Sqlite3BusyHandler, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, arg2 uintptr) int32]()},
		{"Sqlite3SetAuthorizer", Sqlite3SetAuthorizer, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, pUserData uintptr) int32]()},
		{"Sqlite3ProgressHandler", Sqlite3ProgressHandler, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 int32, arg2 uintptr, arg3 uintptr)]()},
		{"Sqlite3CreateFunctionV2", Sqlite3CreateFunctionV2, reflect.TypeFor[func(dB unsafe.Pointer, zFunctionName string, nArg int32, eTextRep int32, pApp uintptr, arg0 uintptr, arg1 uintptr, arg2 uintptr, arg3 uintptr) int32]()},
		{"Sqlite3CreateCollationV2", Sqlite3CreateCollationV2, reflect.TypeFor[func(arg0 unsafe.Pointer, zName string, eTextRep int32, pArg uintptr, arg1 uintptr, arg2 uintptr) int32]()},
		{"Sqlite3CommitHook", Sqlite3CommitHook, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, arg2 uintptr) unsafe.Pointer]()},
		{"Sqlite3RollbackHook", Sqlite3RollbackHook, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, arg2 uintptr) unsafe.Pointer]()},
		{"Sqlite3UpdateHook", Sqlite3UpdateHook, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, arg2 uintptr) unsafe.Pointer]()},
		{"Sqlite3BindInt64", Sqlite3BindInt64, reflect.TypeFor[func(unsafe.Pointer, int32, int64) int32]()},
		{"Sqlite3BindInt", Sqlite3BindInt, reflect.TypeFor[func(unsafe.Pointer, int32, int32) int32]()},
		{"Sqlite3BindDouble", Sqlite3BindDouble, reflect.TypeFor[func(unsafe.Pointer, int32, float64) int32]()},
		{"Sqlite3Status64", Sqlite3Status64, reflect.TypeFor[func(int32, *int64, *int64, int32) int32]()},
		{"Sqlite3Serialize", Sqlite3Serialize, reflect.TypeFor[func(unsafe.Pointer, string, *int64, uint32) *byte]()},
		{"Sqlite3ColumnInt64", Sqlite3ColumnInt64, reflect.TypeFor[func(unsafe.Pointer, int32) int64]()},
	} {
		if got := reflect.TypeOf(tc.got); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Check the entire generated callback inventory against the Unix NewCallback
// scalar ABI, without consuming callback slots or requiring a native library.
func TestCallbackKinds(t *testing.T) {
	for _, typ := range []reflect.Type{
		reflect.TypeFor[Sqlite3ExecCallback1](),
		reflect.TypeFor[Sqlite3BusyHandlerCallback1](),
		reflect.TypeFor[Sqlite3SetAuthorizerCallback1](),
		reflect.TypeFor[Sqlite3TraceCallback1](),
		reflect.TypeFor[Sqlite3ProfileCallback1](),
		reflect.TypeFor[Sqlite3TraceV2Callback1](),
		reflect.TypeFor[Sqlite3ProgressHandlerCallback1](),
		reflect.TypeFor[Sqlite3BindBlobCallback1](),
		reflect.TypeFor[Sqlite3BindBlob64Callback1](),
		reflect.TypeFor[Sqlite3BindTextCallback1](),
		reflect.TypeFor[Sqlite3BindText16Callback1](),
		reflect.TypeFor[Sqlite3BindText64Callback1](),
		reflect.TypeFor[Sqlite3BindPointerCallback1](),
		reflect.TypeFor[Sqlite3CreateFunctionCallback1](),
		reflect.TypeFor[Sqlite3CreateFunctionCallback2](),
		reflect.TypeFor[Sqlite3CreateFunctionCallback3](),
		reflect.TypeFor[Sqlite3CreateFunction16Callback1](),
		reflect.TypeFor[Sqlite3CreateFunction16Callback2](),
		reflect.TypeFor[Sqlite3CreateFunction16Callback3](),
		reflect.TypeFor[Sqlite3CreateFunctionV2Callback1](),
		reflect.TypeFor[Sqlite3CreateFunctionV2Callback2](),
		reflect.TypeFor[Sqlite3CreateFunctionV2Callback3](),
		reflect.TypeFor[Sqlite3CreateFunctionV2Callback4](),
		reflect.TypeFor[Sqlite3CreateWindowFunctionCallback1](),
		reflect.TypeFor[Sqlite3CreateWindowFunctionCallback2](),
		reflect.TypeFor[Sqlite3CreateWindowFunctionCallback3](),
		reflect.TypeFor[Sqlite3CreateWindowFunctionCallback4](),
		reflect.TypeFor[Sqlite3CreateWindowFunctionCallback5](),
		reflect.TypeFor[Sqlite3MemoryAlarmCallback1](),
		reflect.TypeFor[Sqlite3SetAuxdataCallback1](),
		reflect.TypeFor[Sqlite3SetClientdataCallback1](),
		reflect.TypeFor[Sqlite3ResultBlobCallback1](),
		reflect.TypeFor[Sqlite3ResultBlob64Callback1](),
		reflect.TypeFor[Sqlite3ResultTextCallback1](),
		reflect.TypeFor[Sqlite3ResultText64Callback1](),
		reflect.TypeFor[Sqlite3ResultText16Callback1](),
		reflect.TypeFor[Sqlite3ResultText16leCallback1](),
		reflect.TypeFor[Sqlite3ResultText16beCallback1](),
		reflect.TypeFor[Sqlite3ResultPointerCallback1](),
		reflect.TypeFor[Sqlite3CreateCollationCallback1](),
		reflect.TypeFor[Sqlite3CreateCollationV2Callback1](),
		reflect.TypeFor[Sqlite3CreateCollationV2Callback2](),
		reflect.TypeFor[Sqlite3CreateCollation16Callback1](),
		reflect.TypeFor[Sqlite3CollationNeededCallback1](),
		reflect.TypeFor[Sqlite3CollationNeeded16Callback1](),
		reflect.TypeFor[Sqlite3CommitHookCallback1](),
		reflect.TypeFor[Sqlite3RollbackHookCallback1](),
		reflect.TypeFor[Sqlite3AutovacuumPagesCallback1](),
		reflect.TypeFor[Sqlite3AutovacuumPagesCallback2](),
		reflect.TypeFor[Sqlite3UpdateHookCallback1](),
		reflect.TypeFor[Sqlite3AutoExtensionCallback1](),
		reflect.TypeFor[Sqlite3CancelAutoExtensionCallback1](),
		reflect.TypeFor[Sqlite3CreateModuleV2Callback1](),
		reflect.TypeFor[Sqlite3UnlockNotifyCallback1](),
		reflect.TypeFor[Sqlite3WALHookCallback1](),
		reflect.TypeFor[Sqlite3PreupdateHookCallback1](),
		reflect.TypeFor[Sqlite3CarrayBindV2Callback1](),
		reflect.TypeFor[Sqlite3CarrayBindCallback1](),
		reflect.TypeFor[Sqlite3RtreeGeometryCallbackCallback1](),
		reflect.TypeFor[Sqlite3RtreeQueryCallbackCallback1](),
		reflect.TypeFor[Sqlite3RtreeQueryCallbackCallback2](),
		reflect.TypeFor[Sqlite3sessionTableFilterCallback1](),
		reflect.TypeFor[Sqlite3changesetApplyCallback1](),
		reflect.TypeFor[Sqlite3changesetApplyCallback2](),
		reflect.TypeFor[Sqlite3changesetApplyV2Callback1](),
		reflect.TypeFor[Sqlite3changesetApplyV2Callback2](),
		reflect.TypeFor[Sqlite3changesetApplyV3Callback1](),
		reflect.TypeFor[Sqlite3changesetApplyV3Callback2](),
		reflect.TypeFor[Sqlite3changesetApplyStrmCallback1](),
		reflect.TypeFor[Sqlite3changesetApplyStrmCallback2](),
		reflect.TypeFor[Sqlite3changesetApplyStrmCallback3](),
		reflect.TypeFor[Sqlite3changesetApplyV2StrmCallback1](),
		reflect.TypeFor[Sqlite3changesetApplyV2StrmCallback2](),
		reflect.TypeFor[Sqlite3changesetApplyV2StrmCallback3](),
		reflect.TypeFor[Sqlite3changesetApplyV3StrmCallback1](),
		reflect.TypeFor[Sqlite3changesetApplyV3StrmCallback2](),
		reflect.TypeFor[Sqlite3changesetApplyV3StrmCallback3](),
		reflect.TypeFor[Sqlite3changesetConcatStrmCallback1](),
		reflect.TypeFor[Sqlite3changesetConcatStrmCallback2](),
		reflect.TypeFor[Sqlite3changesetConcatStrmCallback3](),
		reflect.TypeFor[Sqlite3changesetInvertStrmCallback1](),
		reflect.TypeFor[Sqlite3changesetInvertStrmCallback2](),
		reflect.TypeFor[Sqlite3changesetStartStrmCallback1](),
		reflect.TypeFor[Sqlite3changesetStartV2StrmCallback1](),
		reflect.TypeFor[Sqlite3sessionChangesetStrmCallback1](),
		reflect.TypeFor[Sqlite3sessionPatchsetStrmCallback1](),
		reflect.TypeFor[Sqlite3changegroupAddStrmCallback1](),
		reflect.TypeFor[Sqlite3changegroupOutputStrmCallback1](),
		reflect.TypeFor[Sqlite3rebaserRebaseStrmCallback1](),
		reflect.TypeFor[Sqlite3rebaserRebaseStrmCallback2](),
	} {
		if typ.Kind() != reflect.Func || typ.Name() == "" || typ.IsVariadic() || typ.NumOut() > 1 {
			t.Errorf("invalid callback type %v", typ)
			continue
		}
		for i := range typ.NumIn() {
			switch typ.In(i).Kind() {
			case reflect.String, reflect.Float32, reflect.Float64:
			default:
				if !callbackWordKind(typ.In(i).Kind()) {
					t.Errorf("%s parameter %d: unsupported kind %s", typ.Name(), i, typ.In(i).Kind())
				}
			}
		}
		if typ.NumOut() == 1 && !callbackWordKind(typ.Out(0).Kind()) {
			t.Errorf("%s: unsupported result kind %s", typ.Name(), typ.Out(0).Kind())
		}
	}
}

func callbackWordKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool, reflect.Pointer, reflect.UnsafePointer,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	}
	return false
}

// Pin the in-scope callback ABI, including machine-word context and indirection.
var (
	_ Sqlite3ExecCallback1              = (func(arg0 uintptr, arg1 int32, arg2 uintptr, arg3 uintptr) int32)(nil)
	_ Sqlite3BusyHandlerCallback1       = (func(arg0 uintptr, arg1 int32) int32)(nil)
	_ Sqlite3SetAuthorizerCallback1     = (func(arg0 uintptr, arg1 int32, arg2 string, arg3 string, arg4 string, arg5 string) int32)(nil)
	_ Sqlite3ProgressHandlerCallback1   = (func(arg0 uintptr) int32)(nil)
	_ Sqlite3CreateFunctionV2Callback1  = (func(arg0 unsafe.Pointer, arg1 int32, arg2 uintptr))(nil)
	_ Sqlite3CreateFunctionV2Callback2  = (func(arg0 unsafe.Pointer, arg1 int32, arg2 uintptr))(nil)
	_ Sqlite3CreateFunctionV2Callback3  = (func(arg0 unsafe.Pointer))(nil)
	_ Sqlite3CreateFunctionV2Callback4  = (func(arg0 uintptr))(nil)
	_ Sqlite3CreateCollationV2Callback1 = (func(arg0 uintptr, arg1 int32, arg2 uintptr, arg3 int32, arg4 uintptr) int32)(nil)
	_ Sqlite3CreateCollationV2Callback2 = (func(arg0 uintptr))(nil)
	_ Sqlite3CommitHookCallback1        = (func(arg0 uintptr) int32)(nil)
	_ Sqlite3RollbackHookCallback1      = (func(arg0 uintptr))(nil)
	_ Sqlite3UpdateHookCallback1        = (func(arg0 uintptr, arg1 int32, arg2 string, arg3 string, arg4 int64))(nil)
)
