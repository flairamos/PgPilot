// Package csvio 提供 CSV 文件的流式导入/导出。
//
// 设计约束：
//   - 导出使用服务器端游标分块读取，内存占用与表大小无关。
//   - 导入逐块读取文件、批量 INSERT，不整文件载入内存。
//   - 所有值经参数化占位符写入；标识符统一引用。
//   - 编码自动探测（UTF-8/GBK），分隔符自动探测；均可显式覆盖。
package csvio

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/pgpilot/pgpilot/internal/driver"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// Progress 导出/导入进度回调。total < 0 表示未知总量。
type Progress func(phase string, current, total int64, done bool, err error)

// ExportOptions CSV 导出选项。
type ExportOptions struct {
	Delimiter   string `json:"delimiter"` // 默认 ","
	Header      bool   `json:"header"`
	BOM         bool   `json:"bom"`         // UTF-8 BOM，便于 Excel 正确识别中文
	NullText    string `json:"nullText"`    // NULL 的表示，默认空串
	FormulaSafe bool   `json:"formulaSafe"` // 以 = + - @ 开头的文本前加 '，防 Excel 公式注入
}

// ImportMode 导入模式。
type ImportMode string

const (
	// ModeSingle 单事务：任一错误整体回滚。
	ModeSingle ImportMode = "single"
	// ModeBatch 按批提交：失败批回滚后逐行重试，尽量保留有效行。
	ModeBatch ImportMode = "batch"
)

// ColumnMapping CSV 列到目标表列的映射。Column 为空表示忽略该列。
type ColumnMapping struct {
	CSVHeader string `json:"csvHeader,omitempty"`
	CSVIndex  int    `json:"csvIndex"`
	Column    string `json:"column"`
}

// ImportOptions CSV 导入选项。
type ImportOptions struct {
	Delimiter   string          `json:"delimiter"` // 空 = 自动
	Header      bool            `json:"header"`
	Encoding    string          `json:"encoding"` // auto/utf-8/gbk
	EmptyAsNull bool            `json:"emptyAsNull"`
	BatchSize   int             `json:"batchSize"`
	Mode        ImportMode      `json:"mode"`
	Columns     []ColumnMapping `json:"columns,omitempty"`
	LazyQuotes  bool            `json:"lazyQuotes"`
}

// FilePreview CSV 预览结果。
type FilePreview struct {
	Encoding  string              `json:"encoding"`
	Delimiter string              `json:"delimiter"`
	Headers   []string            `json:"headers"`
	Samples   [][]string          `json:"samples"`
	RowsRead  int                 `json:"rowsRead"`
	SizeBytes int64               `json:"sizeBytes"`
	Columns   []driver.ColumnInfo `json:"columns"` // 目标表列
}

// RowError 单行导入错误。
type RowError struct {
	Row     int64  `json:"row"` // 数据行号（1 基，不含表头）
	Line    int64  `json:"line,omitempty"`
	Column  string `json:"column,omitempty"`
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}

// ImportReport 导入结果。
type ImportReport struct {
	Total      int64      `json:"total"`
	Success    int64      `json:"success"`
	Failed     int64      `json:"failed"`
	DurationMs int64      `json:"durationMs"`
	HasError   bool       `json:"hasError"`
	Errors     []RowError `json:"errors,omitempty"`
}

const (
	exportFetchRows = 10000
	previewRows     = 20
	maxReportErrors = 20
	utf8BOM         = "\xEF\xBB\xBF"
)

func (o *ExportOptions) normalize() error {
	if o.Delimiter == "" {
		o.Delimiter = ","
	}
	_, err := delimiterRune(o.Delimiter)
	return err
}

func (o *ImportOptions) normalize() error {
	if o.Encoding == "" {
		o.Encoding = "auto"
	}
	switch o.Encoding {
	case "auto", "utf-8", "utf8", "gbk":
	default:
		return fmt.Errorf("不支持的编码: %s", o.Encoding)
	}
	if o.Mode == "" {
		o.Mode = ModeSingle
	}
	if o.Mode != ModeSingle && o.Mode != ModeBatch {
		return fmt.Errorf("不支持的导入模式: %s", o.Mode)
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 500
	}
	if o.BatchSize > 10000 {
		o.BatchSize = 10000
	}
	return nil
}

func delimiterRune(s string) (rune, error) {
	switch s {
	case `\t`, "tab", "TAB":
		return '\t', nil
	case `\n`:
		return 0, errors.New("换行不能作为分隔符")
	}
	r := []rune(s)
	if len(r) != 1 {
		return 0, fmt.Errorf("分隔符必须是单个字符: %q", s)
	}
	switch r[0] {
	case '"', '\r', '\n', 0:
		return 0, fmt.Errorf("非法分隔符: %q", s)
	}
	return r[0], nil
}

func delimiterName(r rune) string {
	switch r {
	case '\t':
		return "\\t"
	default:
		return string(r)
	}
}

// detectDelimiter 在首行（引号外）统计候选分隔符，取出现最多者。
func detectDelimiter(sample string) string {
	if i := strings.IndexByte(sample, '\n'); i >= 0 {
		sample = sample[:i]
	}
	sample = strings.TrimSuffix(sample, "\r")
	counts := map[rune]int{',': 0, ';': 0, '\t': 0, '|': 0}
	inQuote := false
	for i := 0; i < len(sample); i++ {
		c := rune(sample[i])
		if c == '"' {
			if inQuote && i+1 < len(sample) && sample[i+1] == '"' {
				i++
				continue
			}
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		if _, ok := counts[c]; ok {
			counts[c]++
		}
	}
	best := ','
	bestN := counts[',']
	for _, c := range []rune{';', '\t', '|'} {
		if counts[c] > bestN {
			best, bestN = c, counts[c]
		}
	}
	return delimiterName(best)
}

// readSample 读取文件前 256KB（用于编码/分隔符探测）。
func readSample(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 256*1024)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	return buf[:n], nil
}

// sniffFile 返回编码、分隔符与是否带 BOM。
func sniffFile(path, forcedEnc, forcedDelim string) (enc, delim string, bom bool, err error) {
	raw, err := readSample(path)
	if err != nil {
		return "", "", false, err
	}
	if bytes.HasPrefix(raw, []byte(utf8BOM)) {
		bom = true
		raw = raw[len(utf8BOM):]
	}
	switch forcedEnc {
	case "gbk":
		enc = "gbk"
	case "utf-8", "utf8":
		enc = "utf-8"
	default:
		if utf8.Valid(raw) {
			enc = "utf-8"
		} else {
			enc = "gbk"
		}
	}
	text := string(raw)
	if enc == "gbk" {
		if decoded, derr := simplifiedchinese.GBK.NewDecoder().Bytes(raw); derr == nil {
			text = string(decoded)
		}
	}
	delim = forcedDelim
	if delim == "" {
		delim = detectDelimiter(text)
	}
	if _, derr := delimiterRune(delim); derr != nil {
		return "", "", false, derr
	}
	return enc, delim, bom, nil
}

type readCloser struct {
	io.Reader
	c io.Closer
}

func (r *readCloser) Close() error { return r.c.Close() }

// openDecoded 打开文件并按编码解码（自动跳过 UTF-8 BOM）。
func openDecoded(path, enc string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(f, 256*1024)
	if b, _ := br.Peek(len(utf8BOM)); string(b) == utf8BOM {
		_, _ = br.Discard(len(utf8BOM))
	}
	if enc == "gbk" {
		return &readCloser{Reader: transform.NewReader(br, simplifiedchinese.GBK.NewDecoder()), c: f}, nil
	}
	return &readCloser{Reader: br, c: f}, nil
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func quoteTable(t driver.TableRef) string {
	return quoteIdent(t.Schema) + "." + quoteIdent(t.Table)
}

func csvValue(v *string, opt ExportOptions) string {
	if v == nil {
		return opt.NullText
	}
	s := *v
	if opt.FormulaSafe && s != "" {
		switch s[0] {
		case '=', '+', '-', '@', '\t', '\r':
			return "'" + s
		}
	}
	return s
}

// writeRows 写入一批行（含表头，若尚未写）。返回写入行数。
func writeRows(w *csv.Writer, cols []driver.ColumnDesc, rows [][]*string, header bool, wroteHeader *bool, opt ExportOptions) (int, error) {
	if header && !*wroteHeader {
		names := make([]string, len(cols))
		for i, c := range cols {
			names[i] = c.Name
		}
		if err := w.Write(names); err != nil {
			return 0, err
		}
		*wroteHeader = true
	}
	rec := make([]string, 0, len(cols))
	for _, row := range rows {
		rec = rec[:0]
		for _, cell := range row {
			rec = append(rec, csvValue(cell, opt))
		}
		if err := w.Write(rec); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}
