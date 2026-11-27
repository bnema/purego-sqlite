package cparse

import (
	"reflect"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func TestParseSyntheticHeader(t *testing.T) {
	cfg := Config{
		APIMacro:            "FOO_API",
		MarkerMacros:        []string{"FOO_OLD", "FOO_PREVIEW"},
		FunctionNamePattern: `foo_\w+`,
		DefineNamePattern:   `FOO_FLAG_\w+`,
		CTypes:              map[string]string{"int": "int32", "foo_t*": "*byte", "foo_count": "uint64"},
		ScalarTypedefs:      map[string]bool{"const foo_scalar": true},
		Initialisms:         map[string]bool{"IO": true},
	}
	h := Parse([]byte(`/* FOO_API int foo_hidden(void); */
FOO_API int foo_bar(foo_t*, int);
FOO_API FOO_PREVIEW FOO_OLD foo_count foo_io(
    const foo_scalar, foo_count count, ...); // ignored
FOO_API int other_bar(void);
OTHER_API int foo_other(void);
#define FOO_FLAG_ONE (1 << 0)
#define OTHER_FLAG_ONE 1
#define FOO_FLAG_CALL(x) (x)
`), cfg)
	want := &cmodel.Header{
		Functions: []cmodel.Function{
			{CName: "foo_bar", GoName: "FooBar", ReturnCType: "int", ReturnGoType: "int32", Params: []cmodel.Param{
				{CType: "foo_t*", GoType: "*byte"},
				{CType: "int", GoType: "int32"},
			}},
			{CName: "foo_io", GoName: "FooIO", ReturnCType: "foo_count", ReturnGoType: "uint64", IsVariadic: true, Params: []cmodel.Param{
				{CType: "const foo_scalar", GoType: "uintptr"},
				{CName: "count", GoName: "Count", CType: "foo_count", GoType: "uint64"},
			}},
		},
		Defines: []cmodel.Define{{CName: "FOO_FLAG_ONE", Value: "(1 << 0)"}},
	}
	if !reflect.DeepEqual(h, want) {
		t.Fatalf("parsed header:\n%+v\nwant:\n%+v", h, want)
	}

	cfg.NameTransform = strings.ToUpper
	h = Parse([]byte(`FOO_API int foo_bar(foo_t *value);`), cfg)
	if len(h.Functions) != 1 || h.Functions[0].GoName != "FOO_BAR" ||
		len(h.Functions[0].Params) != 1 || h.Functions[0].Params[0].GoName != "VALUE" {
		t.Fatalf("custom name transform not applied: %+v", h.Functions)
	}
}

func TestStripComments(t *testing.T) {
	input := "/* block comment */ int x; // line comment\nint y;"
	if got, want := stripComments(input), " int x; \nint y;"; got != want {
		t.Errorf("stripComments = %q, want %q", got, want)
	}
}
