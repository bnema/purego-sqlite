package cmodel

import "strings"

// Override controls per-function generation behavior.
type Override struct {
	Name    string
	Skip    bool
	Arities []int // typed wrappers for variadic functions at these arities
}

// LookupOverride returns the first override for a C function name, or nil.
func LookupOverride(overrides []Override, name string) *Override {
	for i := range overrides {
		if overrides[i].Name == name {
			return &overrides[i]
		}
	}
	return nil
}

// DefineConfig controls grouping and filtering of constants.
type DefineConfig struct {
	Prefix            string
	NameGroups        map[string]string // full-name exceptions
	SingleTokenGroups map[string]string // exceptions after removing Prefix
	SkipValue         func(string) bool
	SkipDefines       []string // exact build/configuration macro names to omit
}

// Category groups by the first token after Prefix unless overridden.
func (cfg DefineConfig) Category(name string) string {
	if group, ok := cfg.NameGroups[name]; ok {
		return group
	}
	trimmed, ok := strings.CutPrefix(name, cfg.Prefix)
	if !ok || trimmed == "" {
		return "Other"
	}
	first, _, hasSuffix := strings.Cut(trimmed, "_")
	if !hasSuffix {
		if group, ok := cfg.SingleTokenGroups[first]; ok {
			return group
		}
	}
	if first == "" {
		return "Other"
	}
	return first[:1] + strings.ToLower(first[1:])
}
