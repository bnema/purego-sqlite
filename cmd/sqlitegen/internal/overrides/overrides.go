package overrides

// Override controls per-function generation behavior.
type Override struct {
	Name    string
	Skip    bool  // skip generation entirely
	Arities []int // for variadic: typed wrappers at these arities
}

// Overrides lists per-function generation overrides.
var Overrides = []Override{
	{Name: "sqlite3_version", Skip: true},
	{Name: "sqlite3_config", Arities: []int{1, 2, 3}},
	{Name: "sqlite3_db_config", Arities: []int{2, 3, 4}},
	{Name: "sqlite3_mprintf", Skip: true},
	{Name: "sqlite3_snprintf", Arities: []int{3, 4, 5}},
	{Name: "sqlite3_test_control", Arities: []int{1, 2, 3}},
	{Name: "sqlite3_str_appendf", Arities: []int{2, 3, 4}},
	{Name: "sqlite3_log", Arities: []int{2, 3}},
	{Name: "sqlite3_vtab_config", Arities: []int{2, 3}},
}

// LookupOverride returns the override for the given C function name, or nil.
func LookupOverride(name string) *Override {
	for i := range Overrides {
		if Overrides[i].Name == name {
			return &Overrides[i]
		}
	}
	return nil
}
