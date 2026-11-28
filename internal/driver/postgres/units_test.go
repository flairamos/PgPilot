package postgres

import (
	"strings"
	"testing"

	"github.com/pgpilot/pgpilot/internal/driver"
)

func TestBuildDSN_SSLModes(t *testing.T) {
	cases := []struct {
		mode string
		want string
	}{
		{"disable", "sslmode=disable"},
		{"require", "sslmode=require"},
		{"verify-ca", "sslmode=verify-ca"},
		{"verify-full", "sslmode=verify-full"},
		{"bogus", "sslmode=disable"}, // 未知模式兜底
		{"", "sslmode=disable"},
	}
	for _, tc := range cases {
		dsn := buildDSN(driver.ConnConfig{
			Host: "h", Port: 5432, User: "u", Password: "p", Database: "d", SSLMode: tc.mode,
		}, "h", 5432)
		if !strings.Contains(dsn, tc.want) {
			t.Errorf("mode %q: dsn %q missing %q", tc.mode, dsn, tc.want)
		}
	}
}

func TestBuildDSN_CertParams(t *testing.T) {
	dsn := buildDSN(driver.ConnConfig{
		Host: "h", Port: 5432, Database: "d", User: "u",
		SSLMode: "verify-full", SSLCert: "/c.pem", SSLKey: "/k.pem", SSLRootCert: "/ca.pem",
	}, "h", 5432)
	for _, want := range []string{"sslcert=/c.pem", "sslkey=/k.pem", "sslrootcert=/ca.pem"} {
		if !strings.Contains(dsn, want) {
			t.Errorf("dsn missing %s: %s", want, dsn)
		}
	}
}

func TestEscapeDSNValue(t *testing.T) {
	if got := escapeDSNValue("plain"); got != "plain" {
		t.Errorf("plain: %q", got)
	}
	if got := escapeDSNValue("with space"); got != `'with space'` {
		t.Errorf("space: %q", got)
	}
	if got := escapeDSNValue(`it's`); got != `'it\'s'` {
		t.Errorf("quote: %q", got)
	}
}

func TestBuildKeyWhere(t *testing.T) {
	pkTypes := map[string]string{"id": "int4", "code": "text"}
	where, args, err := buildKeyWhere(driver.RowKey{Values: map[string]any{"id": "1", "code": "x"}}, pkTypes, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 确定性排序（字母序）：code 在前、id 在后。
	if !strings.Contains(where, `"code" = $1::text AND "id" = $2::int4`) {
		t.Fatalf("where malformed: %s", where)
	}
	if len(args) != 2 {
		t.Fatalf("args len: %d", len(args))
	}
	// 缺主键值应报错。
	_, _, err = buildKeyWhere(driver.RowKey{Values: map[string]any{"id": "1"}}, pkTypes, 0)
	if err == nil {
		t.Fatal("missing pk value should error")
	}
}

func TestClassifyStatement(t *testing.T) {
	if classifyStatement("SELECT 1") != "SELECT" {
		t.Fatal("select")
	}
	if classifyStatement("insert into t values(1)") != "DML" {
		t.Fatal("dml")
	}
	if classifyStatement("CREATE TABLE x(a int)") != "DDL" {
		t.Fatal("ddl")
	}
	if classifyStatement("SET timezone = 'UTC'") != "OTHER" {
		t.Fatal("other")
	}
}

func TestParseTriggerType(t *testing.T) {
	timing, events, level := parseTriggerType(
		`CREATE TRIGGER trg AFTER INSERT ON t FOR EACH ROW EXECUTE FUNCTION fn()`)
	if timing != "AFTER" || events != "INSERT" || level != "ROW" {
		t.Fatalf("got %s %s %s", timing, events, level)
	}
}

func TestQuoteLiteral(t *testing.T) {
	if quoteLiteral("a'b") != `'a''b'` {
		t.Fatal("quote")
	}
}
