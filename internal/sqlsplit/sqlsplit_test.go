package sqlsplit

import (
	"strings"
	"testing"
)

func TestSplitStatements_Basic(t *testing.T) {
	got := SplitStatements("SELECT 1; SELECT 2;")
	if len(got) != 2 {
		t.Fatalf("want 2 statements, got %d: %v", len(got), got)
	}
	if strings.TrimSpace(got[0].Text) != "SELECT 1" || strings.TrimSpace(got[1].Text) != "SELECT 2" {
		t.Fatalf("wrong texts: %q, %q", got[0].Text, got[1].Text)
	}
	if !got[0].Semicoloned || !got[1].Semicoloned {
		t.Fatal("both should be semicoloned")
	}
}

func TestSplitStatements_DollarQuote(t *testing.T) {
	in := `CREATE FUNCTION f() RETURNS void AS $$ BEGIN RAISE NOTICE 'a;b'; END; $$ LANGUAGE plpgsql; SELECT 1;`
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("want 2, got %d: %+v", len(got), got)
	}
	if !strings.Contains(got[0].Text, "a;b") {
		t.Fatalf("dollar-quoted body truncated: %q", got[0].Text)
	}
}

func TestSplitStatements_NamedDollarQuote(t *testing.T) {
	in := "SELECT $tag$ ; ; $tag$; SELECT 2"
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("want 2, got %d", len(got))
	}
	if strings.Count(got[0].Text, ";") != 2 {
		t.Fatalf("inner semicolons should be preserved: %q", got[0].Text)
	}
}

func TestSplitStatements_StringWithSemicolon(t *testing.T) {
	in := `SELECT 'a;b' FROM t; SELECT "col;name" FROM t2`
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("want 2, got %d: %+v", len(got), got)
	}
}

func TestSplitStatements_EscapedQuote(t *testing.T) {
	in := `SELECT 'it\'s; ok'; SELECT 2;`
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("escaped quote should not split: got %d: %+v", len(got), got)
	}
	if !strings.Contains(got[0].Text, `it\'s; ok`) {
		t.Fatalf("text wrong: %q", got[0].Text)
	}
}

func TestSplitStatements_DoubleSingleQuote(t *testing.T) {
	in := `SELECT 'a''b;c'; SELECT 2;`
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("want 2, got %d", len(got))
	}
}

func TestSplitStatements_Comments(t *testing.T) {
	in := "-- comment; with semicolon\nSELECT 1;\n/* block; comment */ SELECT 2;"
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("comments should not split: got %d", len(got))
	}
	if !strings.Contains(got[0].Text, "-- comment") {
		t.Fatalf("leading comment should be kept: %q", got[0].Text)
	}
}

func TestSplitStatements_NestedBlockComment(t *testing.T) {
	in := "/* outer /* inner ; */ still ; */ SELECT 1;"
	got := SplitStatements(in)
	if len(got) != 1 {
		t.Fatalf("nested block comment should not split: got %d", len(got))
	}
}

func TestSplitStatements_NoTrailingSemicolon(t *testing.T) {
	in := "SELECT 1; SELECT 2"
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("want 2, got %d", len(got))
	}
	if got[1].Semicoloned {
		t.Fatal("last statement should not be marked semicoloned")
	}
}

func TestSplitStatements_WhitespaceOnly(t *testing.T) {
	in := ";;  \n -- only comment\n ;"
	got := SplitStatements(in)
	if len(got) != 0 {
		t.Fatalf("whitespace/comment-only input should produce nothing: got %d", len(got))
	}
}

func TestSplitStatements_StartLine(t *testing.T) {
	in := "SELECT 1;\n\nSELECT 2;"
	got := SplitStatements(in)
	if got[1].StartLine != 3 {
		t.Fatalf("second statement should start at line 3, got %d", got[1].StartLine)
	}
}

func TestSplitStatements_DollarVsOperator(t *testing.T) {
	// $1 参数占位符、$ 运算符不应被视为美元引号。
	in := `SELECT $1 + a $ b; SELECT 2;`
	got := SplitStatements(in)
	if len(got) != 2 {
		t.Fatalf("want 2, got %d: %+v", len(got), got)
	}
}

func TestFirstKeyword(t *testing.T) {
	cases := map[string]string{
		"  SELECT 1":             "SELECT",
		"-- c\nupdate t set x=1": "UPDATE",
		"/*x*/ Truncate table t": "TRUNCATE",
		"(select 1)":             "SELECT",
		"":                       "",
	}
	for in, want := range cases {
		if got := FirstKeyword(in); got != want {
			t.Errorf("FirstKeyword(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScanDollarQuoted_Unclosed(t *testing.T) {
	// 未闭合的美元引号应消费到输入末尾而不是 panic/死循环。
	got := SplitStatements("SELECT $$abc;def")
	if len(got) != 1 {
		t.Fatalf("want 1, got %d", len(got))
	}
}

func TestStatementAt(t *testing.T) {
	in := "SELECT 1;\n\nSELECT 2;\nSELECT 3"
	cases := []struct {
		name string
		off  int
		want string
	}{
		{"start", 0, "SELECT 1"},
		{"middle", 5, "SELECT 1"},
		{"semicolon", 8, "SELECT 1"},
		{"just after semicolon", 9, "SELECT 1"},
		{"blank line", 10, "SELECT 2"},
		{"second start", 11, "SELECT 2"},
		{"second end", 19, "SELECT 2"},
		{"second newline", 20, "SELECT 2"},
		{"third start", 21, "SELECT 3"},
		{"beyond end", 500, "SELECT 3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := StatementAt(in, c.off); got != c.want {
				t.Fatalf("StatementAt(%q, %d) = %q, want %q", in, c.off, got, c.want)
			}
		})
	}
	if got := StatementAt("   ", 0); got != "" {
		t.Fatalf("empty input should return empty, got %q", got)
	}
	if got := StatementAt("SELECT $$a;b$$; SELECT 2", 9); got != "SELECT $$a;b$$" {
		t.Fatalf("cursor inside dollar quote should stay in statement, got %q", got)
	}
}
