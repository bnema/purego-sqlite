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
		{"Sqlite3TraceV2", Sqlite3TraceV2, reflect.TypeFor[func(unsafe.Pointer, uint32, uintptr, unsafe.Pointer) int32]()},
		{"Sqlite3Win32SetDirectory", Sqlite3Win32SetDirectory, reflect.TypeFor[func(uint, unsafe.Pointer) int32]()},
		{"Sqlite3BindText", Sqlite3BindText, reflect.TypeFor[func(unsafe.Pointer, int32, string, int32, uintptr) int32]()},
		{"Sqlite3ExpandedSQL", Sqlite3ExpandedSQL, reflect.TypeFor[func(unsafe.Pointer) *byte]()},
		{"Sqlite3Exec", Sqlite3Exec, reflect.TypeFor[func(unsafe.Pointer, string, uintptr, unsafe.Pointer, unsafe.Pointer) int32]()},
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
