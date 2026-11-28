package app

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/session"
)

// SchemaService 表结构浏览/设计服务（M9）。
type SchemaService struct {
	a *App
}

// NewSchemaService 创建服务。
func NewSchemaService(a *App) *SchemaService { return &SchemaService{a: a} }

// SchemaChangedEvent 结构变更事件（前端刷新对象树/补全）。
type SchemaChangedEvent struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
}

func (s *SchemaService) connection(connID, database string) (driver.Connection, error) {
	if database == "" {
		return nil, fmt.Errorf("缺少数据库名")
	}
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: connID, Database: database})
	if !ok {
		return nil, fmt.Errorf("连接未打开: %s/%s", connID, database)
	}
	return mc.Conn, nil
}

// Structure 读取表结构。
func (s *SchemaService) Structure(connID, database, schema, table string) (*driver.TableStructure, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Schema().Structure(ctx, schema, table)
}

// PreviewTableChanges 预览 DDL（不执行）。
func (s *SchemaService) PreviewTableChanges(connID, database string, req driver.TableChangeRequest) (*driver.TableChangePreview, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Schema().PreviewChanges(ctx, req)
}

// ApplyTableChanges 在单事务中执行 DDL。
func (s *SchemaService) ApplyTableChanges(connID, database string, req driver.TableChangeRequest) (*driver.TableChangeReport, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	report, err := c.Schema().ApplyChanges(ctx, req)
	if err != nil {
		return nil, err
	}
	if report.Error == nil {
		s.a.emit("pgpilot:schema-changed", SchemaChangedEvent{
			ConnID: connID, Database: database,
			Schema: req.Schema, Table: req.Table,
		})
	}
	return report, nil
}

// DatabaseProperties 返回数据库属性。
func (s *SchemaService) DatabaseProperties(connID, database string) (*driver.DatabaseProperties, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := c.Query(ctx, `
		SELECT d.datname,
		       pg_get_userbyid(d.datdba),
		       pg_encoding_to_char(d.encoding),
		       d.datcollate,
		       d.datctype,
		       d.datconnlimit::text,
		       pg_size_pretty(pg_database_size(d.datname)),
		       COALESCE(shobj_description(d.oid, 'pg_database'), '')
		FROM pg_database d
		WHERE d.datname = $1`, []any{database}, 1)
	if err != nil {
		return nil, err
	}
	if len(res.Rows) == 0 || len(res.Rows[0]) < 8 {
		return nil, fmt.Errorf("数据库不存在: %s", database)
	}
	row := res.Rows[0]
	limit, _ := strconv.Atoi(deref(row[5]))
	return &driver.DatabaseProperties{
		Name:      deref(row[0]),
		Owner:     deref(row[1]),
		Encoding:  deref(row[2]),
		Collate:   deref(row[3]),
		CType:     deref(row[4]),
		ConnLimit: limit,
		Size:      deref(row[6]),
		Comment:   deref(row[7]),
	}, nil
}

// ListTypes 返回用户定义类型（枚举/域/复合），供列类型选择。
func (s *SchemaService) ListTypes(connID, database string) ([]driver.TypeInfo, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := c.Query(ctx, `
		SELECT n.nspname, t.typname,
		       CASE t.typtype WHEN 'e' THEN 'enum' WHEN 'd' THEN 'domain' WHEN 'c' THEN 'composite' ELSE 'other' END
		FROM pg_type t
		JOIN pg_namespace n ON n.oid = t.typnamespace
		WHERE t.typtype IN ('e', 'd', 'c')
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND (t.typtype <> 'c' OR t.typrelid IN (SELECT oid FROM pg_class WHERE relkind = 'c'))
		ORDER BY 1, 2
		LIMIT 500`, nil, 500)
	if err != nil {
		return nil, err
	}
	out := make([]driver.TypeInfo, 0, len(res.Rows))
	for _, row := range res.Rows {
		if len(row) < 3 {
			continue
		}
		out = append(out, driver.TypeInfo{Schema: deref(row[0]), Name: deref(row[1]), Kind: deref(row[2])})
	}
	return out, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
