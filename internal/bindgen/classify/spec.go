// Package classify describes policies for classifying C declarations into Go bindings.
package classify

import (
	"fmt"
	"path"
	"sort"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

// ErrSource describes where a receiver's error details can be obtained.
type ErrSource uint8

const (
	Self ErrSource = iota + 1
	Parent
	Static
)

// Handle describes an opaque C object and its Go receiver.
type Handle struct {
	CType          string
	GoType         string
	StripPrefixes  []string // tried in order
	ErrSource      ErrSource
	ParentAccessor string // C function yielding the source for Parent errors
	Dtor           string // C destructor name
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

// Annotation specifies exceptions for one C function. Zero values leave the
// corresponding policy unspecified. Nullable uses zero-based C parameter indices.
type Annotation struct {
	Return      IntReturnKind
	Nullable    []int
	OwnedReturn ReturnOwnership
	Rename      string
	Skip        bool
	Reason      string
	HandWritten bool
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
	counts := make(map[string]int, len(functions))
	for _, fn := range functions {
		counts[fn.CName] = len(fn.Params)
	}
	names := make([]string, 0, len(s.Annotations))
	for name := range s.Annotations {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		annotation := s.Annotations[name]
		count, ok := counts[name]
		if !ok {
			return fmt.Errorf("annotation refers to unknown function %q", name)
		}
		for _, index := range annotation.Nullable {
			if index < 0 || index >= count {
				return fmt.Errorf("annotation for %s refers to unknown parameter %d", name, index)
			}
		}
		if annotation.Skip && annotation.Reason == "" {
			return fmt.Errorf("skip annotation for %s requires a reason", name)
		}
	}
	for _, rule := range s.IntReturns {
		if rule.Kind < RC || rule.Kind > Bool {
			return fmt.Errorf("invalid integer return kind for %q", rule.Pattern)
		}
		if err := validateMatch(functions, SkipRule{Pattern: rule.Pattern}); err != nil {
			return fmt.Errorf("integer return rule: %w", err)
		}
	}
	for _, rule := range s.Skips {
		if rule.Reason == "" {
			return fmt.Errorf("skip rule %q requires a reason", rule.Pattern)
		}
		if err := validateMatch(functions, rule); err != nil {
			return fmt.Errorf("skip rule: %w", err)
		}
	}
	return nil
}

func validateMatch(functions []cmodel.Function, rule SkipRule) error {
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
	return fmt.Errorf("selector %q (deprecated=%t, variadic=%t) matches no function", rule.Pattern, rule.Deprecated, rule.Variadic)
}

func (r SkipRule) matches(fn cmodel.Function) bool {
	if r.Deprecated && !fn.Deprecated || r.Variadic && !fn.IsVariadic {
		return false
	}
	matched, _ := path.Match(r.Pattern, fn.CName)
	return r.Pattern == "" || matched
}
