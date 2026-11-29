package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeDrafts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PGPILOT_DATA_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "PgPilot"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"drafts.json", "drafts.json.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, "PgPilot", name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := PurgeDrafts(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"drafts.json", "drafts.json.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, "PgPilot", name)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists", name)
		}
	}
}
