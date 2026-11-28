package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
)

func schemaExec(t *testing.T, c driver.Connection, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sess, err := c.Session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	res, err := sess.Exec(ctx, sql, 10, nil)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, st := range res.Statements {
		if st.Error != nil {
			t.Fatalf("statement %d failed: %s", st.Index, st.Error.Message)
		}
	}
}

func TestIntegration_SchemaEditor(t *testing.T) {
	testDSN(t)
	c := openTest(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ed := c.Schema()

	schemaExec(t, c, `
		DROP SCHEMA IF EXISTS m9 CASCADE;
		CREATE SCHEMA m9;
		CREATE TABLE m9.users (
			id bigint PRIMARY KEY,
			name text NOT NULL DEFAULT 'x'
		);
		INSERT INTO m9.users VALUES (1, 'a');
	`)

	st, err := ed.Structure(ctx, "m9", "users")
	if err != nil {
		t.Fatal(err)
	}
	if st.Kind != "table" || !st.Editable || len(st.Columns) != 2 || len(st.Constraints) == 0 {
		t.Fatalf("unexpected structure: %#v", st)
	}
	if !st.Columns[0].IsPK {
		t.Fatal("id should be PK")
	}

	preview, err := ed.PreviewChanges(ctx, driver.TableChangeRequest{
		Schema: "m9", Table: "users",
		Columns: []driver.ColumnChange{
			{Action: "add", Name: "email", Type: "text", Nullable: bp(true)},
			{Action: "alter", Original: "name", Type: "character varying(100)", Nullable: bp(false), Default: sp("'anon'")},
		},
		Indexes: []driver.IndexChange{{Action: "add", Name: "users_email_ix", Unique: true, Columns: []string{"email"}}},
		Constraints: []driver.ConstraintChange{
			{Action: "add", Name: "users_email_ck", Type: "c", CheckExpr: "email IS NULL OR position('@' in email) > 1"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Statements) == 0 {
		t.Fatal("empty preview")
	}
	report, err := ed.ApplyChanges(ctx, driver.TableChangeRequest{
		Schema: "m9", Table: "users", ConfirmDestructive: true,
		Columns: []driver.ColumnChange{
			{Action: "add", Name: "email", Type: "text", Nullable: bp(true)},
			{Action: "alter", Original: "name", Type: "character varying(100)", Nullable: bp(false), Default: sp("'anon'")},
		},
		Indexes: []driver.IndexChange{{Action: "add", Name: "users_email_ix", Unique: true, Columns: []string{"email"}}},
		Constraints: []driver.ConstraintChange{
			{Action: "add", Name: "users_email_ck", Type: "c", CheckExpr: "email IS NULL OR position('@' in email) > 1"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Error != nil || report.FailedIndex != -1 {
		t.Fatalf("apply report: %#v", report)
	}
	st, err = ed.Structure(ctx, "m9", "users")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Columns) != 3 {
		t.Fatalf("columns=%d after apply", len(st.Columns))
	}
	var found bool
	for _, ix := range st.Indexes {
		if ix.Name == "users_email_ix" {
			found = true
		}
	}
	if !found {
		t.Fatal("index not created")
	}

	// 破坏性变更默认拒绝。
	if _, err := ed.ApplyChanges(ctx, driver.TableChangeRequest{
		Schema: "m9", Table: "users",
		Columns: []driver.ColumnChange{{Action: "drop", Original: "email"}},
	}); err == nil || !strings.Contains(err.Error(), "确认") {
		t.Fatalf("expected confirm_required, got %v", err)
	}

	// 事务回滚：新增列 + 会失败的 CHECK，整体应回滚。
	schemaExec(t, c, `INSERT INTO m9.users (id, name) VALUES (-1, 'bad');`)
	report, err = ed.ApplyChanges(ctx, driver.TableChangeRequest{
		Schema: "m9", Table: "users", ConfirmDestructive: false,
		Columns: []driver.ColumnChange{{Action: "add", Name: "tmp_col", Type: "integer", Nullable: bp(true)}},
		Constraints: []driver.ConstraintChange{
			{Action: "add", Name: "users_id_positive", Type: "c", CheckExpr: "id > 0"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Error == nil || report.FailedIndex < 0 {
		t.Fatalf("expected failure report, got %#v", report)
	}
	st, err = ed.Structure(ctx, "m9", "users")
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range st.Columns {
		if col.Name == "tmp_col" {
			t.Fatal("tmp_col should have been rolled back")
		}
	}

	// 新建表 + 索引 + 注释。
	created, err := ed.ApplyChanges(ctx, driver.TableChangeRequest{
		Schema: "m9", NewTable: &driver.NewTableSpec{
			Name: "created_by_test", Comment: "test table",
			Columns: []driver.NewColumn{
				{Name: "id", Type: "bigint", Nullable: false},
				{Name: "label", Type: "text", Nullable: true, Default: "'n'"},
			},
			PrimaryKey: []string{"id"},
			Indexes:    []driver.IndexChange{{Name: "created_by_test_label_ix", Columns: []string{"label"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Error != nil {
		t.Fatalf("create table: %#v", created)
	}
	st, err = ed.Structure(ctx, "m9", "created_by_test")
	if err != nil {
		t.Fatal(err)
	}
	if st.Comment != "test table" || !st.Editable || len(st.Columns) != 2 {
		t.Fatalf("created structure: %#v", st)
	}

	// 非法类型在预览阶段被拒绝。
	if _, err := ed.PreviewChanges(ctx, driver.TableChangeRequest{
		Schema: "m9", Table: "users",
		Columns: []driver.ColumnChange{{Action: "add", Name: "bad", Type: "not_a_type_xyz"}},
	}); err == nil {
		t.Fatal("expected invalid type error")
	}
}
