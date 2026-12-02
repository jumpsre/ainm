package backend_test

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Compare every migrated table, including exact ciphertext, role grants,
// settings and audit rows, after exercising the shipped scripts.
func TestBackupRestore(t *testing.T) {
	f := allocationFixture(t)
	f.userID()
	f.pair(f.nodeID(), 42)
	f.call("PATCH", "/settings", payload{"site_name": "Restore drill"}, 200, "")
	dir := t.TempDir()
	t.Setenv("GNUPGHOME", dir)
	key := filepath.Join(dir, "backup-key")
	check(t, os.WriteFile(key, []byte(rand.Text()), 0600))
	t.Setenv("BACKUP_KEY_FILE", key)
	archive := filepath.Join(dir, "db.dump.gpg")
	run := func(script, db string) error {
		cmd := exec.CommandContext(t.Context(), "bash", filepath.Join("../../deploy/compose", script), f.instance.ID, db, archive)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("%s: %s", script, out)
		}
		return err
	}
	check(t, run("backup.sh", "postgres"))
	f.exec("CREATE DATABASE restored TEMPLATE template0")
	check(t, run("restore.sh", "restored"))
	cfg := f.db.Config().Copy()
	cfg.Database = "restored"
	restored, err := pgx.ConnectConfig(t.Context(), cfg)
	check(t, err)
	defer restored.Close(t.Context())
	tables := func(conn *pgx.Conn) []string {
		rows, err := conn.Query(t.Context(), "SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename")
		check(t, err)
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		check(t, err)
		return names
	}
	names := tables(f.db)
	if len(names) == 0 || !slices.Equal(names, tables(restored)) {
		t.Fatal("restored schema differs")
	}
	for _, name := range names {
		query := "SELECT count(*),coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)),'[]')::text FROM " + pgx.Identifier{name}.Sanitize() + " t"
		var sourceCount, targetCount int
		var sourceData, targetData string
		check(t, f.db.QueryRow(t.Context(), query).Scan(&sourceCount, &sourceData))
		check(t, restored.QueryRow(t.Context(), query).Scan(&targetCount, &targetData))
		if sourceCount != targetCount || sourceData != targetData {
			t.Errorf("restore differs in %s", name)
		}
	}
	if err := run("restore.sh", "restored"); err == nil {
		t.Fatal("restore accepted populated target")
	}
}
