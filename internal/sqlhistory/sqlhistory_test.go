package sqlhistory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeLegacyHistory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PGPILOT_DATA_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "PgPilot"), 0o700); err != nil {
		t.Fatal(err)
	}
	names := []string{"history.db", "history.db-wal", "history.db-shm", "history.db-journal"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, "PgPilot", name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := PurgeLegacyHistory(); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, "PgPilot", name)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists", name)
		}
	}
}
