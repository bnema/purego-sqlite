package classify

import (
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func TestValidate(t *testing.T) {
	cstr := cmodel.Type{Kind: cmodel.TypePointer, Elem: &cmodel.Type{Kind: cmodel.TypeScalar, Name: "char", Const: true}}
	functions := []cmodel.Function{
		{CName: "foo_open", Params: []cmodel.Param{{Type: cstr}, {Type: cstr}}, Deprecated: true},
		{CName: "foo_size", Params: []cmodel.Param{{Type: cmodel.Type{Kind: cmodel.TypeScalar, Name: "int"}}}},
		{CName: "foo_old", Deprecated: true},
	}
	for _, tc := range []struct {
		name string
		spec Spec
		want string
	}{
		{"valid", Spec{Annotations: map[string]Annotation{"foo_open": {Nullable: []int{0}}}, IntReturns: []IntReturnRule{{"foo_*", RC}}, Skips: []SkipRule{{Pattern: "foo_old", Reason: "old"}}}, ""},
		{"skip discards annotation", Spec{Annotations: map[string]Annotation{"foo_open": {Nullable: []int{0}}}, Skips: []SkipRule{{Deprecated: true, Reason: "deprecated"}}}, "discards the annotation for foo_open"},
		{"shadowed skip rule", Spec{Skips: []SkipRule{{Pattern: "foo_*", Reason: "all"}, {Pattern: "foo_old", Reason: "old"}}}, `skip rule "foo_old" (deprecated=false, variadic=false) never decides`},
		{"skip overridden by annotation", Spec{Annotations: map[string]Annotation{"foo_old": {HandWritten: true}}, Skips: []SkipRule{{Pattern: "foo_old", Reason: "old"}}}, "never decides"},
		{"unknown symbol", Spec{Annotations: map[string]Annotation{"foo_missing": {}}}, "unknown function"},
		{"unknown index", Spec{Annotations: map[string]Annotation{"foo_open": {Nullable: []int{2}}}}, "unknown parameter"},
		{"unknown name index", Spec{Annotations: map[string]Annotation{"foo_open": {ParamNames: map[int]string{2: "name"}}}}, "unknown parameter"},
		{"invalid name", Spec{Annotations: map[string]Annotation{"foo_open": {ParamNames: map[int]string{0: "type"}}}}, "invalid Go parameter name"},
		{"duplicate names", Spec{Annotations: map[string]Annotation{"foo_open": {ParamNames: map[int]string{0: "name", 1: "name"}}}}, "duplicate Go parameter name"},
		{"non-int boolean", Spec{Annotations: map[string]Annotation{"foo_open": {BoolParams: []int{0}}}}, "not int"},
		{"duplicate boolean index", Spec{Annotations: map[string]Annotation{"foo_size": {BoolParams: []int{0, 0}}}}, "repeats boolean parameter"},
		{"unmatched return rule", Spec{IntReturns: []IntReturnRule{{"foo_missing*", RC}}}, "matches no function"},
		{"unmatched skip rule", Spec{Skips: []SkipRule{{Variadic: true, Reason: "variadic"}}}, "matches no function"},
		{"bad glob", Spec{IntReturns: []IntReturnRule{{"[", RC}}}, "invalid pattern"},
		{"nullable non-string", Spec{Annotations: map[string]Annotation{"foo_size": {Nullable: []int{0}}}}, "not const char*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.spec.Validate(functions)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
