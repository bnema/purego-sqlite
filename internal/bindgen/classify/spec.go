// Package classify describes policies for classifying C declarations into Go bindings.
package classify

import (
	"fmt"
	"go/token"
	"maps"
	"path"
	"slices"
	"sort"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

// Handle describes an opaque C object and its Go receiver.
type Handle struct {
	CType         string
	GoType        string
	StripPrefixes []string // tried in order

}

// IntReturnKind distinguishes status codes from ordinary integer values.
type IntReturnKind uint8

const (
	RC IntReturnKind = iota + 1
	Value
	Bool
)

// IntReturnRule matches a C function name using path.Match syntax. First match wins.
type IntReturnRule struct {
	Pattern string
	Kind    IntReturnKind
}

type ReturnOwnership uint8

const (
	Free ReturnOwnership = iota + 1
	Borrowed
)

// ParamClaim explicitly specifies a pointer parameter’s public marshaling.
type ParamClaim struct {
	Kind      MarshalKind
	Length    int  // adjacent length parameter for byte slices
	Transient bool // next parameter is a destructor that accepts the transient sentinel
}

// Annotation specifies exceptions for a C function. Nullable also applies to
// hand-written functions whose raw bindings must be able to pass NULL.
type Annotation struct {
	Enum             map[int][]string
	EnumSince        map[string]int // minimum runtime version by enum constant
	Params           map[int]ParamClaim
	ParamNames       map[int]string // Go parameter and out-result names by C parameter index
	BoolParams       []int          // C int parameters exposed as Go bool
	Doc              string         // extra public wrapper documentation
	UnrecordedErrors bool           // result codes are not recorded on the error source
	CheckedArgs      bool           // reject arguments that do not fit the ABI, even for value results
	RunsCallbacks    bool           // the call can run user callbacks; pass its error through WrapperHelpers.Callback
	Return           IntReturnKind
	DoneCodes        []string // result-code constants meaning success with completion, e.g. FOO_DONE
	Nullable         []int
	CopyReturn       string // C byte-count accessor for a borrowed char or void buffer
	LengthFailure    string // C void(handle) function for oversized input on a void wrapper
	OwnedReturn      ReturnOwnership
	Rename           string
	Skip             bool
	Reason           string
	HandWritten      bool
}

// SkipRule matches declarations by glob, flags, or both. Nonzero selectors
// are ANDed; multiple rules are tried in order.
type SkipRule struct {
	Pattern    string
	Deprecated bool
	Variadic   bool
	Reason     string
}

type Spec struct {
	Handles       []Handle
	IntReturns    []IntReturnRule
	Annotations   map[string]Annotation
	Skips         []SkipRule
	Initialisms   map[string]bool
	StripPrefixes []string // tried in order for functions without a receiver
	TargetDir     string   // directory containing hand-written Go methods
}

// Validate rejects stale policy selectors against the complete parsed inventory,
// before any function is skipped or excluded from lowering.
func (s Spec) Validate(functions []cmodel.Function) error {
	return s.ValidatePartial(functions, false)
}

// ValidatePartial permits absent selectors, but never incompatible declarations.
func (s Spec) ValidatePartial(functions []cmodel.Function, partial bool) error {
	byName := make(map[string]cmodel.Function, len(functions))
	for _, fn := range functions {
		byName[fn.CName] = fn
	}
	names := make([]string, 0, len(s.Annotations))
	for name := range s.Annotations {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		annotation := s.Annotations[name]
		if annotation.Return > Bool || annotation.OwnedReturn > Borrowed || annotation.Skip && annotation.HandWritten {
			return fmt.Errorf("invalid annotation for %s", name)
		}
		for _, code := range annotation.DoneCodes {
			if code == "" {
				return fmt.Errorf("annotation for %s has an empty done code", name)
			}
		}
		if annotation.Skip && annotation.Reason == "" {
			return fmt.Errorf("skip annotation for %s requires a reason", name)
		}
		for _, code := range slices.Sorted(maps.Keys(annotation.EnumSince)) {
			found := false
			for _, values := range annotation.Enum {
				found = found || slices.Contains(values, code)
			}
			if !found || annotation.EnumSince[code] <= 0 {
				return fmt.Errorf("%s: invalid enum minimum version for %s", name, code)
			}
		}
		fn, ok := byName[name]
		if !ok {
			if partial {
				continue
			}
			return fmt.Errorf("annotation refers to unknown function %q", name)
		}
		seen := make(map[string]bool)
		for _, index := range slices.Sorted(maps.Keys(annotation.ParamNames)) {
			if index < 0 || index >= len(fn.Params) {
				return fmt.Errorf("annotation for %s refers to unknown parameter %d", name, index)
			}
			param := annotation.ParamNames[index]
			if !token.IsIdentifier(param) || param == "_" {
				return fmt.Errorf("annotation for %s has invalid Go parameter name %q", name, param)
			}
			if seen[param] {
				return fmt.Errorf("annotation for %s has duplicate Go parameter name %q", name, param)
			}
			seen[param] = true
		}
		for _, i := range slices.Sorted(maps.Keys(annotation.Enum)) {
			if i < 0 || i >= len(fn.Params) || cmodel.Spelling(fn.Params[i].Type) != "int" || slices.Contains(annotation.BoolParams, i) || len(annotation.Enum[i]) == 0 {
				return fmt.Errorf("%s: invalid enum parameter %d", name, i)
			}
			seen := map[string]bool{}
			for _, c := range annotation.Enum[i] {
				if !token.IsIdentifier(c) || c == "_" || seen[c] {
					return fmt.Errorf("%s: invalid enum constant %q", name, c)
				}
				seen[c] = true
			}
		}
		bools := make(map[int]bool)
		for _, index := range annotation.BoolParams {
			if index < 0 || index >= len(fn.Params) {
				return fmt.Errorf("annotation for %s refers to unknown parameter %d", name, index)
			}
			if t := fn.Params[index].Type; t.Kind != cmodel.TypeScalar || t.Name != "int" {
				return fmt.Errorf("annotation for %s marks parameter %d boolean, but it is not int", name, index)
			}
			if bools[index] {
				return fmt.Errorf("annotation for %s repeats boolean parameter %d", name, index)
			}
			bools[index] = true
		}
		for _, index := range annotation.Nullable {
			if index < 0 || index >= len(fn.Params) {
				return fmt.Errorf("annotation for %s refers to unknown parameter %d", name, index)
			}
			if !isPointerTo(fn.Params[index].Type, false, "char", true) {
				return fmt.Errorf("annotation for %s marks parameter %d nullable, but it is not const char*", name, index)
			}
		}

	}
	for _, rule := range s.IntReturns {
		if rule.Kind < RC || rule.Kind > Bool {
			return fmt.Errorf("invalid integer return kind for %q", rule.Pattern)
		}
		if err := validateMatch(functions, SkipRule{Pattern: rule.Pattern}, partial); err != nil {
			return fmt.Errorf("integer return rule: %w", err)
		}
	}
	for _, rule := range s.Skips {
		if rule.Reason == "" {
			return fmt.Errorf("skip rule %q requires a reason", rule.Pattern)
		}
		if err := validateMatch(functions, rule, partial); err != nil {
			return fmt.Errorf("skip rule: %w", err)
		}
	}
	if !partial {
		return s.validateSkipWinners(functions)
	}
	return nil
}

// validateSkipWinners rejects skip rules that are first to match no function,
// because an earlier rule or an annotation always decides first, and
// annotations that a skip rule would silently discard.
func (s Spec) validateSkipWinners(functions []cmodel.Function) error {
	wins := make([]bool, len(s.Skips))
	for _, fn := range functions {
		ann, annotated := s.Annotations[fn.CName]
		for i, rule := range s.Skips {
			if !rule.matches(fn) {
				continue
			}
			if annotated && !ann.Skip && !ann.HandWritten {
				return fmt.Errorf("skip rule %q discards the annotation for %s", rule.Pattern, fn.CName)
			}
			if !annotated {
				wins[i] = true
			}
			break
		}
	}
	for i, rule := range s.Skips {
		if !wins[i] {
			return fmt.Errorf("skip rule %q (deprecated=%t, variadic=%t) never decides a function", rule.Pattern, rule.Deprecated, rule.Variadic)
		}
	}
	return nil
}

func validateMatch(functions []cmodel.Function, rule SkipRule, partial bool) error {
	if rule.Pattern == "" && !rule.Deprecated && !rule.Variadic {
		return fmt.Errorf("missing selector")
	}
	if _, err := path.Match(rule.Pattern, ""); err != nil {
		return fmt.Errorf("invalid pattern %q: %w", rule.Pattern, err)
	}
	for _, fn := range functions {
		if rule.matches(fn) {
			return nil
		}
	}
	if partial {
		return nil
	}
	return fmt.Errorf("selector %q (deprecated=%t, variadic=%t) matches no function", rule.Pattern, rule.Deprecated, rule.Variadic)
}

func (r SkipRule) matches(fn cmodel.Function) bool {
	if r.Deprecated && !fn.Deprecated || r.Variadic && !fn.IsVariadic {
		return false
	}
	matched, _ := path.Match(r.Pattern, fn.CName)
	return r.Pattern == "" || matched
}

// NullableParams returns, per C function, the parameter indices annotated
// Nullable. Raw bindings must lower them to a pointer type so callers can
// pass NULL.
func (s Spec) NullableParams() map[string][]int {
	out := make(map[string][]int)
	for name, annotation := range s.Annotations {
		if len(annotation.Nullable) > 0 {
			out[name] = append([]int(nil), annotation.Nullable...)
		}
	}
	return out
}
