package app

import (
	"strings"
	"testing"

	"github.com/pgpilot/pgpilot/internal/driver"
)

func TestBuildWhere_Filters(t *testing.T) {
	typeMap := map[string]string{"a": "text", "n": "int4"}
	where, args := buildWhere(BrowseRequest{
		Filters: []GridFilter{
			{Column: "a", Op: "eq", Value: "x"},
			{Column: "n", Op: "gt", Value: "10"},
			{Column: "a", Op: "isnull"},
			{Column: "a", Op: "in", Value: "p,q\nr"},
			{Column: "n", Op: "between", Value: "1", Value2: "9"},
		},
	}, typeMap)
	if !strings.Contains(where, `"a" = $1::text`) {
		t.Fatalf("eq wrong: %s", where)
	}
	if !strings.Contains(where, `"n" > $2::int4`) {
		t.Fatalf("gt wrong: %s", where)
	}
	if !strings.Contains(where, `"a" IS NULL`) {
		t.Fatalf("isnull wrong: %s", where)
	}
	if !strings.Contains(where, `IN ($3::text, $4::text, $5::text)`) {
		t.Fatalf("in wrong: %s", where)
	}
	if !strings.Contains(where, `BETWEEN $6::int4 AND $7::int4`) {
		t.Fatalf("between wrong: %s", where)
	}
	if len(args) != 7 {
		t.Fatalf("args: %d", len(args))
	}
}

func TestBuildWhere_CustomWhereOverrides(t *testing.T) {
	typeMap := map[string]string{"a": "text"}
	where, args := buildWhere(BrowseRequest{
		Filters: []GridFilter{{Column: "a", Op: "eq", Value: "x"}},
		Where:   "a LIKE '%z%'",
	}, typeMap)
	if where != "(a LIKE '%z%')" {
		t.Fatalf("custom where should override: %s", where)
	}
	if args != nil {
		t.Fatalf("custom where has no args: %v", args)
	}
}

func TestSanitizeOrderBy(t *testing.T) {
	typeMap := map[string]string{"id": "int4", "name": "text"}
	ok, err := sanitizeOrderBy(`"name" DESC, id ASC`, typeMap)
	if err != nil {
		t.Fatal(err)
	}
	if ok != `"name" DESC, "id" ASC` {
		t.Fatalf("sanitize wrong: %s", ok)
	}
	// 非法列名拒绝（防注入）。
	if _, err := sanitizeOrderBy("evil; DROP TABLE x", typeMap); err == nil {
		t.Fatal("injection should be rejected")
	}
	// 非法方向拒绝。
	if _, err := sanitizeOrderBy("id SIDEWAYS", typeMap); err == nil {
		t.Fatal("bad direction should be rejected")
	}
}

func TestErrorKindMapping(t *testing.T) {
	info := &driver.ErrorInfo{Message: "statement timeout", Code: "57014"}
	if info.Error() != "statement timeout" {
		t.Fatal("ErrorInfo should implement error")
	}
}
