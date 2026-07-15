//go:build integration

package integration

import (
	"database/sql"
	"testing"
	"time"

	_ "github.com/bnema/purego-sqlite/driver"
	"github.com/stretchr/testify/require"
)

func TestRowDecodingUsesDeclaredDatetimeTypes(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE entries (
		title TEXT, published DATE, created DATETIME, updated TIMESTAMP,
		date_shaped_text TEXT, nullable DATETIME, n INTEGER
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO entries VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"2024-01-02", "2024-01-02", "2024-01-02 03:04:05", "2024-01-02T03:04:05Z",
		"2024-01-02 03:04:05", nil, 7)
	require.NoError(t, err)

	var title, published, created, updated, dateShapedText, nullable, number any
	err = db.QueryRow(`SELECT title, published, created, updated, date_shaped_text, nullable, n FROM entries`).Scan(
		&title, &published, &created, &updated, &dateShapedText, &nullable, &number,
	)
	require.NoError(t, err)

	require.IsType(t, "", title)
	require.Equal(t, "2024-01-02", title)
	require.IsType(t, time.Time{}, published)
	require.Equal(t, "2024-01-02", published.(time.Time).Format("2006-01-02"))
	require.IsType(t, time.Time{}, created)
	require.IsType(t, time.Time{}, updated)
	require.IsType(t, "", dateShapedText)
	require.Equal(t, "2024-01-02 03:04:05", dateShapedText)
	require.Nil(t, nullable)
	require.Equal(t, int64(7), number)
}
