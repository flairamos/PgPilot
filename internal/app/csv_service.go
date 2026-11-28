package app

import (
	"context"
	"time"

	"github.com/pgpilot/pgpilot/internal/csvio"
	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/session"
)

// CSVService CSV 导入导出服务（F-R04/R05 的 CSV 扩展）。
type CSVService struct {
	a *App
}

// NewCSVService 创建服务。
func NewCSVService(a *App) *CSVService { return &CSVService{a: a} }

// CSVExportRequest CSV 导出请求。Table 非空时按表/筛选导出；否则导出 SQL 查询结果。
type CSVExportRequest struct {
	ConnID   string              `json:"connId"`
	Database string              `json:"database"`
	Schema   string              `json:"schema,omitempty"`
	Table    string              `json:"table,omitempty"`
	SQL      string              `json:"sql,omitempty"`
	Filters  []GridFilter        `json:"filters,omitempty"`
	Where    string              `json:"where,omitempty"`
	OrderBy  string              `json:"orderBy,omitempty"`
	FilePath string              `json:"filePath"`
	Options  csvio.ExportOptions `json:"options"`
}

// CSVExportResult 导出结果。
type CSVExportResult struct {
	Rows int64 `json:"rows"`
}

// ExportCSV 流式导出 CSV；进度经 export:progress 事件推送（format=csv）。
func (s *CSVService) ExportCSV(req CSVExportRequest) (*CSVExportResult, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: req.ConnID, Database: req.Database})
	if !ok {
		return nil, errConnNotOpen(req.ConnID, req.Database)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	query := req.SQL
	var args []any
	if req.Table != "" {
		if req.Schema == "" {
			req.Schema = "public"
		}
		meta := mc.Conn.Meta()
		cols, err := meta.Columns(ctx, req.Schema, req.Table)
		if err != nil {
			return nil, err
		}
		typeMap := map[string]string{}
		for _, c := range cols {
			typeMap[c.Name] = c.DataType
		}
		whereSQL, wargs := buildWhere(BrowseRequest{Filters: req.Filters, Where: req.Where}, typeMap)
		order := ""
		if req.OrderBy != "" {
			orderSQL, err := sanitizeOrderBy(req.OrderBy, typeMap)
			if err != nil {
				return nil, err
			}
			order = " ORDER BY " + orderSQL
		}
		query = "SELECT * FROM " + quoteIdentSQL(req.Schema) + "." + quoteIdentSQL(req.Table) +
			whereClause(whereSQL) + order
		args = wargs
	}
	if query == "" {
		return nil, &driver.ErrorInfo{Message: "未指定导出表或查询", Kind: "syntax"}
	}

	progress := func(phase string, current, total int64, done bool, err error) {
		s.a.emit("export:progress", ExportProgressEvent{
			Format: "csv", Phase: phase, Current: current, Total: total, Done: done,
			Error: errMsgOf(err), ConnID: req.ConnID, Database: req.Database,
		})
	}
	n, err := csvio.ExportQuery(ctx, mc.Conn, query, args, req.FilePath, req.Options, progress)
	if err != nil {
		return nil, err
	}
	return &CSVExportResult{Rows: n}, nil
}

// CSVPreviewRequest CSV 预览请求。
type CSVPreviewRequest struct {
	ConnID     string `json:"connId"`
	Database   string `json:"database"`
	Schema     string `json:"schema"`
	Table      string `json:"table"`
	FilePath   string `json:"filePath"`
	Header     bool   `json:"header"`
	Encoding   string `json:"encoding,omitempty"`
	Delimiter  string `json:"delimiter,omitempty"`
	LazyQuotes bool   `json:"lazyQuotes,omitempty"`
}

// PreviewCSV 返回编码/分隔符/表头/样本与目标表列，供映射界面使用。
func (s *CSVService) PreviewCSV(req CSVPreviewRequest) (*csvio.FilePreview, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: req.ConnID, Database: req.Database})
	if !ok {
		return nil, errConnNotOpen(req.ConnID, req.Database)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if req.Schema == "" {
		req.Schema = "public"
	}
	return csvio.Preview(ctx, mc.Conn, req.FilePath,
		driver.TableRef{Schema: req.Schema, Table: req.Table},
		req.Header, req.Encoding, req.Delimiter, req.LazyQuotes)
}

// CSVImportRequest CSV 导入请求。
type CSVImportRequest struct {
	ConnID   string              `json:"connId"`
	Database string              `json:"database"`
	Schema   string              `json:"schema"`
	Table    string              `json:"table"`
	FilePath string              `json:"filePath"`
	Options  csvio.ImportOptions `json:"options"`
}

// ImportCSV 流式导入 CSV；进度经 import:progress 事件推送（format=csv）。
func (s *CSVService) ImportCSV(req CSVImportRequest) (*csvio.ImportReport, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: req.ConnID, Database: req.Database})
	if !ok {
		return nil, errConnNotOpen(req.ConnID, req.Database)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	if req.Schema == "" {
		req.Schema = "public"
	}
	progress := func(phase string, current, total int64, done bool, err error) {
		s.a.emit("import:progress", ExportProgressEvent{
			Format: "csv", Phase: phase, Current: current, Total: total, Done: done,
			Error: errMsgOf(err), ConnID: req.ConnID, Database: req.Database,
		})
	}
	return csvio.Import(ctx, mc.Conn, req.FilePath,
		driver.TableRef{Schema: req.Schema, Table: req.Table}, req.Options, progress)
}
