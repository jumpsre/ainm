package client

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrateKernelJournal(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", SQLiteURI(filepath.Join(dir, "client.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE settings(key TEXT PRIMARY KEY,value BLOB NOT NULL);
		INSERT INTO settings VALUES('install','existing-installation');
		CREATE TABLE system_changes(id INTEGER PRIMARY KEY, pid INTEGER, executable TEXT, config_path TEXT);
		INSERT INTO system_changes VALUES(1,123,'executable','configuration');
		PRAGMA user_version=1;`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var kind, exe, path string
	var pid int
	if err = store.QueryRow("SELECT kind,pid,executable,config_path FROM system_changes WHERE id=1").Scan(&kind, &pid, &exe, &path); err != nil {
		t.Fatal(err)
	}
	if store.InstallID != "existing-installation" || kind != "kernel" || pid != 123 || exe != "executable" || path != "configuration" {
		t.Fatal("migration lost existing kernel recovery information")
	}
}
