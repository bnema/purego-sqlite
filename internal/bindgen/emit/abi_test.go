package emit

import (
	"strings"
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

func TestEmitCallbackTypes(t *testing.T) {
	const header = `
	typedef void *foo_ctx;
	typedef char *foo_text;
	typedef int (*foo_cb)(foo_ctx, foo_text*, const void*, int*);
	FOO_API void foo_install(int slot, foo_cb primary, int (*secondary)(void*, char**, const void*, int*));
	FOO_API void foo_clear(void);
	`
	parse := func(src string) *cmodel.Header {
		return cparse.Parse([]byte(src), cparse.Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`}).Header
	}
	cfg := Config{PackageName: "raw", GeneratorName: "test",
		CTypes: map[string]string{"int": "int32", "int*": "*int32"},
		Files:  []File{{Template: "functions.tmpl", Path: "functions.go"}},
	}
	plan, err := PlanRaw(parse(header), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := Outputs{}
	if err := plan.Render(out); err != nil {
		t.Fatal(err)
	}
	// Identical shapes deliberately preserve both numbered roles.
	const want = `type FooInstallCallback1 func(arg0 uintptr, arg1 uintptr, arg2 uintptr, arg3 *int32) int32
type FooInstallCallback2 func(arg0 uintptr, arg1 uintptr, arg2 uintptr, arg3 *int32) int32`
	for _, line := range strings.Split(want, "\n") {
		if !strings.Contains(out["functions.go"], strings.TrimSpace(line)+"\n") {
			t.Errorf("missing %s in:\n%s", line, out["functions.go"])
		}
	}
	if strings.Count(out["functions.go"], "\ntype ") != 2 || !strings.Contains(out["functions.go"], "var FooInstall func(slot int32, primary uintptr, arg0 uintptr)") {
		t.Errorf("unexpected callback inventory or raw ABI:\n%s", out["functions.go"])
	}

	cfg.NameTransform = func(name string) string {
		if name == "foo_clear" {
			return "FooInstallCallback1"
		}
		return Config{}.goName(name)
	}
	if _, err := PlanRaw(parse(header), cfg, nil); err == nil || !strings.Contains(err.Error(), "duplicate name FooInstallCallback1") {
		t.Fatalf("expected callback name collision, got %v", err)
	}
}

// Callbacks return in an integer register; float and string results are rejected.
func TestCallbackResultKinds(t *testing.T) {
	cfg := Config{PackageName: "raw", GeneratorName: "test",
		CTypes: map[string]string{"int": "int32", "double": "float64", "const char*": "string"},
		Files:  []File{{Template: "functions.tmpl", Path: "functions.go"}},
	}
	for _, tc := range []struct{ result, wantErr string }{
		{"void", ""},
		{"int", ""},
		{"void*", ""},
		{"double", "cannot return float64"},
		{"const char*", "cannot return string"},
	} {
		t.Run(tc.result, func(t *testing.T) {
			src := "FOO_API void foo_set(" + tc.result + " (*cb)(void*));"
			h := cparse.Parse([]byte(src), cparse.Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`}).Header
			_, err := PlanRaw(h, cfg, nil)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestReturnOverride(t *testing.T) {
	h := cparse.Parse([]byte(`FOO_API void *foo_get(void); FOO_API void *foo_other(void);`), cparse.Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`})
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{"foo_get", "void*", "uintptr", ""},
		{"foo_missing", "void*", "uintptr", "unknown function"},
		{"foo_get", "char*", "uintptr", "incompatible return override"},
		{"foo_get", "", "uintptr", "empty C type"},
		{"foo_get", "void*", "*", "invalid Go type"},
		{"foo_get", "void*", "1+2", "is not a type"},
		{"foo_get", "void*", "f()", "is not a type"},
	} {
		cfg := Config{ReturnOverrides: map[string]ReturnOverride{tc.name: {From: tc.from, To: tc.to}}}
		plan, err := PlanRaw(h.Header, cfg, nil)
		if tc.want != "" {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%+v: got %v", tc, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if plan.functions["foo_get"].ReturnGoType != "uintptr" || plan.functions["foo_other"].ReturnGoType != "unsafe.Pointer" {
			t.Fatalf("unexpected return types: %+v", plan.functions)
		}
	}
}
