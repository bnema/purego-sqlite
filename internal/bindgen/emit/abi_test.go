package emit

import (
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
)

func TestLowerABI(t *testing.T) {
	mappings := map[string]string{"char*": "string", "const char*": "string"}
	h := cparse.Parse([]byte(`
typedef void (*foo_callback)(void*);
typedef foo_callback foo_alias;
FOO_API char *foo_owned(foo_alias cb, void (*direct)(void*), char *text);
FOO_API const char *foo_borrowed(foo_callback *slot);
`), cparse.Config{
		APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`,
	})
	if len(h.Functions) != 2 {
		t.Fatalf("expected two functions, got %d", len(h.Functions))
	}
	defs, err := cmodel.SelectTypedefs(h.Typedefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		ret    string
		params []string
	}{
		{"*byte", []string{"uintptr", "uintptr", "string"}},
		{"string", []string{"unsafe.Pointer"}},
	} {
		fn, err := lowerABI(h.Functions[i], defs, Config{CTypes: mappings, ReturnTypes: map[string]string{"char*": "*byte"}})
		if err != nil {
			t.Fatal(err)
		}
		if fn.ReturnGoType != want.ret || len(fn.Params) != len(want.params) {
			t.Fatalf("unexpected ABI for %s: %+v", fn.CName, fn)
		}
		for j, p := range fn.Params {
			if p.GoType != want.params[j] {
				t.Errorf("%s argument %d: got %s, want %s", fn.CName, j, p.GoType, want.params[j])
			}
		}
	}
}

func TestLowerABIRespectsConfiguredMappings(t *testing.T) {
	h := cparse.Parse([]byte(`
typedef void (*foo_callback)(void);
typedef char *foo_buf;
foo_buf foo_get(foo_callback cb);
`), cparse.Config{FunctionNamePattern: `foo_get`})
	if len(h.Functions) != 1 {
		t.Fatalf("functions: %+v", h.Functions)
	}
	defs, err := cmodel.SelectTypedefs(h.Typedefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	fn, err := lowerABI(h.Functions[0], defs, Config{
		CTypes:        map[string]string{"foo_callback": "unsafe.Pointer", "foo_buf": "uintptr"},
		ReturnTypes:   map[string]string{"char*": "*byte"},
		NameTransform: func(s string) string { return "X" + s },
	})
	if err != nil {
		t.Fatal(err)
	}
	if fn.ReturnGoType != "uintptr" || fn.Params[0].GoType != "unsafe.Pointer" || fn.GoName != "Xfoo_get" || fn.Params[0].GoName != "xcb" {
		t.Fatalf("lowered: %+v", fn)
	}
}
