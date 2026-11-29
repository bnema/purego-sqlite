package sqlite

import (
	"bnema.dev/purego-sqlite/internal/capi"
)

// EnableLoadExtensionAPI enables or disables LoadExtension without enabling
// the SQL load_extension function.
func (db *Conn) EnableLoadExtensionAPI(on bool) error {
	ptr, err := db.handle()
	if err != nil {
		return err
	}
	if capi.Sqlite3LoadExtension == nil {
		return notAvailable("sqlite3_load_extension")
	}
	if capi.Sqlite3DBConfigAddr == 0 {
		return notAvailable("sqlite3_db_config")
	}
	var flag uintptr
	if on {
		flag = 1
	}
	rc := int32(capi.Sqlite3DBConfig4(uintptr(ptr), capi.SQLITE_DBCONFIG_ENABLE_LOAD_EXTENSION, flag, 0))
	if rc != capi.SQLITE_OK {
		return staticError(rc)
	}
	return nil
}

// Complete reports whether sql appears to end in a complete SQL statement.
// It does not validate SQL syntax.
func Complete(sql string) (bool, error) {
	if err := checkCString("sql", sql); err != nil {
		return false, err
	}
	if err := loadLibrary(); err != nil {
		return false, err
	}
	if capi.Sqlite3Complete == nil {
		return false, notAvailable("sqlite3_complete")
	}
	switch rc := capi.Sqlite3Complete(sql); rc {
	case 0:
		return false, nil
	case 1:
		return true, nil
	default:
		return false, staticError(rc)
	}
}

// WALCheckpoint checkpoints the named schema, returning the total and
// checkpointed frame counts even on ErrBusy. Counts are -1 when unavailable
// (including for a non-WAL database). An empty schema checkpoints all attached
// databases and returns -1 for both counts.
func (db *Conn) WALCheckpoint(schema string, mode int) (logFrames, checkpointed int, err error) {
	ptr, err := db.handle()
	if err != nil {
		return -1, -1, err
	}
	if capi.Sqlite3WALCheckpointV2 == nil {
		return -1, -1, notAvailable("sqlite3_wal_checkpoint_v2")
	}
	if err := checkCString("schema", schema); err != nil {
		return -1, -1, err
	}
	switch mode {
	case SQLITE_CHECKPOINT_NOOP, SQLITE_CHECKPOINT_PASSIVE, SQLITE_CHECKPOINT_FULL, SQLITE_CHECKPOINT_RESTART, SQLITE_CHECKPOINT_TRUNCATE:
	default:
		return -1, -1, argRangeError("mode")
	}
	cMode := int32(mode)
	log, ckpt := int32(-1), int32(-1)
	rc := capi.Sqlite3WALCheckpointV2(ptr, schema, cMode, &log, &ckpt)
	if rc != capi.SQLITE_OK {
		if rc&0xff == capi.SQLITE_BUSY || rc == capi.SQLITE_MISUSE {
			err = staticError(rc)
		} else {
			err = db.lastError(rc)
		}
	}
	// The busy handler can run during a checkpoint.
	err = db.withCallbackErr(err)
	if schema == "" {
		return -1, -1, err
	}
	return int(log), int(ckpt), err
}
