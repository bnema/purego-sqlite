package cmodel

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
	SkipValue   func(string) bool
	SkipDefines []string // exact build/configuration macro names to omit
}
