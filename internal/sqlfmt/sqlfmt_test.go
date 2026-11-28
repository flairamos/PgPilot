package sqlfmt

import (
	"strings"
	"testing"
)

func TestFormat_KeywordsUppercase(t *testing.T) {
	out := Format("select a, b from t where x = 1")
	if !strings.Contains(out, "SELECT") || !strings.Contains(out, "FROM") || !strings.Contains(out, "WHERE") {
		t.Fatalf("keywords not uppercased: %q", out)
	}
	if out != "SELECT a, b\nFROM t\nWHERE x = 1" {
		t.Fatalf("unexpected format: %q", out)
	}
}

func TestFormat_StringsUntouched(t *testing.T) {
	out := Format(`select 'from where' as x`)
	if !strings.Contains(out, `'from where'`) {
		t.Fatalf("string literal altered: %q", out)
	}
}

func TestFormat_MultiClause(t *testing.T) {
	out := Format("select id,name from users u where a=1 and b=2 order by id desc limit 10")
	for _, want := range []string{"\nFROM users u", "\nWHERE a = 1", "\n  AND b = 2", "\nORDER BY id DESC", "\nLIMIT 10"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestFormat_EmptyAndNested(t *testing.T) {
	if Format("") != "" {
		t.Fatal("empty should stay empty")
	}
	out := Format("select (select count(*) from x) as n from t")
	// 函数名不大写（PG 惯例），子查询括号后保留空格。
	if !strings.Contains(out, "count(*)") {
		t.Fatalf("nested parens mangled: %q", out)
	}
	if !strings.Contains(out, "SELECT ( SELECT") {
		t.Fatalf("subquery spacing wrong: %q", out)
	}
}
