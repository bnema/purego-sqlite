package cparse

import (
	"reflect"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func TestParseSyntheticHeader(t *testing.T) {
	cfg := Config{
		APIMacro:            "FOO_API",
		Markers:             map[string]string{"FOO_OLD": "deprecated", "FOO_PREVIEW": "experimental"},
		FunctionNamePattern: `foo_\w+`,
		DefineNamePattern:   `FOO_FLAG_\w+`,
		ScalarTypedefs:      map[string]bool{"const foo_scalar": true},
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
			{CName: "foo_bar", ReturnCType: "int", ReturnType: cmodel.Type{Kind: cmodel.TypeScalar, Name: "int"}, Params: []cmodel.Param{
				{CType: "foo_t*", Unnamed: true, Type: cmodel.Type{Kind: cmodel.TypePointer, Elem: &cmodel.Type{Kind: cmodel.TypeNamed, Name: "foo_t"}}},
				{CType: "int", Unnamed: true, Type: cmodel.Type{Kind: cmodel.TypeScalar, Name: "int"}},
			}},
			{CName: "foo_io", ReturnCType: "foo_count", ReturnType: cmodel.Type{Kind: cmodel.TypeNamed, Name: "foo_count"}, Deprecated: true, Experimental: true, IsVariadic: true, Params: []cmodel.Param{
				{CType: "const foo_scalar", Unnamed: true, Type: cmodel.Type{Kind: cmodel.TypeNamed, Name: "foo_scalar", Const: true}},
				{CName: "count", CType: "foo_count", Type: cmodel.Type{Kind: cmodel.TypeNamed, Name: "foo_count"}},
			}},
		},
		Defines: []cmodel.Define{{CName: "FOO_FLAG_ONE", Value: "(1 << 0)"}},
	}
	if !reflect.DeepEqual(h.Header, want) {
		t.Fatalf("parsed header:\n%+v\nwant:\n%+v", h, want)
	}

}

func TestStripComments(t *testing.T) {
	input := "/* block comment */ int x; // line comment\nint y;"
	if got, want := stripComments(input), "                    int x;                \nint y;"; got != want {
		t.Errorf("stripComments = %q, want %q", got, want)
	}
}

func TestStructuredDeclarations(t *testing.T) {
	scalar := func(name string) cmodel.Type { return cmodel.Type{Kind: cmodel.TypeScalar, Name: name} }
	ptr := func(elem cmodel.Type) cmodel.Type { return cmodel.Type{Kind: cmodel.TypePointer, Elem: &elem} }
	void := cmodel.Type{Kind: cmodel.TypeVoid, Name: "void"}
	cfg := Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`}
	for _, tc := range []struct {
		decl  string
		ret   cmodel.Type
		name  string
		param cmodel.Type
		args  []cmodel.Type
	}{
		{"FOO_API const char *foo_text(unsigned long);", ptr(cmodel.Type{Kind: cmodel.TypeScalar, Name: "char", Const: true}), "", scalar("unsigned long"), nil},
		{"FOO_API void foo_set(void(*destroy)(void*));", void, "destroy", void, []cmodel.Type{ptr(void)}},
		{"FOO_API int foo_run(int(*)(void*,int,char**,char**));", scalar("int"), "", scalar("int"), []cmodel.Type{ptr(void), scalar("int"), ptr(ptr(scalar("char"))), ptr(ptr(scalar("char")))}},
	} {
		t.Run(tc.decl, func(t *testing.T) {
			h := Parse([]byte(tc.decl), cfg)
			if len(h.Functions) != 1 || len(h.Functions[0].Params) != 1 {
				t.Fatalf("expected one function with one parameter, got %+v", h.Functions)
			}
			f := h.Functions[0]
			p := f.Params[0]
			if !reflect.DeepEqual(f.ReturnType, tc.ret) || p.CName != tc.name || p.Unnamed != (tc.name == "") {
				t.Fatalf("unexpected return or parameter: %+v", f)
			}
			if tc.args == nil {
				if !reflect.DeepEqual(p.Type, tc.param) {
					t.Fatalf("unexpected parameter type: %+v", p.Type)
				}
				return
			}
			sig := p.Type.Sig
			if p.Type.Kind != cmodel.TypeFuncPtr || sig == nil || !reflect.DeepEqual(sig.ReturnType, tc.param) || len(sig.Params) != len(tc.args) {
				t.Fatalf("unexpected callback signature: %+v", sig)
			}
			for i, arg := range sig.Params {
				if !arg.Unnamed || !reflect.DeepEqual(arg.Type, tc.args[i]) {
					t.Errorf("unexpected callback argument %d: %+v", i, arg)
				}
			}
		})
	}
}

func TestTypedefs(t *testing.T) {
	for _, tc := range []struct {
		decl   string
		name   string
		kind   cmodel.TypedefKind
		target cmodel.Type
	}{
		{"typedef unsigned long foo_size;", "foo_size", cmodel.TypedefAlias, cmodel.Type{Kind: cmodel.TypeScalar, Name: "unsigned long"}},
		{"typedef foo_size foo_count;", "foo_count", cmodel.TypedefAlias, cmodel.Type{Kind: cmodel.TypeNamed, Name: "foo_size"}},
		{"typedef int (*foo_callback)(\nint code, ...\n);", "foo_callback", cmodel.TypedefFuncPtr, cmodel.Type{Kind: cmodel.TypeScalar, Name: "int"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := Parse([]byte(tc.decl), Config{})
			if len(h.Typedefs) != 1 {
				t.Fatalf("expected one typedef, got %+v", h.Typedefs)
			}
			td := h.Typedefs[0]
			if td.Name != tc.name || td.Kind != tc.kind {
				t.Fatalf("unexpected typedef: %+v", td)
			}
			if tc.kind == cmodel.TypedefAlias {
				if !reflect.DeepEqual(td.Type, tc.target) {
					t.Fatalf("unexpected alias target: %+v", td.Type)
				}
			} else if sig := td.Sig; sig == nil || !reflect.DeepEqual(sig.ReturnType, tc.target) || !sig.IsVariadic ||
				len(sig.Params) != 1 || sig.Params[0].CName != "code" || sig.Params[0].Unnamed {
				t.Fatalf("unexpected typedef signature: %+v", sig)
			}
		})
	}
}

func TestRobustDeclarations(t *testing.T) {
	h := Parse([]byte(`typedef int **foo_ptr;
FOO_API void foo_set(

 void (FOO_CDECL *cb)(void (*)(int)),
 char * const p, const char *const *q, int **
);
FOO_API int other_foo_run(void);
FOO_API void foo_bad(int a[4]);
FOO_API void foo_unbalanced(int a;
FOO_API int/**/foo_after(void);
`), Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`, CallConvMacros: []string{"FOO_CDECL"}})
	if len(h.Functions) != 2 || h.Functions[0].CName != "foo_set" || h.Functions[1].CName != "foo_after" {
		t.Fatalf("functions: %+v", h.Functions)
	}
	if len(h.Unsupported) != 2 || h.Unsupported[0].Line != 8 || h.Unsupported[1].Line != 9 {
		t.Fatalf("diagnostics: %+v", h.Unsupported)
	}
	p := h.Functions[0].Params
	if len(p) != 4 {
		t.Fatalf("params: %+v", p)
	}
	if p[0].CName != "cb" || p[0].Type.Sig == nil || p[0].Type.Sig.CallConv != "FOO_CDECL" {
		t.Fatalf("callback: %+v", p[0])
	}
	nested := p[0].Type.Sig.Params[0]
	if !nested.Unnamed || nested.Type.Sig == nil || nested.Type.Sig.Params[0].Type.Name != "int" {
		t.Fatalf("nested callback: %+v", nested)
	}
	if p[1].CName != "p" || !p[1].Type.Const || p[2].CName != "q" || p[2].Type.Const || !p[2].Type.Elem.Const || !p[2].Type.Elem.Elem.Const || !p[3].Unnamed || p[3].Type.Elem.Elem.Name != "int" {
		t.Fatalf("pointer declarators: %+v", p)
	}
	if len(h.Typedefs) != 1 || h.Typedefs[0].Name != "foo_ptr" || h.Typedefs[0].Type.Elem.Elem.Name != "int" {
		t.Fatalf("typedefs: %+v", h.Typedefs)
	}
}

func TestLogicalDefines(t *testing.T) {
	h := Parse([]byte(`# define FOO_URL "https://example.org/\"/*literal*/" // comment
#  define FOO_CHAR '/'
#define FOO_MASK (1 | \
    (2 << 3))
#define FOO_CALL(x) (x)
`), Config{DefineNamePattern: `FOO_\w+`})
	want := []cmodel.Define{{CName: "FOO_URL", Value: `"https://example.org/\"/*literal*/"`}, {CName: "FOO_CHAR", Value: `'/'`}, {CName: "FOO_MASK", Value: "(1 |     (2 << 3))"}}
	if !reflect.DeepEqual(h.Defines, want) {
		t.Fatalf("defines: %#v, want %#v", h.Defines, want)
	}
}

func TestSplicingBeforeCommentsAndDiagnosticsWithoutMacro(t *testing.T) {
	h := Parse([]byte("// comment \\\nint foo_hidden(void);\nint other_bad(int a[4]);\nint foo_\\\nbad(int a[4]);\n/* first */ \\\nint foo_second(int a[4]);\nint foo_ok(void);\n"), Config{FunctionNamePattern: `foo_\w+`})
	if len(h.Functions) != 1 || h.Functions[0].CName != "foo_ok" {
		t.Fatalf("functions: %+v", h.Functions)
	}
	if len(h.Unsupported) != 2 || h.Unsupported[0].Line != 4 || h.Unsupported[1].Line != 7 {
		t.Fatalf("diagnostics: %+v", h.Unsupported)
	}
}

func TestParenthesizedFunctionName(t *testing.T) {
	h := Parse([]byte("int (foo_run)(void);"), Config{FunctionNamePattern: `foo_\w+`})
	if len(h.Functions) != 1 || h.Functions[0].CName != "foo_run" || h.Functions[0].ReturnCType != "int" || len(h.Functions[0].Params) != 0 || len(h.Unsupported) != 0 {
		t.Fatalf("functions: %+v; diagnostics: %+v", h.Functions, h.Unsupported)
	}
}
