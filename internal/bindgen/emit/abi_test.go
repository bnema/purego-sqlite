package emit

import (
	"testing"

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
		CTypes: mappings,
	})
	if len(h.Functions) != 2 {
		t.Fatalf("expected two functions, got %d", len(h.Functions))
	}
	defs, err := selectTypedefs(h.Typedefs, nil)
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
		fn := &h.Functions[i]
		if err := lowerABI(fn, defs, mappings, nil); err != nil {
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
