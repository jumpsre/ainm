package clientcore

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
)

// A dedicated SQLite transaction holds an OS-backed lock until Close or process exit.
func directoryLock(dir string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", client.SQLiteURI(filepath.Join(dir, "instance.lock")))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("BEGIN EXCLUSIVE"); err != nil {
		db.Close()
		return nil, &port.Error{Code: port.ErrInvalidState}
	}
	return db, nil
}

const runPrefix = "clientcore-run-"

// Record ownership before creating the directory so even uncommitted staged
// configuration files can be recovered. Other DataDir contents belong to the host.
func createWorkDir(s *client.Store, dir string) (string, error) {
	path := filepath.Join(dir, runPrefix+rand.Text())
	if _, err := s.Exec("INSERT INTO system_changes(id,config_path) VALUES(0,?)", path); err != nil {
		return "", err
	}
	return path, os.Mkdir(path, 0700)
}

func recoverKernel(s *client.Store, dir string) error {
	rows, err := s.Query("SELECT id,COALESCE(pid,0),COALESCE(executable,''),config_path FROM system_changes WHERE kind='kernel' ORDER BY id DESC")
	if err != nil {
		return err
	}
	defer rows.Close()
	var work string
	for rows.Next() {
		var id, pid int
		var path, binary string
		if err = rows.Scan(&id, &pid, &binary, &path); err != nil {
			return err
		}
		if pid > 0 {
			if err = stopRecorded(pid, binary); err != nil {
				return err
			}
		}
		if id == 0 {
			if filepath.Dir(path) != dir || !strings.HasPrefix(filepath.Base(path), runPrefix) {
				return fmt.Errorf("invalid recorded work directory")
			}
			work = path
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if work != "" {
		if err = os.RemoveAll(work); err != nil {
			return err
		}
	}
	_, err = s.Exec("DELETE FROM system_changes WHERE kind='kernel'")
	return err
}
