package securestore

import (
	"strings"
	"testing"
)

func withTestDir(t *testing.T) {
	t.Helper()
	t.Setenv("PGPILOT_DATA_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
}

func TestSaveLoadDelete(t *testing.T) {
	withTestDir(t)
	target := TargetName("11111111-2222-3333-4444-555555555555", "")
	if !strings.Contains(target, "PgPilot/connection/11111111") {
		t.Fatalf("target name spec violated: %s", target)
	}
	if err := Save(target, "s3cret-密码"); err != nil {
		t.Fatal(err)
	}
	got, err := Load(target)
	if err != nil {
		t.Fatal(err)
	}
	if got != "s3cret-密码" {
		t.Fatalf("roundtrip mismatch: %q", got)
	}
	if err := Delete(target); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(target); err != ErrNotFound {
		t.Fatalf("after delete should be ErrNotFound, got %v", err)
	}
	// 幂等删除。
	if err := Delete(target); err != nil {
		t.Fatalf("idempotent delete failed: %v", err)
	}
}

func TestLoadNotFound(t *testing.T) {
	withTestDir(t)
	_, err := Load(TargetName("no-such-uuid", ""))
	if err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestOverwrite(t *testing.T) {
	withTestDir(t)
	target := TargetName("uuid-1", "passphrase")
	if err := Save(target, "v1"); err != nil {
		t.Fatal(err)
	}
	if err := Save(target, "v2"); err != nil {
		t.Fatal(err)
	}
	got, _ := Load(target)
	if got != "v2" {
		t.Fatalf("overwrite failed: %q", got)
	}
}
