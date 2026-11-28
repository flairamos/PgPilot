package postgres

import (
	"strings"
	"testing"

	"github.com/pgpilot/pgpilot/internal/driver"
)

func sp(s string) *string { return &s }
func bp(b bool) *bool     { return &b }

func baseTable() *driver.TableStructure {
	return &driver.TableStructure{
		Schema: "public",
		Table:  "users",
		Columns: []driver.ColumnStructure{
			{Name: "id", DataType: "bigint", Nullable: false, IsPK: true},
			{Name: "name", DataType: "text", Nullable: false, Default: "'x'"},
			{Name: "email", DataType: "text", Nullable: true},
		},
		Indexes: []driver.IndexInfo{
			{Name: "users_pkey", IsUnique: true, IsPrimary: true, Columns: []string{"id"}},
			{Name: "users_email_idx", Columns: []string{"email"}},
		},
		Constraints: []driver.ConstraintInfo{
			{Name: "users_pkey", Type: "p", Columns: []string{"id"}},
		},
	}
}

func containsSQL(list []driver.DDLStatement, frag string) bool {
	for _, st := range list {
		if strings.Contains(st.SQL, frag) {
			return true
		}
	}
	return false
}

func TestPlanNewTable(t *testing.T) {
	preview, err := planNewTable("public", &driver.NewTableSpec{
		Name:    "users",
		Comment: "用户表",
		Columns: []driver.NewColumn{
			{Name: "id", Type: "bigint", Nullable: false},
			{Name: "name", Type: "text", Nullable: true, Default: "'anonymous'", Comment: "名称"},
		},
		PrimaryKey: []string{"id"},
		Indexes: []driver.IndexChange{
			{Name: "users_name_idx", Columns: []string{"name"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Statements) != 4 {
		t.Fatalf("statements=%d, want 4: %#v", len(preview.Statements), preview.Statements)
	}
	if !containsSQL(preview.Statements, `CREATE TABLE "public"."users"`) {
		t.Fatalf("missing CREATE TABLE: %#v", preview.Statements)
	}
	if !containsSQL(preview.Statements, `"id" bigint NOT NULL`) {
		t.Fatalf("missing id definition")
	}
	if !containsSQL(preview.Statements, `DEFAULT 'anonymous'`) {
		t.Fatalf("missing default")
	}
	if !containsSQL(preview.Statements, `CONSTRAINT "users_pkey" PRIMARY KEY ("id")`) {
		t.Fatalf("missing primary key")
	}
	if !containsSQL(preview.Statements, `COMMENT ON TABLE "public"."users" IS '用户表'`) {
		t.Fatalf("missing table comment")
	}
	if !containsSQL(preview.Statements, `COMMENT ON COLUMN "public"."users"."name" IS '名称'`) {
		t.Fatalf("missing column comment")
	}
	if !containsSQL(preview.Statements, `CREATE INDEX "users_name_idx" ON "public"."users" USING btree ("name")`) {
		t.Fatalf("missing index: %#v", preview.Statements)
	}
	if preview.Destructive {
		t.Fatal("new table must not be destructive")
	}
}

func TestPlanColumnChanges(t *testing.T) {
	req := driver.TableChangeRequest{
		Schema: "public", Table: "users",
		Columns: []driver.ColumnChange{
			{Action: "add", Name: "age", Type: "integer", Nullable: bp(false), Default: sp("0")},
			{Action: "alter", Original: "name", Name: "display_name", Type: "character varying(100)",
				Nullable: bp(false), Default: sp("'n'"), Comment: sp("显示名")},
			{Action: "drop", Original: "email"},
		},
		Indexes: []driver.IndexChange{
			{Action: "add", Name: "users_display_idx", Unique: true, Columns: []string{"display_name"}},
		},
		Constraints: []driver.ConstraintChange{
			{Action: "add", Name: "users_age_check", Type: "c", CheckExpr: "age >= 0"},
		},
	}
	preview, err := planChanges(baseTable(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.Destructive {
		t.Fatal("drop column must be destructive")
	}
	if !containsSQL(preview.Statements, `DROP COLUMN "email"`) {
		t.Fatal("missing drop column")
	}
	if !containsSQL(preview.Statements, `RENAME COLUMN "name" TO "display_name"`) {
		t.Fatal("missing rename")
	}
	if !containsSQL(preview.Statements, `TYPE character varying(100) USING "display_name"::character varying(100)`) {
		t.Fatal("missing type change")
	}
	if !containsSQL(preview.Statements, `SET DEFAULT 'n'`) {
		t.Fatal("missing default change")
	}
	if !containsSQL(preview.Statements, `COMMENT ON COLUMN "public"."users"."display_name" IS '显示名'`) {
		t.Fatal("missing column comment")
	}
	if !containsSQL(preview.Statements, `ADD COLUMN "age" integer NOT NULL DEFAULT 0`) {
		t.Fatal("missing add column")
	}
	if !containsSQL(preview.Statements, `ADD CONSTRAINT "users_age_check" CHECK (age >= 0)`) {
		t.Fatal("missing check constraint")
	}
	if !containsSQL(preview.Statements, `CREATE UNIQUE INDEX "users_display_idx" ON "public"."users" USING btree ("display_name")`) {
		t.Fatal("missing index")
	}
	// 删除列必须发生在新增索引之前。
	dropAt, addAt := -1, -1
	for i, st := range preview.Statements {
		if strings.Contains(st.SQL, `DROP COLUMN "email"`) {
			dropAt = i
		}
		if strings.Contains(st.SQL, `CREATE UNIQUE INDEX`) {
			addAt = i
		}
	}
	if dropAt < 0 || addAt < 0 || dropAt > addAt {
		t.Fatalf("unexpected order: drop=%d add=%d", dropAt, addAt)
	}
}

func TestPlanIndexAndConstraintAdd(t *testing.T) {
	preview, err := planChanges(baseTable(), driver.TableChangeRequest{
		Schema: "public", Table: "users",
		Indexes: []driver.IndexChange{
			{Action: "drop", Name: "users_email_idx"},
			{Action: "add", Name: "users_email_hash", Method: "hash", Columns: []string{"email"}},
		},
		Constraints: []driver.ConstraintChange{
			{Action: "add", Name: "users_email_uq", Type: "u", Columns: []string{"email"}},
			{Action: "drop", Name: "users_pkey"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !containsSQL(preview.Statements, `DROP INDEX "public"."users_email_idx"`) {
		t.Fatal("missing drop index")
	}
	if !containsSQL(preview.Statements, `CREATE INDEX "users_email_hash" ON "public"."users" USING hash ("email")`) {
		t.Fatal("missing hash index")
	}
	if !containsSQL(preview.Statements, `ADD CONSTRAINT "users_email_uq" UNIQUE ("email")`) {
		t.Fatal("missing unique constraint")
	}
	if !containsSQL(preview.Statements, `DROP CONSTRAINT "users_pkey"`) {
		t.Fatal("missing drop constraint")
	}
}

func TestPlanForeignKeyConstraint(t *testing.T) {
	preview, err := planChanges(baseTable(), driver.TableChangeRequest{
		Schema: "public", Table: "users",
		Constraints: []driver.ConstraintChange{{
			Action: "add", Name: "users_org_fk", Type: "f",
			Columns: []string{"email"}, ForeignSchema: "public", ForeignTable: "orgs",
			ForeignColumns: []string{"id"}, OnDelete: "cascade", OnUpdate: "SET NULL",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `ADD CONSTRAINT "users_org_fk" FOREIGN KEY ("email") REFERENCES "public"."orgs" ("id") ON DELETE CASCADE ON UPDATE SET NULL`
	if !containsSQL(preview.Statements, want) {
		t.Fatalf("missing FK: %#v", preview.Statements)
	}
}

func TestPlanRenameTruncateDrop(t *testing.T) {
	p, err := planChanges(baseTable(), driver.TableChangeRequest{Schema: "public", Table: "users", RenameTable: "users_new"})
	if err != nil {
		t.Fatal(err)
	}
	if !containsSQL(p.Statements, `ALTER TABLE "public"."users" RENAME TO "users_new"`) || !p.Destructive {
		t.Fatalf("rename plan wrong: %#v", p)
	}

	p, err = planChanges(baseTable(), driver.TableChangeRequest{Schema: "public", Table: "users", Truncate: true, RestartIdentity: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Statements) != 1 || !strings.Contains(p.Statements[0].SQL, `TRUNCATE TABLE "public"."users" RESTART IDENTITY`) || !p.Destructive {
		t.Fatalf("truncate plan wrong: %#v", p)
	}

	p, err = planChanges(baseTable(), driver.TableChangeRequest{Schema: "public", Table: "users", DropTable: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Statements) != 1 || !strings.Contains(p.Statements[0].SQL, `DROP TABLE "public"."users"`) || !p.Destructive {
		t.Fatalf("drop plan wrong: %#v", p)
	}
}

func TestPlanValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		req  driver.TableChangeRequest
	}{
		{"empty", driver.TableChangeRequest{Schema: "public", Table: "users"}},
		{"bad type", driver.TableChangeRequest{Schema: "public", Table: "users", Columns: []driver.ColumnChange{
			{Action: "add", Name: "x", Type: "int; DROP TABLE users", Nullable: bp(true)},
		}}},
		{"duplicate add", driver.TableChangeRequest{Schema: "public", Table: "users", Columns: []driver.ColumnChange{
			{Action: "add", Name: "x", Type: "int"}, {Action: "add", Name: "x", Type: "text"},
		}}},
		{"unknown column", driver.TableChangeRequest{Schema: "public", Table: "users", Columns: []driver.ColumnChange{
			{Action: "drop", Original: "nope"},
		}}},
		{"unknown index", driver.TableChangeRequest{Schema: "public", Table: "users", Indexes: []driver.IndexChange{
			{Action: "drop", Name: "nope"},
		}}},
		{"index missing column", driver.TableChangeRequest{Schema: "public", Table: "users", Indexes: []driver.IndexChange{
			{Action: "add", Name: "ix", Columns: []string{"nope"}},
		}}},
		{"bad method", driver.TableChangeRequest{Schema: "public", Table: "users", Indexes: []driver.IndexChange{
			{Action: "add", Name: "ix", Method: "btree; drop", Columns: []string{"id"}},
		}}},
		{"drop with body", driver.TableChangeRequest{Schema: "public", Table: "users", DropTable: true, Columns: []driver.ColumnChange{
			{Action: "add", Name: "x", Type: "int"},
		}}},
		{"fk mismatch", driver.TableChangeRequest{Schema: "public", Table: "users", Constraints: []driver.ConstraintChange{
			{Action: "add", Name: "fk", Type: "f", Columns: []string{"id"}, ForeignTable: "t", ForeignColumns: []string{"a", "b"}},
		}}},
		{"bad constraint action", driver.TableChangeRequest{Schema: "public", Table: "users", Constraints: []driver.ConstraintChange{
			{Action: "alter", Name: "x"},
		}}},
	}
	for _, tc := range cases {
		if _, err := planChanges(baseTable(), tc.req); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestPlanQuotedIdentifierIsSafe(t *testing.T) {
	preview, err := planChanges(baseTable(), driver.TableChangeRequest{
		Schema: "public", Table: "users",
		Columns: []driver.ColumnChange{{Action: "add", Name: `x"; DROP TABLE users; --`, Type: "text", Nullable: bp(true)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !containsSQL(preview.Statements, `"x""; DROP TABLE users; --"`) {
		t.Fatalf("identifier not safely quoted: %#v", preview.Statements)
	}
}

func TestPlanDisallowsGeneratedColumnAlter(t *testing.T) {
	current := baseTable()
	current.Columns = append(current.Columns, driver.ColumnStructure{
		Name: "full_name", DataType: "text", Nullable: true, Generated: "s",
	})
	_, err := planChanges(current, driver.TableChangeRequest{
		Schema: "public", Table: "users",
		Columns: []driver.ColumnChange{{Action: "alter", Original: "full_name", Default: sp("'x'")}},
	})
	if err == nil {
		t.Fatal("expected generated column alter error")
	}
}
