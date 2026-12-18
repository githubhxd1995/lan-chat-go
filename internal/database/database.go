package database

import (
	"database/sql"
	_ "embed"
	"fmt"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

func Open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// A single connection serializes writes and keeps pragmas consistent.
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000; PRAGMA secure_delete=ON;" + schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	return db, nil
}
func Cleanup(db *sql.DB) (bool, error) {
	tx, e := db.Begin()
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	res, e := tx.Exec("DELETE FROM messages WHERE created_at <= unixepoch() - 86400*(SELECT value FROM settings WHERE key='retention_days')")
	if e != nil {
		return false, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return false, e
	}
	_, e = tx.Exec(`DELETE FROM sessions WHERE expires_at<=unixepoch();
 DELETE FROM attachments WHERE created_at<=unixepoch()-3600 AND NOT EXISTS(SELECT 1 FROM messages WHERE attachment_id=attachments.id);`)
	if e != nil {
		return false, e
	}
	return n > 0, tx.Commit()
}
