package sqlite

// noCopy lets go vet detect accidental copies of values that own SQLite handles.
type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}
