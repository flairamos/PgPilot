package app

import (
	"bufio"
	"context"
	"os"
	"strings"
	"time"

	"github.com/pgpilot/pgpilot/internal/export"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// ExportService SQL 文件导出/导入服务（F-R04/R05/R08）。
type ExportService struct {
	a *App
}

// NewExportService 创建服务。
func NewExportService(a *App) *ExportService { return &ExportService{a: a} }

// ExportObject 可选择的导出对象（表/分区表/视图/物化视图）。
type ExportObject struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Type   string `json:"type"` // table / partitioned_table / view / materialized_view
}

// ExportRequest 导出请求。
type ExportRequest struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
	// Schema/Table 单表导出时可用（兼容旧调用）。
	Schema string `json:"schema,omitempty"`
	Table  string `json:"table,omitempty"`
	// Objects 多对象导出；支持表和视图。
	Objects []ExportObject `json:"objects,omitempty"`
	// WholeDatabase 导出整个数据库（schema、类型、序列、表数据、视图、函数、触发器等）。
	WholeDatabase bool `json:"wholeDatabase,omitempty"`
	// SQL 查询导出时提供（与 Table/Objects 二选一）。
	SQL         string         `json:"sql,omitempty"`
	TargetTable string         `json:"targetTable,omitempty"` // INSERT 目标表名（查询导出时）
	FilePath    string         `json:"filePath"`
	Options     export.Options `json:"options"`
}

// ListExportObjects 返回当前数据库中可导出的表/视图，用于导出选择器。
func (s *ExportService) ListExportObjects(connID, database string) ([]ExportObject, error) {
	mc, ok := s.a.SessMgr.GetConnection(connKeyOf(connID, database))
	if !ok {
		return nil, errConnNotOpen(connID, database)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := mc.Conn.Query(ctx, `
		SELECT n.nspname, c.relname,
		       CASE c.relkind
		           WHEN 'p' THEN 'partitioned_table'
		           WHEN 'v' THEN 'view'
		           WHEN 'm' THEN 'materialized_view'
		           ELSE 'table' END
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r','p','v','m')
		  AND NOT c.relispartition
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e'
		  )
		ORDER BY n.nspname, c.relname`, nil, 50000)
	if err != nil {
		return nil, err
	}
	out := make([]ExportObject, 0, len(res.Rows))
	for _, row := range res.Rows {
		if len(row) < 3 || row[0] == nil || row[1] == nil || row[2] == nil {
			continue
		}
		out = append(out, ExportObject{Schema: *row[0], Name: *row[1], Type: *row[2]})
	}
	return out, nil
}

// Export 执行导出（后端流式生成；进度经事件推送）。
func (s *ExportService) Export(req ExportRequest) (int64, error) {
	mc, ok := s.a.SessMgr.GetConnection(connKeyOf(req.ConnID, req.Database))
	if !ok {
		return 0, errConnNotOpen(req.ConnID, req.Database)
	}
	progress := func(phase string, current, total int64, done bool, err error) {
		s.a.emit("export:progress", ExportProgressEvent{
			Phase: phase, Current: current, Total: total, Done: done,
			Error: errMsgOf(err), ConnID: req.ConnID, Database: req.Database,
		})
	}
	switch {
	case req.WholeDatabase:
		if err := export.ExportDatabase(s.ctx(3600), mc.Conn, req.FilePath, req.Options, progress); err != nil {
			return 0, err
		}
	case len(req.Objects) > 0:
		objs := make([]export.DumpObject, 0, len(req.Objects))
		for _, o := range req.Objects {
			if o.Schema != "" && o.Name != "" {
				objs = append(objs, export.DumpObject{Schema: o.Schema, Name: o.Name, Type: o.Type})
			}
		}
		if err := export.ExportObjects(s.ctx(3600), mc.Conn, objs, req.FilePath, req.Options, progress); err != nil {
			return 0, err
		}
	case req.Table != "":
		if err := export.ExportTable(s.ctx(1800), mc.Conn, req.Schema, req.Table, req.FilePath, req.Options, progress); err != nil {
			return 0, err
		}
	default:
		target := req.TargetTable
		if target == "" {
			target = "exported_table"
		}
		// 查询导出：目标表名引用。
		if !strings.Contains(target, ".") {
			target = quoteIdentSQL(target)
		} else {
			parts := strings.SplitN(target, ".", 2)
			target = quoteIdentSQL(parts[0]) + "." + quoteIdentSQL(parts[1])
		}
		if err := export.ExportQuery(s.ctx(1800), mc.Conn, req.SQL, target, req.FilePath, req.Options, progress); err != nil {
			return 0, err
		}
	}
	// 返回导出行数（从最后一次进度事件取值不可靠，重新由调用端读取事件；
	// 简化：返回 0 表示成功，行数经事件传递）。
	return 0, nil
}

// ImportRequest 导入请求（F-R05）。
type ImportRequest struct {
	ConnID   string            `json:"connId"`
	Database string            `json:"database"`
	FilePath string            `json:"filePath"`
	Mode     export.ImportMode `json:"mode"` // single | per
	Preview  bool              `json:"preview"`
}

// ImportPreview 导入预览：语句总数估计 + 前几条语句。
type ImportPreview struct {
	Statements int64    `json:"statements"`
	Samples    []string `json:"samples"`
}

// PreviewImport 解析 SQL 文件，统计语句数并预览前几条。
// 流式扫描，不整载内存。
func (s *ExportService) PreviewImport(filePath string) (*ImportPreview, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256*1024)

	p := &ImportPreview{Samples: []string{}}
	var buf []byte
	chunk := make([]byte, 256*1024)
	// 流式统计：完整语句计数；尾部未完语句在 EOF 时计入。
	for {
		n, rerr := r.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
		}
		eof := rerr != nil
		if rerr != nil && rerr.Error() != "EOF" {
			return nil, rerr
		}
		stmts := sqlsplit.SplitStatements(string(buf))
		if len(stmts) == 0 {
			if eof {
				break
			}
			buf = nil
			continue
		}
		consumed := 0
		for i, st := range stmts {
			isLast := i == len(stmts)-1
			if !eof && isLast && !st.Semicoloned {
				break
			}
			p.Statements++
			if len(p.Samples) < 5 {
				p.Samples = append(p.Samples, firstLine(st.Text, 300))
			}
			consumed = st.End + 1
		}
		if consumed > 0 {
			if consumed >= len(buf) {
				buf = nil
			} else {
				buf = append([]byte(nil), buf[consumed:]...)
			}
		} else if eof {
			break
		}
		if eof {
			break
		}
	}
	return p, nil
}

// Import 执行导入，返回结果报告。
func (s *ExportService) Import(req ImportRequest) (*export.ImportReport, error) {
	mc, ok := s.a.SessMgr.GetConnection(connKeyOf(req.ConnID, req.Database))
	if !ok {
		return nil, errConnNotOpen(req.ConnID, req.Database)
	}
	f, err := os.Open(req.FilePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256*1024)

	progress := func(phase string, current, total int64, done bool, perr error) {
		s.a.emit("import:progress", ExportProgressEvent{
			Phase: phase, Current: current, Total: total, Done: done,
			Error: errMsgOf(perr), ConnID: req.ConnID, Database: req.Database,
		})
	}
	return export.ImportFile(s.ctx(1800), mc.Conn, r, req.Mode, progress)
}

// ExportProgressEvent 导出/导入进度事件。
type ExportProgressEvent struct {
	// Format 传输格式：sql / csv（旧客户端可忽略）。
	Format   string `json:"format,omitempty"`
	Phase    string `json:"phase"`
	Current  int64  `json:"current"`
	Total    int64  `json:"total"`
	Done     bool   `json:"done"`
	Error    string `json:"error,omitempty"`
	ConnID   string `json:"connId"`
	Database string `json:"database"`
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

func errMsgOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
