package csvio

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
)

type mapping struct {
	index  int
	column string
	typ    string
}

// Preview 读取文件头部，探测编码/分隔符并返回样本与目标表列。
func Preview(
	ctx context.Context,
	conn driver.Connection,
	filePath string,
	target driver.TableRef,
	header bool,
	encoding, delimiter string,
	lazyQuotes bool,
) (*FilePreview, error) {
	enc, delim, _, err := sniffFile(filePath, encoding, delimiter)
	if err != nil {
		return nil, err
	}
	r, err := openDecoded(filePath, enc)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	dr, err := delimiterRune(delim)
	if err != nil {
		return nil, err
	}
	cr := csv.NewReader(r)
	cr.Comma = dr
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = lazyQuotes

	out := &FilePreview{Encoding: enc, Delimiter: delim}
	if st, err := os.Stat(filePath); err == nil {
		out.SizeBytes = st.Size()
	}
	var headers []string
	for out.RowsRead < previewRows {
		rec, rerr := cr.Read()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("CSV 解析失败: %w", rerr)
		}
		if headers == nil && header {
			headers = rec
			out.Headers = rec
			continue
		}
		if headers == nil {
			headers = make([]string, len(rec))
			for i := range rec {
				headers[i] = fmt.Sprintf("列%d", i+1)
			}
			out.Headers = headers
		}
		out.Samples = append(out.Samples, rec)
		out.RowsRead++
	}
	if out.Headers == nil {
		out.Headers = []string{}
	}
	cols, err := conn.Meta().Columns(ctx, target.Schema, target.Table)
	if err != nil {
		return nil, err
	}
	out.Columns = cols
	return out, nil
}

// Import 将 CSV 文件流式导入目标表。
func Import(
	ctx context.Context,
	conn driver.Connection,
	filePath string,
	target driver.TableRef,
	opt ImportOptions,
	progress Progress,
) (*ImportReport, error) {
	if err := opt.normalize(); err != nil {
		return nil, err
	}
	enc, delim, _, err := sniffFile(filePath, opt.Encoding, opt.Delimiter)
	if err != nil {
		return nil, err
	}
	r, err := openDecoded(filePath, enc)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	dr, err := delimiterRune(delim)
	if err != nil {
		return nil, err
	}
	cr := csv.NewReader(r)
	cr.Comma = dr
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = opt.LazyQuotes

	cols, err := conn.Meta().Columns(ctx, target.Schema, target.Table)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("目标表 %s.%s 不存在或没有列", target.Schema, target.Table)
	}

	var headers []string
	var pending []string
	width := -1
	if opt.Header {
		headers, err = cr.Read()
		if err != nil {
			if err == io.EOF {
				return &ImportReport{}, nil
			}
			return nil, fmt.Errorf("读取表头失败: %w", err)
		}
		width = len(headers)
	} else {
		// 无表头：先读一行确定列数，并作为首条数据。
		first, rerr := cr.Read()
		if rerr == io.EOF {
			return &ImportReport{}, nil
		}
		if rerr != nil {
			return nil, fmt.Errorf("读取首行失败: %w", rerr)
		}
		pending = first
		width = len(first)
		headers = make([]string, width)
		for i := range headers {
			headers[i] = fmt.Sprintf("列%d", i+1)
		}
	}

	mappings, err := buildMappings(headers, cols, opt.Columns, opt.Header, width)
	if err != nil {
		return nil, err
	}
	if len(mappings) == 0 {
		return nil, fmt.Errorf("没有可导入的列映射")
	}

	report := &ImportReport{}
	start := time.Now()
	sess, err := conn.Session(ctx)
	if err != nil {
		return nil, err
	}
	defer sess.Close()

	txOpen := false
	rollback := func() {
		if !txOpen {
			return
		}
		_, _ = sess.Exec(context.Background(), "ROLLBACK", 1, nil)
		txOpen = false
	}
	defer rollback()

	if opt.Mode == ModeSingle {
		if err := execSimple(ctx, sess, "BEGIN"); err != nil {
			return nil, err
		}
		txOpen = true
		if err := execSimple(ctx, sess, "SET LOCAL lock_timeout = '5s'"); err != nil {
			rollback()
			return nil, err
		}
	}

	next := func() ([]string, error) {
		if pending != nil {
			rec := pending
			pending = nil
			return rec, nil
		}
		return cr.Read()
	}

	var batch [][]any
	var batchStart int64
	rowNum := int64(0)

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		rows := batch
		firstRow := batchStart
		batch = nil
		batchStart = 0

		if opt.Mode == ModeSingle {
			if err := insertRows(ctx, sess, target, mappings, rows); err != nil {
				rollback()
				report.Failed += int64(len(rows))
				report.addError(firstRow, "", err)
				return err
			}
			report.Success += int64(len(rows))
			return nil
		}

		// 批模式：每批一个事务；失败则回滚后逐行重试，尽量保留有效行。
		if err := execSimple(ctx, sess, "BEGIN"); err != nil {
			return err
		}
		txOpen = true
		if err := insertRows(ctx, sess, target, mappings, rows); err == nil {
			if cerr := execSimple(ctx, sess, "COMMIT"); cerr != nil {
				return cerr
			}
			txOpen = false
			report.Success += int64(len(rows))
			return nil
		}
		// 整批失败：回滚并逐行重试。
		rollback()
		for i, vals := range rows {
			row := firstRow + int64(i)
			if err := execSimple(ctx, sess, "BEGIN"); err != nil {
				return err
			}
			txOpen = true
			if err := insertRows(ctx, sess, target, mappings, [][]any{vals}); err != nil {
				rollback()
				report.Failed++
				report.addError(row, "", err)
				continue
			}
			if err := execSimple(ctx, sess, "COMMIT"); err != nil {
				return err
			}
			txOpen = false
			report.Success++
		}
		return nil
	}

	for {
		rec, rerr := next()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			report.addError(rowNum+1, "", fmt.Errorf("CSV 解析失败: %w", rerr))
			report.Failed++
			report.HasError = true
			break
		}
		rowNum++
		report.Total++
		vals, verr := mapRecord(rec, mappings, opt)
		if verr != nil {
			report.Failed++
			report.addError(rowNum, "", verr)
			report.HasError = true
			if opt.Mode == ModeSingle {
				rollback()
				report.DurationMs = time.Since(start).Milliseconds()
				return report, nil
			}
			continue
		}
		if len(batch) == 0 {
			batchStart = rowNum
		}
		batch = append(batch, vals)
		if len(batch) >= opt.BatchSize {
			if err := flush(); err != nil && opt.Mode == ModeSingle {
				report.DurationMs = time.Since(start).Milliseconds()
				return report, nil
			}
		}
		if progress != nil && report.Total%200 == 0 {
			progress("csv-import", report.Total, -1, false, nil)
		}
		if err := ctx.Err(); err != nil {
			rollback()
			report.DurationMs = time.Since(start).Milliseconds()
			return report, err
		}
	}
	if err := flush(); err != nil && opt.Mode == ModeSingle {
		report.DurationMs = time.Since(start).Milliseconds()
		return report, nil
	}

	if opt.Mode == ModeSingle {
		if report.HasError {
			rollback()
		} else {
			if err := execSimple(ctx, sess, "COMMIT"); err != nil {
				return report, err
			}
			txOpen = false
		}
	}
	report.DurationMs = time.Since(start).Milliseconds()
	if progress != nil {
		progress("csv-import", report.Total, report.Total, true, nil)
	}
	return report, nil
}

func (r *ImportReport) addError(row int64, column string, err error) {
	r.HasError = true
	if len(r.Errors) >= maxReportErrors {
		return
	}
	item := RowError{Row: row, Column: column, Message: err.Error()}
	var info *driver.ErrorInfo
	if errors.As(err, &info) {
		item.Message = info.Message
		item.Code = info.Code
	}
	r.Errors = append(r.Errors, item)
}

func mapRecord(rec []string, mappings []mapping, opt ImportOptions) ([]any, error) {
	vals := make([]any, len(mappings))
	for i, m := range mappings {
		if m.index < 0 || m.index >= len(rec) {
			return nil, fmt.Errorf("第 %d 列缺失（文件行只有 %d 列）", m.index+1, len(rec))
		}
		raw := rec[m.index]
		if raw == `\N` || (raw == "" && opt.EmptyAsNull) {
			vals[i] = nil
			continue
		}
		vals[i] = raw
	}
	return vals, nil
}

// buildInsert 生成批量参数化 INSERT（纯函数，便于测试）。
func buildInsert(target driver.TableRef, mappings []mapping, rows [][]any) (string, []any) {
	names := make([]string, len(mappings))
	casts := make([]string, len(mappings))
	for i, m := range mappings {
		names[i] = quoteIdent(m.column)
		casts[i] = m.typ
	}
	var args []any
	tuples := make([]string, 0, len(rows))
	for _, row := range rows {
		ph := make([]string, len(mappings))
		for i := range mappings {
			if casts[i] == "" {
				ph[i] = fmt.Sprintf("$%d", len(args)+1)
			} else {
				ph[i] = fmt.Sprintf("$%d::%s", len(args)+1, casts[i])
			}
			args = append(args, row[i])
		}
		tuples = append(tuples, "("+strings.Join(ph, ", ")+")")
	}
	sql := "INSERT INTO " + quoteTable(target) + " (" + strings.Join(names, ", ") + ") VALUES " + strings.Join(tuples, ", ")
	return sql, args
}

func insertRows(ctx context.Context, sess driver.Session, target driver.TableRef, mappings []mapping, rows [][]any) error {
	sql, args := buildInsert(target, mappings, rows)
	_, err := sess.ExecArgs(ctx, sql, args)
	return err
}

func buildMappings(headers []string, cols []driver.ColumnInfo, explicit []ColumnMapping, hasHeader bool, width int) ([]mapping, error) {
	byName := make(map[string]driver.ColumnInfo, len(cols))
	for _, c := range cols {
		byName[strings.ToLower(c.Name)] = c
	}
	out := make([]mapping, 0, len(headers))
	used := map[string]bool{}

	add := func(idx int, colName string) error {
		col, ok := byName[strings.ToLower(colName)]
		if !ok {
			return fmt.Errorf("目标表没有列 %q", colName)
		}
		key := strings.ToLower(col.Name)
		if used[key] {
			return fmt.Errorf("目标列 %q 被重复映射", col.Name)
		}
		used[key] = true
		out = append(out, mapping{index: idx, column: col.Name, typ: col.DataType})
		return nil
	}

	if len(explicit) > 0 {
		for _, m := range explicit {
			if m.Column == "" {
				continue
			}
			idx := m.CSVIndex
			if hasHeader {
				idx = -1
				for i, h := range headers {
					if strings.EqualFold(strings.TrimSpace(h), strings.TrimSpace(m.CSVHeader)) {
						idx = i
						break
					}
				}
				if idx < 0 {
					return nil, fmt.Errorf("CSV 表头不存在: %q", m.CSVHeader)
				}
			}
			if idx < 0 || (width >= 0 && idx >= width) {
				return nil, fmt.Errorf("CSV 列序号越界: %d", idx)
			}
			if err := add(idx, m.Column); err != nil {
				return nil, err
			}
		}
		return out, nil
	}

	if hasHeader {
		for i, h := range headers {
			name := strings.TrimSpace(h)
			if _, ok := byName[strings.ToLower(name)]; !ok {
				return nil, fmt.Errorf("CSV 列 %q 在目标表中不存在，请在映射中忽略或选择目标列", name)
			}
			if err := add(i, name); err != nil {
				return nil, err
			}
		}
		return out, nil
	}

	// 无表头：按位置映射到目标表前 N 列。
	if width > len(cols) {
		return nil, fmt.Errorf("CSV 有 %d 列，多于目标表 %d 列，请提供列映射", width, len(cols))
	}
	for i := 0; i < width; i++ {
		out = append(out, mapping{index: i, column: cols[i].Name, typ: cols[i].DataType})
	}
	return out, nil
}
