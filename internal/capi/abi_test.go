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
		{"Sqlite3CommitHook", Sqlite3CommitHook, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, arg2 uintptr) uintptr]()},
		{"Sqlite3RollbackHook", Sqlite3RollbackHook, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, arg2 uintptr) uintptr]()},
		{"Sqlite3UpdateHook", Sqlite3UpdateHook, reflect.TypeFor[func(arg0 unsafe.Pointer, arg1 uintptr, arg2 uintptr) uintptr]()},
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
