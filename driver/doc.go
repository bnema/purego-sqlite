// Package driver registers a database/sql driver named "sqlite3" backed by
// the system libsqlite3 through purego, without cgo.
//
//	import _ "bnema.dev/purego-sqlite/driver"
//
//	db, err := sql.Open("sqlite3", "./app.db")
package driver
