package classify

import (
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func TestValidate(t *testing.T) {
	functions := []cmodel.Function{{CName: "foo_open", Params: []cmodel.Param{{}}, Deprecated: true}}
	for _, tc := range []struct {
		name string
		spec Spec
		want string
	}{
		{"valid", Spec{Annotations: map[string]Annotation{"foo_open": {Nullable: []int{0}}}, IntReturns: []IntReturnRule{{"foo_*", RC}}, Skips: []SkipRule{{Deprecated: true, Reason: "deprecated"}}}, ""},
		{"unknown symbol", Spec{Annotations: map[string]Annotation{"foo_missing": {}}}, "unknown function"},
		{"unknown index", Spec{Annotations: map[string]Annotation{"foo_open": {Nullable: []int{1}}}}, "unknown parameter"},
		{"unmatched return rule", Spec{IntReturns: []IntReturnRule{{"foo_missing*", RC}}}, "matches no function"},
		{"unmatched skip rule", Spec{Skips: []SkipRule{{Variadic: true, Reason: "variadic"}}}, "matches no function"},
		{"bad glob", Spec{IntReturns: []IntReturnRule{{"[", RC}}}, "invalid pattern"},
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
