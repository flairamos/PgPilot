package connmgr

import (
	"os"
	"path/filepath"
	"testing"
)

// withTempDir 在独立数据目录中运行（不污染真实用户配置）。
func withTempDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PGPILOT_DATA_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", dir) // Linux os.UserConfigDir 兜底
}

func TestCreateUpdateDelete(t *testing.T) {
	withTempDir(t)
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	c, err := m.Create(ConnConfig{Name: "dev", Host: "localhost", Port: 5432, Database: "postgres", User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	if c.ID == "" || c.Port != 5432 || c.PoolSize != 10 || c.SSLMode != "disable" {
		t.Fatalf("normalize failed: %+v", c)
	}
	if _, err := m.Create(ConnConfig{Name: "dev"}); err != ErrDuplicate {
		t.Fatalf("duplicate name should fail: %v", err)
	}
	c.Comment = "updated"
	if err := m.Update(c); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(c.ID)
	if got.Comment != "updated" {
		t.Fatal("update lost")
	}
	if err := m.Delete(c.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(c.ID); err != ErrNotFound {
		t.Fatal("should be gone")
	}
}

func TestPersistenceRoundtrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PGPILOT_DATA_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)

	m, _ := New()
	_, err := m.Create(ConnConfig{Name: "prod", Host: "db.example.com", Port: 5433, Database: "app",
		User: "admin", SSLMode: "verify-full", QueryTimeoutSecs: 30})
	if err != nil {
		t.Fatal(err)
	}

	// 重新加载。
	m2, err := New()
	if err != nil {
		t.Fatal(err)
	}
	list := m2.List()
	if len(list) != 1 || list[0].Name != "prod" || list[0].Port != 5433 ||
		list[0].QueryTimeoutSecs != 30 {
		t.Fatalf("roundtrip mismatch: %+v", list)
	}
}

func TestSchemaMigration_V1ToV2(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PGPILOT_DATA_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)

	// 手写一份 v1 旧配置（无 QueryTimeoutSecs 字段、schemaVersion=1）。
	path := filepath.Join(dir, "PgPilot", "connections.json")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	old := `{
  "schemaVersion": 1,
  "connections": [
    {"id": "abc", "name": "legacy", "host": "h", "port": 5432, "database": "d",
     "user": "u", "sslMode": "disable", "poolSize": 5, "connectTimeoutSecs": 10,
     "savePassword": false, "hasCredential": false, "sortOrder": 0}
  ]
}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New()
	if err != nil {
		t.Fatalf("migration should not fail: %v", err)
	}
	list := m.List()
	if len(list) != 1 {
		t.Fatal("legacy connection lost")
	}
	if list[0].QueryTimeoutSecs != 0 {
		t.Fatalf("v2 default should be 0, got %d", list[0].QueryTimeoutSecs)
	}
	// 迁移后应持久化为新版本。
	m2, _ := New()
	if len(m2.List()) != 1 {
		t.Fatal("migrated config not persisted")
	}
}

func TestCorruptedConfigNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PGPILOT_DATA_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "PgPilot", "connections.json")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte("{ not json"), 0o600)
	if _, err := New(); err == nil {
		t.Fatal("corrupted config should error, not be overwritten")
	}
}

func TestGroupsAndReorder(t *testing.T) {
	withTempDir(t)
	m, _ := New()
	a, _ := m.Create(ConnConfig{Name: "a", Group: "g1"})
	b, _ := m.Create(ConnConfig{Name: "b", Group: ""})
	if groups := m.Groups(); len(groups) != 1 || groups[0] != "g1" {
		t.Fatalf("groups wrong: %v", groups)
	}
	if err := m.MoveToGroup(b.ID, "g1"); err != nil {
		t.Fatal(err)
	}
	if err := m.RenameGroup("g1", "g2"); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(a.ID)
	if got.Group != "g2" {
		t.Fatal("rename should move members")
	}
	if err := m.DeleteGroup("g2"); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(a.ID)
	if got.Group != "" {
		t.Fatal("delete group should ungroup members")
	}
	if err := m.Reorder([]string{b.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	list := m.List()
	if list[0].ID != b.ID {
		t.Fatal("reorder not applied")
	}
}

func TestGroupEntities(t *testing.T) {
	withTempDir(t)
	m, _ := New()

	// 空分组可创建并出现在列表
	if err := m.CreateGroup("生产环境"); err != nil {
		t.Fatal(err)
	}
	if groups := m.Groups(); len(groups) != 1 || groups[0] != "生产环境" {
		t.Fatalf("empty group should exist: %v", groups)
	}
	// 重名拒绝
	if err := m.CreateGroup("生产环境"); err != ErrDuplicateGroup {
		t.Fatalf("duplicate group should fail: %v", err)
	}
	// 与连接引用分组重名也拒绝
	if _, err := m.Create(ConnConfig{Name: "c1", Group: "生产环境"}); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateGroup("生产环境"); err != ErrDuplicateGroup {
		t.Fatalf("duplicate vs connection group should fail: %v", err)
	}
	// 保留名「未分组」拒绝
	if err := m.CreateGroup("未分组"); err == nil {
		t.Fatal("reserved name should fail")
	}
	// 空名拒绝
	if err := m.CreateGroup("  "); err == nil {
		t.Fatal("blank name should fail")
	}
	// 删除分组：显式列表清除 + 组内连接移入未分组
	if err := m.DeleteGroup("生产环境"); err != nil {
		t.Fatal(err)
	}
	if groups := m.Groups(); len(groups) != 0 {
		t.Fatalf("group should be gone: %v", groups)
	}
	got, _ := m.Get(m.List()[0].ID)
	if got.Group != "" {
		t.Fatalf("connection should be ungrouped: %+v", got)
	}
}

func TestSchemaMigration_V2ToV3_Groups(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PGPILOT_DATA_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "PgPilot", "connections.json")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	v2 := `{
  "schemaVersion": 2,
  "connections": [
    {"id": "x", "name": "n", "group": "旧组", "host": "h", "port": 5432, "database": "d",
     "user": "u", "sslMode": "disable", "poolSize": 5, "connectTimeoutSecs": 10,
     "queryTimeoutSecs": 0, "savePassword": false, "hasCredential": false, "sortOrder": 0}
  ]
}`
	if err := os.WriteFile(path, []byte(v2), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	groups := m.Groups()
	if len(groups) != 1 || groups[0] != "旧组" {
		t.Fatalf("v2 groups not migrated: %v", groups)
	}
	if m.List()[0].Group != "旧组" {
		t.Fatal("connection group lost in migration")
	}
}

// TestRenameGroup_Comprehensive 改名全场景（回归：旧实现漏改显式列表）。
func TestRenameGroup_Comprehensive(t *testing.T) {
	withTempDir(t)
	m, _ := New()
	// 场景准备：显式空分组 gA、含连接的显式分组 gB、纯连接派生组 gC、目标冲突组 gD
	if err := m.CreateGroup("gA"); err != nil {
		t.Fatal(err)
	}
	c1, _ := m.Create(ConnConfig{Name: "c1", Group: "gB"})
	if _, err := m.Create(ConnConfig{Name: "c2", Group: "gC"}); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateGroup("gD"); err != nil {
		t.Fatal(err)
	}

	// 1. 改名显式空分组 gA → gA2
	if err := m.RenameGroup("gA", "gA2"); err != nil {
		t.Fatal(err)
	}
	if groups := m.Groups(); !contains(groups, "gA2") || contains(groups, "gA") {
		t.Fatalf("rename explicit empty group: %v", groups)
	}

	// 2. 改名含连接的显式分组 gB → gB2：连接引用必须同步
	if err := m.RenameGroup("gB", "gB2"); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(c1.ID)
	if got.Group != "gB2" {
		t.Fatalf("connection group not renamed: %+v", got)
	}
	if groups := m.Groups(); contains(groups, "gB") || !contains(groups, "gB2") {
		t.Fatalf("old name must not remain: %v", groups)
	}

	// 3. 改名纯连接派生组 gC → gC2（不在显式列表）
	if err := m.RenameGroup("gC", "gC2"); err != nil {
		t.Fatal(err)
	}
	if groups := m.Groups(); contains(groups, "gC") || !contains(groups, "gC2") {
		t.Fatalf("derived group rename: %v", groups)
	}

	// 4. 改名到冲突目标 → ErrDuplicateGroup，且原状态不被破坏
	if err := m.RenameGroup("gC2", "gD"); err != ErrDuplicateGroup {
		t.Fatalf("conflict target should fail: %v", err)
	}
	if groups := m.Groups(); !contains(groups, "gC2") || !contains(groups, "gD") {
		t.Fatalf("conflict must not mutate: %v", groups)
	}

	// 5. from == to → no-op 成功
	if err := m.RenameGroup("gC2", "gC2"); err != nil {
		t.Fatalf("same-name rename should be no-op: %v", err)
	}

	// 6. 空名 / 保留名「未分组」拒绝
	if err := m.RenameGroup("gC2", ""); err == nil {
		t.Fatal("empty target should fail")
	}
	if err := m.RenameGroup("gC2", "未分组"); err == nil {
		t.Fatal("reserved target should fail")
	}

	// 7. 重命名后持久化往返
	if err := m.RenameGroup("gD", "gD_renamed"); err != nil {
		t.Fatal(err)
	}
	m2, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if groups := m2.Groups(); !contains(groups, "gD_renamed") || contains(groups, "gD") {
		t.Fatalf("rename not persisted: %v", groups)
	}
}

// TestDeleteGroup_Mixed 删除分组：显式列表清理 + 连接移入未分组 + 其他组不受影响。
func TestDeleteGroup_Mixed(t *testing.T) {
	withTempDir(t)
	m, _ := New()
	if err := m.CreateGroup("del_me"); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateGroup("keep_me"); err != nil {
		t.Fatal(err)
	}
	c1, _ := m.Create(ConnConfig{Name: "c1", Group: "del_me"})
	c2, _ := m.Create(ConnConfig{Name: "c2", Group: "keep_me"})

	if err := m.DeleteGroup("del_me"); err != nil {
		t.Fatal(err)
	}
	groups := m.Groups()
	if contains(groups, "del_me") || !contains(groups, "keep_me") {
		t.Fatalf("delete wrong: %v", groups)
	}
	got1, _ := m.Get(c1.ID)
	got2, _ := m.Get(c2.ID)
	if got1.Group != "" {
		t.Fatalf("c1 should be ungrouped: %+v", got1)
	}
	if got2.Group != "keep_me" {
		t.Fatalf("c2 must keep its group: %+v", got2)
	}
}

// TestMoveToGroup_Scenarios 移动连接：换组 / 移入未分组 / 保留名归一化 / 不存在连接。
func TestMoveToGroup_Scenarios(t *testing.T) {
	withTempDir(t)
	m, _ := New()
	if err := m.CreateGroup("target"); err != nil {
		t.Fatal(err)
	}
	c1, _ := m.Create(ConnConfig{Name: "c1"})

	// 移入显式组
	if err := m.MoveToGroup(c1.ID, "target"); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(c1.ID)
	if got.Group != "target" {
		t.Fatalf("move to group failed: %+v", got)
	}
	if groups := m.Groups(); !contains(groups, "target") {
		t.Fatalf("target must be listed: %v", groups)
	}

	// 移入未分组（空串）
	if err := m.MoveToGroup(c1.ID, ""); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(c1.ID)
	if got.Group != "" {
		t.Fatalf("move to ungrouped failed: %+v", got)
	}

	// 保留名「未分组」归一化为空串
	if err := m.MoveToGroup(c1.ID, "未分组"); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(c1.ID)
	if got.Group != "" {
		t.Fatalf("reserved name should normalize to empty: %+v", got)
	}

	// 不存在的连接
	if err := m.MoveToGroup("no-such-id", "target"); err != ErrNotFound {
		t.Fatalf("missing connection should be ErrNotFound: %v", err)
	}

	// 移动后再删除分组：连接回未分组
	if err := m.MoveToGroup(c1.ID, "target"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteGroup("target"); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(c1.ID)
	if got.Group != "" {
		t.Fatalf("after delete group conn should be ungrouped: %+v", got)
	}
}

// TestCreateGroup_ReservedAndDuplicates 创建分组的校验边界。
func TestCreateGroup_ReservedAndDuplicates(t *testing.T) {
	withTempDir(t)
	m, _ := New()
	if err := m.CreateGroup("A"); err != nil {
		t.Fatal(err)
	}
	c, _ := m.Create(ConnConfig{Name: "c", Group: "B"})
	if err := m.CreateGroup("B"); err != ErrDuplicateGroup {
		t.Fatal("group duplicated by connection reference should fail")
	}
	// 删除连接后同名分组可创建
	if err := m.Delete(c.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateGroup("B"); err != nil {
		t.Fatalf("after conn deleted, group should be creatable: %v", err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestDuplicateCopies(t *testing.T) {
	withTempDir(t)
	m, _ := New()
	src, _ := m.Create(ConnConfig{Name: "src", Host: "h", SavePassword: true, HasCredential: true})
	dst, err := m.Duplicate(src.ID, "copy")
	if err != nil {
		t.Fatal(err)
	}
	if dst.Name != "copy" || dst.ID == src.ID {
		t.Fatalf("duplicate wrong: %+v", dst)
	}
	got, _ := m.Get(dst.ID)
	if !got.HasCredential {
		t.Fatal("credential flag should copy")
	}
}
