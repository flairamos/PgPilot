package app

import (
	"bufio"
	"os"
	"strings"

	"github.com/pgpilot/pgpilot/internal/export"
	"github.com/pgpilot/pgpilot/internal/sqlsplit"
)

// ExportService SQL 文件导出/导入服务（F-R04/R05/R08）。
type ExportService struct {
	a *App
}

// NewExportService 创建服务。
func NewExportService(a *App) *ExportService { return &ExportService{a: a} }

// ExportRequest 导出请求。
type ExportRequest struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
	// Schema/Table 整表导出时必填。
	Schema string `json:"schema,omitempty"`
	Table  string `json:"table,omitempty"`
	// SQL 查询导出时提供（与 Table 二选一）。
	SQL         string         `json:"sql,omitempty"`
	TargetTable string         `json:"targetTable,omitempty"` // INSERT 目标表名（查询导出时）
	FilePath    string         `json:"filePath"`
	Options     export.Options `json:"options"`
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
	if req.Table != "" {
		if err := export.ExportTable(s.ctx(1800), mc.Conn, req.Schema, req.Table, req.FilePath, req.Options, progress); err != nil {
			return 0, err
		}
	} else {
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
