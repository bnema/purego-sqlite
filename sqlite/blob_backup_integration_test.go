//go:build integration

package sqlite_test

import (
	"path/filepath"
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestIncrementalBlob(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY, data BLOB); INSERT INTO t VALUES (1, zeroblob(10)), (2, x'414243');")
	require.NoError(t, err)

	blob, err := db.BlobOpen("main", "t", "data", 1, true)
	require.NoError(t, err)
	require.Equal(t, 10, blob.Bytes())
	require.NoError(t, blob.Write([]byte("hello"), 3))
	buf := make([]byte, 10)
	require.NoError(t, blob.Read(buf, 0))
	require.Equal(t, []byte("\x00\x00\x00hello\x00\x00"), buf)
	require.Error(t, blob.Write([]byte("overflow"), 5), "writes past the end fail")
	require.Error(t, blob.Read(make([]byte, 4), 8), "reads past the end fail")

	require.NoError(t, blob.Reopen(2))
	require.Equal(t, 3, blob.Bytes())
	abc := make([]byte, 3)
	require.NoError(t, blob.Read(abc, 0))
	require.Equal(t, "ABC", string(abc))
	require.NoError(t, blob.Close())
	require.NoError(t, blob.Close(), "Close is idempotent")
	require.ErrorIs(t, blob.Read(abc, 0), sqlite.ErrMisuse)
	require.Zero(t, blob.Bytes())

	var stored []byte
	rows, err := db.Query("SELECT data FROM t WHERE id = 1")
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.NoError(t, rows.Scan(&stored))
	require.NoError(t, rows.Close())
	require.Equal(t, buf, stored)

	_, err = db.BlobOpen("main", "t", "missing", 1, false)
	require.ErrorIs(t, err, sqlite.ErrError)
	require.Contains(t, err.Error(), "missing")
}

func TestBackupToFile(t *testing.T) {
	src, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, src.Close()) })
	_, err = src.Exec("CREATE TABLE t (n INTEGER); WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 500) INSERT INTO t SELECT x FROM c;")
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "backup.db")
	dst, err := sqlite.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dst.Close()) })

	bk, err := dst.Backup("main", src, "main")
	require.NoError(t, err)
	done, err := bk.Step(1)
	require.NoError(t, err)
	require.False(t, done)
	require.Positive(t, bk.PageCount())
	require.Positive(t, bk.Remaining())
	done, err = bk.Step(-1)
	require.NoError(t, err)
	require.True(t, done)
	require.Zero(t, bk.Remaining())
	require.NoError(t, bk.Close())
	require.NoError(t, bk.Close(), "Close is idempotent")
	_, err = bk.Step(1)
	require.ErrorIs(t, err, sqlite.ErrMisuse)

	rows, err := dst.Query("SELECT count(*), sum(n) FROM t")
	require.NoError(t, err)
	require.True(t, rows.Next())
	var count, sum int64
	require.NoError(t, rows.Scan(&count, &sum))
	require.NoError(t, rows.Close())
	require.EqualValues(t, 500, count)
	require.EqualValues(t, 500*501/2, sum)

	_, err = dst.Backup("main", src, "missing")
	require.Error(t, err)
}

func TestStatusOutParams(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE t (n INTEGER); INSERT INTO t VALUES (1);")
	require.NoError(t, err)

	current, highwater, err := sqlite.Status(sqlite.SQLITE_STATUS_MEMORY_USED, false)
	require.NoError(t, err)
	require.Positive(t, current)
	require.GreaterOrEqual(t, highwater, current)
	current64, highwater64, err := sqlite.Status64(sqlite.SQLITE_STATUS_MEMORY_USED, false)
	require.NoError(t, err)
	require.Positive(t, current64)
	require.GreaterOrEqual(t, highwater64, current64)

	cur, _, err := db.DBStatus(sqlite.SQLITE_DBSTATUS_CACHE_USED, false)
	require.NoError(t, err)
	require.Positive(t, cur)
	cur64, _, err := db.DBStatus64(sqlite.SQLITE_DBSTATUS_CACHE_USED, false)
	require.NoError(t, err)
	require.Positive(t, cur64)
	_, err = db.Exec("SELECT * FROM missing_db_status_table")
	require.ErrorContains(t, err, "missing_db_status_table")
	_, _, err = db.DBStatus(-1, false)
	require.ErrorIs(t, err, sqlite.ErrRange)
	require.NotContains(t, err.Error(), "missing_db_status_table")
}

func TestWALCheckpointOutParams(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "wal.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE t (n INTEGER); INSERT INTO t VALUES (1);")
	require.NoError(t, err)
	nLog, nCkpt, err := db.WALCheckpoint("main", sqlite.SQLITE_CHECKPOINT_TRUNCATE)
	require.NoError(t, err)
	require.Zero(t, nLog, "TRUNCATE resets the log")
	require.Zero(t, nCkpt)
}

func TestWALCheckpointBusyWithWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy.db")
	db, err := sqlite.Open(path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE t(n); INSERT INTO t VALUES (1)")
	require.NoError(t, err)
	writer, err := sqlite.Open(path)
	require.NoError(t, err)
	defer writer.Close()
	_, err = writer.Exec("BEGIN IMMEDIATE; INSERT INTO t VALUES (2)")
	require.NoError(t, err)
	defer writer.Exec("ROLLBACK")
	log, checkpointed, err := db.WALCheckpoint("main", sqlite.SQLITE_CHECKPOINT_FULL)
	require.ErrorIs(t, err, sqlite.ErrBusy)
	require.Positive(t, log)
	require.GreaterOrEqual(t, checkpointed, 0)
}
