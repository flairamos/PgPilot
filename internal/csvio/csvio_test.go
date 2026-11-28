package csvio

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgpilot/pgpilot/internal/driver"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func strPtr(s string) *string { return &s }

func TestDetectDelimiter(t *testing.T) {
	cases := map[string]string{
		"a,b,c\n1,2,3": ",",
		"a;b;c\n1;2;3": ";",
		"a\tb\tc":      "\\t",
		"a|b|c":        "|",
		`"a,b",c,d`:    ",",
		`"a;b";c`:      ";",
		"single":       ",",
		"":             ",",
	}
	for in, want := range cases {
		if got := detectDelimiter(in); got != want {
			t.Errorf("detectDelimiter(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSniffFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	utf8Path := write("utf8.csv", []byte("\xEF\xBB\xBF姓名,备注\n张三,你好\n"))
	enc, delim, bom, err := sniffFile(utf8Path, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if enc != "utf-8" || delim != "," || !bom {
		t.Fatalf("utf8 sniff = %q %q %v", enc, delim, bom)
	}

	gbkData, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("姓名,备注\n张三,你好\n"))
	if err != nil {
		t.Fatal(err)
	}
	gbkPath := write("gbk.csv", gbkData)
	enc, delim, _, err = sniffFile(gbkPath, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if enc != "gbk" || delim != "," {
		t.Fatalf("gbk sniff = %q %q", enc, delim)
	}

	semiPath := write("semi.csv", []byte("a;b;c\n1;2;3\n"))
	enc, delim, _, err = sniffFile(semiPath, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if enc != "utf-8" || delim != ";" {
		t.Fatalf("semicolon sniff = %q %q", enc, delim)
	}

	// 强制编码/分隔符优先。
	enc, delim, _, err = sniffFile(utf8Path, "utf-8", "|")
	if err != nil {
		t.Fatal(err)
	}
	if enc != "utf-8" || delim != "|" {
		t.Fatalf("forced sniff = %q %q", enc, delim)
	}
}

func TestWriteRows(t *testing.T) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	cw.Comma = ','
	cols := []driver.ColumnDesc{{Name: "a"}, {Name: "b"}}
	rows := [][]*string{
		{strPtr("x,y"), nil},
		{strPtr("line\nbreak"), strPtr("=SUM(A1)")},
		{strPtr(""), strPtr("normal")},
	}
	wrote := false
	n, err := writeRows(cw, cols, rows, true, &wrote, ExportOptions{
		NullText:    "NULL",
		FormulaSafe: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 || !wrote {
		t.Fatalf("writeRows n=%d wrote=%v", n, wrote)
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		t.Fatal(err)
	}
	cr := csv.NewReader(strings.NewReader(buf.String()))
	cr.FieldsPerRecord = -1
	recs, err := cr.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 {
		t.Fatalf("want header+3 rows, got %d: %q", len(recs), recs)
	}
	if strings.Join(recs[0], ",") != "a,b" {
		t.Fatalf("header = %q", recs[0])
	}
	if recs[1][0] != "x,y" || recs[1][1] != "NULL" {
		t.Fatalf("row1 = %q", recs[1])
	}
	if recs[2][0] != "line\nbreak" || recs[2][1] != "'=SUM(A1)" {
		t.Fatalf("row2 = %q", recs[2])
	}
	if recs[3][0] != "" {
		t.Fatalf("empty string should stay empty, got %q", recs[3][0])
	}
}

func TestBuildMappings(t *testing.T) {
	cols := []driver.ColumnInfo{
		{Name: "id", DataType: "integer"},
		{Name: "name", DataType: "text"},
	}

	// 自动按表头匹配（大小写不敏感）。
	m, err := buildMappings([]string{"ID", "name"}, cols, nil, true, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m[0].column != "id" || m[1].column != "name" {
		t.Fatalf("mappings = %+v", m)
	}

	// 未匹配列需显式忽略。
	if _, err := buildMappings([]string{"id", "extra"}, cols, nil, true, 2); err == nil {
		t.Fatal("want unknown-column error")
	}
	m, err = buildMappings([]string{"id", "extra"}, cols, []ColumnMapping{
		{CSVHeader: "id", Column: "id"},
		{CSVHeader: "extra", Column: ""},
	}, true, 2)
	if err != nil || len(m) != 1 || m[0].column != "id" {
		t.Fatalf("explicit mapping = %+v, %v", m, err)
	}

	// 重复目标列。
	if _, err := buildMappings([]string{"id", "name"}, cols, []ColumnMapping{
		{CSVHeader: "id", Column: "id"},
		{CSVHeader: "name", Column: "id"},
	}, true, 2); err == nil {
		t.Fatal("want duplicate mapping error")
	}

	// 无表头：按位置映射。
	m, err = buildMappings([]string{"列1", "列2"}, cols, nil, false, 2)
	if err != nil || len(m) != 2 || m[0].column != "id" || m[1].column != "name" {
		t.Fatalf("positional mapping = %+v, %v", m, err)
	}
	if _, err := buildMappings([]string{"列1", "列2", "列3"}, cols, nil, false, 3); err == nil {
		t.Fatal("want too-many-columns error")
	}
}

func TestMapRecord(t *testing.T) {
	m := []mapping{{index: 0, column: "a"}, {index: 1, column: "b"}, {index: 2, column: "c"}}
	vals, err := mapRecord([]string{"", `\N`, "x"}, m, ImportOptions{EmptyAsNull: true})
	if err != nil {
		t.Fatal(err)
	}
	if vals[0] != nil || vals[1] != nil || vals[2] != "x" {
		t.Fatalf("null mapping = %#v", vals)
	}
	vals, err = mapRecord([]string{"", "b", "c"}, m, ImportOptions{EmptyAsNull: false})
	if err != nil {
		t.Fatal(err)
	}
	if vals[0] != "" {
		t.Fatalf("empty string should be kept, got %#v", vals[0])
	}
	if _, err := mapRecord([]string{"a"}, m, ImportOptions{}); err == nil {
		t.Fatal("want missing column error")
	}
}

func TestBuildInsert(t *testing.T) {
	target := driver.TableRef{Schema: "s", Table: "t"}
	m := []mapping{
		{index: 0, column: "id", typ: "integer"},
		{index: 1, column: `we"ird`, typ: "text"},
	}
	sql, args := buildInsert(target, m, [][]any{
		{1, "a"},
		{2, nil},
	})
	wantSQL := `INSERT INTO "s"."t" ("id", "we""ird") VALUES ($1::integer, $2::text), ($3::integer, $4::text)`
	if sql != wantSQL {
		t.Fatalf("sql = %q, want %q", sql, wantSQL)
	}
	if len(args) != 4 || args[0] != 1 || args[1] != "a" || args[3] != nil {
		t.Fatalf("args = %#v", args)
	}
}
