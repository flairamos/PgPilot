package app

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/pgpilot/pgpilot/internal/driver"
	"github.com/pgpilot/pgpilot/internal/session"
)

// PermissionService 角色与权限只读查看（M-ROLE）。
type PermissionService struct {
	a *App
}

// NewPermissionService 创建服务。
func NewPermissionService(a *App) *PermissionService { return &PermissionService{a: a} }

// RoleInfo 角色属性与成员关系。
type RoleInfo struct {
	Name        string   `json:"name"`
	Login       bool     `json:"login"`
	Superuser   bool     `json:"superuser"`
	CreateDB    bool     `json:"createDb"`
	CreateRole  bool     `json:"createRole"`
	Inherit     bool     `json:"inherit"`
	Replication bool     `json:"replication"`
	BypassRLS   bool     `json:"bypassRls"`
	ConnLimit   int      `json:"connLimit"`
	ValidUntil  string   `json:"validUntil,omitempty"`
	MemberOf    []string `json:"memberOf"`
}

// GrantInfo 单条 ACL 记录；Source=default 表示 ACL 为空时的默认属主权限。
type GrantInfo struct {
	Scope      string `json:"scope"`
	ObjectType string `json:"objectType"`
	Schema     string `json:"schema,omitempty"`
	Name       string `json:"name"`
	Args       string `json:"args,omitempty"`
	Owner      string `json:"owner"`
	Grantee    string `json:"grantee"`
	Grantor    string `json:"grantor,omitempty"`
	Privilege  string `json:"privilege"`
	Grantable  bool   `json:"grantable"`
	Source     string `json:"source"` // explicit / default
}

// GrantFilter 权限查询过滤。
type GrantFilter struct {
	Scope          string `json:"scope"` // database / schema / relation / function
	Search         string `json:"search,omitempty"`
	IncludeDefault bool   `json:"includeDefault"`
	Offset         int    `json:"offset"`
	Limit          int    `json:"limit"`
}

// GrantPage 权限分页结果。
type GrantPage struct {
	Items   []GrantInfo `json:"items"`
	HasMore bool        `json:"hasMore"`
}

// PermissionSummary 当前连接上下文摘要。
type PermissionSummary struct {
	CurrentUser   string   `json:"currentUser"`
	SessionUser   string   `json:"sessionUser"`
	CurrentRoles  []string `json:"currentRoles"`
	DatabaseOwner string   `json:"databaseOwner"`
}

func (s *PermissionService) connection(connID, database string) (driver.Connection, error) {
	mc, ok := s.a.SessMgr.GetConnection(session.ConnKey{ConnID: connID, Database: database})
	if !ok {
		return nil, errConnNotOpen(connID, database)
	}
	return mc.Conn, nil
}

// GetPermissionSummary 返回当前用户、所属角色与数据库属主。
func (s *PermissionService) GetPermissionSummary(connID, database string) (*PermissionSummary, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := c.Query(ctx, `
		SELECT current_user, session_user, pg_get_userbyid(d.datdba)
		FROM pg_database d WHERE d.datname = $1`, []any{database}, 1)
	if err != nil {
		return nil, err
	}
	if len(res.Rows) == 0 || len(res.Rows[0]) < 3 {
		return nil, fmt.Errorf("数据库不存在: %s", database)
	}
	out := &PermissionSummary{
		CurrentUser: deref(res.Rows[0][0]), SessionUser: deref(res.Rows[0][1]),
		DatabaseOwner: deref(res.Rows[0][2]), CurrentRoles: []string{},
	}
	roles, err := c.Query(ctx, `
		SELECT r.rolname FROM pg_roles r
		WHERE pg_has_role(current_user, r.oid, 'MEMBER')
		ORDER BY r.rolname`, nil, 500)
	if err == nil {
		for _, row := range roles.Rows {
			if len(row) > 0 && row[0] != nil {
				out.CurrentRoles = append(out.CurrentRoles, *row[0])
			}
		}
	}
	return out, nil
}

// ListRoles 返回角色列表和成员关系，最多 1000 个。
func (s *PermissionService) ListRoles(connID, database string) ([]RoleInfo, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := c.Query(ctx, `
		SELECT r.oid::text, r.rolname,
		       r.rolcanlogin::text, r.rolsuper::text, r.rolcreatedb::text,
		       r.rolcreaterole::text, r.rolinherit::text, r.rolreplication::text,
		       r.rolbypassrls::text, r.rolconnlimit::text,
		       COALESCE(r.rolvaliduntil::text, '')
		FROM pg_roles r ORDER BY r.rolname LIMIT 1000`, nil, 1000)
	if err != nil {
		return nil, err
	}
	out := make([]RoleInfo, 0, len(res.Rows))
	index := map[string]int{}
	for _, row := range res.Rows {
		if len(row) < 11 {
			continue
		}
		limit, _ := strconv.Atoi(deref(row[9]))
		index[deref(row[0])] = len(out)
		out = append(out, RoleInfo{
			Name: deref(row[1]), Login: boolText(row[2]), Superuser: boolText(row[3]),
			CreateDB: boolText(row[4]), CreateRole: boolText(row[5]), Inherit: boolText(row[6]),
			Replication: boolText(row[7]), BypassRLS: boolText(row[8]), ConnLimit: limit,
			ValidUntil: deref(row[10]), MemberOf: []string{},
		})
	}
	members, err := c.Query(ctx, `
		SELECT m.member::text, g.rolname
		FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
		ORDER BY 1, 2`, nil, 5000)
	if err == nil {
		for _, row := range members.Rows {
			if len(row) < 2 || row[1] == nil {
				continue
			}
			if i, ok := index[deref(row[0])]; ok {
				out[i].MemberOf = append(out[i].MemberOf, *row[1])
			}
		}
	}
	return out, nil
}

// ListGrants 分页返回 ACL 条目；不计算角色继承后的有效权限。
func (s *PermissionService) ListGrants(connID, database string, f GrantFilter) (*GrantPage, error) {
	c, err := s.connection(connID, database)
	if err != nil {
		return nil, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var items []GrantInfo
	hasMore := false
	switch f.Scope {
	case "database":
		items, hasMore, err = listDatabaseGrants(ctx, c, database, f, limit)
	case "schema":
		items, hasMore, err = listSchemaGrants(ctx, c, f, limit)
	case "relation":
		items, hasMore, err = listRelationGrants(ctx, c, f, limit)
	case "function":
		items, hasMore, err = listFunctionGrants(ctx, c, f, limit)
	default:
		return nil, fmt.Errorf("未知的权限范围: %s", f.Scope)
	}
	if err != nil {
		return nil, err
	}
	return &GrantPage{Items: items, HasMore: hasMore}, nil
}

func listDatabaseGrants(ctx context.Context, c driver.Connection, database string, f GrantFilter, limit int) ([]GrantInfo, bool, error) {
	res, err := c.Query(ctx, `
		SELECT d.datname, pg_get_userbyid(d.datdba),
		       CASE WHEN d.datacl IS NULL THEN '默认属主权限'
		            WHEN a.grantee = 0 THEN 'PUBLIC'
		            ELSE pg_get_userbyid(a.grantee) END,
		       COALESCE(pg_get_userbyid(a.grantor), ''),
		       COALESCE(a.privilege_type, 'OWNER'),
		       COALESCE(a.is_grantable, false)::text,
		       CASE WHEN d.datacl IS NULL THEN 'default' ELSE 'explicit' END
		FROM pg_database d
		LEFT JOIN LATERAL aclexplode(d.datacl) a ON true
		WHERE d.datname = $1 AND ($2::boolean OR d.datacl IS NOT NULL)
		ORDER BY a.privilege_type
		LIMIT $3 OFFSET $4`, []any{database, f.IncludeDefault, limit + 1, f.Offset}, limit+1)
	if err != nil {
		return nil, false, err
	}
	return dbGrantItems(res.Rows, "database", "", limit)
}

func listSchemaGrants(ctx context.Context, c driver.Connection, f GrantFilter, limit int) ([]GrantInfo, bool, error) {
	res, err := c.Query(ctx, `
		SELECT n.nspname, pg_get_userbyid(n.nspowner),
		       CASE WHEN n.nspacl IS NULL THEN '默认属主权限'
		            WHEN a.grantee = 0 THEN 'PUBLIC'
		            ELSE pg_get_userbyid(a.grantee) END,
		       COALESCE(pg_get_userbyid(a.grantor), ''),
		       COALESCE(a.privilege_type, 'OWNER'),
		       COALESCE(a.is_grantable, false)::text,
		       CASE WHEN n.nspacl IS NULL THEN 'default' ELSE 'explicit' END
		FROM pg_namespace n
		LEFT JOIN LATERAL aclexplode(n.nspacl) a ON true
		WHERE n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND ($1 = '' OR n.nspname ILIKE '%' || $1 || '%')
		  AND ($2::boolean OR n.nspacl IS NOT NULL)
		ORDER BY n.nspname, a.privilege_type
		LIMIT $3 OFFSET $4`, []any{f.Search, f.IncludeDefault, limit + 1, f.Offset}, limit+1)
	if err != nil {
		return nil, false, err
	}
	return schemaGrantItems(res.Rows, limit)
}

func listRelationGrants(ctx context.Context, c driver.Connection, f GrantFilter, limit int) ([]GrantInfo, bool, error) {
	res, err := c.Query(ctx, `
		SELECT n.nspname, c.relname, c.relkind::text, pg_get_userbyid(c.relowner),
		       CASE WHEN c.relacl IS NULL THEN '默认属主权限'
		            WHEN a.grantee = 0 THEN 'PUBLIC'
		            ELSE pg_get_userbyid(a.grantee) END,
		       COALESCE(pg_get_userbyid(a.grantor), ''),
		       COALESCE(a.privilege_type, 'OWNER'),
		       COALESCE(a.is_grantable, false)::text,
		       CASE WHEN c.relacl IS NULL THEN 'default' ELSE 'explicit' END
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN LATERAL aclexplode(c.relacl) a ON true
		WHERE c.relkind IN ('r','p','v','m','S','f')
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND ($1 = '' OR n.nspname ILIKE '%' || $1 || '%' OR c.relname ILIKE '%' || $1 || '%')
		  AND ($2::boolean OR c.relacl IS NOT NULL)
		ORDER BY n.nspname, c.relname, a.privilege_type
		LIMIT $3 OFFSET $4`, []any{f.Search, f.IncludeDefault, limit + 1, f.Offset}, limit+1)
	if err != nil {
		return nil, false, err
	}
	return relationGrantItems(res.Rows, limit)
}

func listFunctionGrants(ctx context.Context, c driver.Connection, f GrantFilter, limit int) ([]GrantInfo, bool, error) {
	res, err := c.Query(ctx, `
		SELECT n.nspname, p.proname, p.prokind::text,
		       pg_get_function_identity_arguments(p.oid),
		       pg_get_userbyid(p.proowner),
		       CASE WHEN p.proacl IS NULL THEN '默认属主权限'
		            WHEN a.grantee = 0 THEN 'PUBLIC'
		            ELSE pg_get_userbyid(a.grantee) END,
		       COALESCE(pg_get_userbyid(a.grantor), ''),
		       COALESCE(a.privilege_type, 'OWNER'),
		       COALESCE(a.is_grantable, false)::text,
		       CASE WHEN p.proacl IS NULL THEN 'default' ELSE 'explicit' END
		FROM pg_proc p
		JOIN pg_namespace n ON n.oid = p.pronamespace
		LEFT JOIN LATERAL aclexplode(p.proacl) a ON true
		WHERE p.prokind IN ('f','p')
		  AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		  AND ($1 = '' OR n.nspname ILIKE '%' || $1 || '%' OR p.proname ILIKE '%' || $1 || '%')
		  AND ($2::boolean OR p.proacl IS NOT NULL)
		ORDER BY n.nspname, p.proname, a.privilege_type
		LIMIT $3 OFFSET $4`, []any{f.Search, f.IncludeDefault, limit + 1, f.Offset}, limit+1)
	if err != nil {
		return nil, false, err
	}
	return functionGrantItems(res.Rows, limit)
}

func dbGrantItems(rows [][]*string, scope, schema string, limit int) ([]GrantInfo, bool, error) {
	items := make([]GrantInfo, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 {
			continue
		}
		items = append(items, GrantInfo{
			Scope: scope, ObjectType: "database", Schema: schema, Name: deref(r[0]),
			Owner: deref(r[1]), Grantee: deref(r[2]), Grantor: deref(r[3]),
			Privilege: deref(r[4]), Grantable: boolText(r[5]), Source: deref(r[6]),
		})
	}
	return trimGrantPage(items, limit)
}

func schemaGrantItems(rows [][]*string, limit int) ([]GrantInfo, bool, error) {
	items := make([]GrantInfo, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 {
			continue
		}
		items = append(items, GrantInfo{
			Scope: "schema", ObjectType: "schema", Name: deref(r[0]),
			Owner: deref(r[1]), Grantee: deref(r[2]), Grantor: deref(r[3]),
			Privilege: deref(r[4]), Grantable: boolText(r[5]), Source: deref(r[6]),
		})
	}
	return trimGrantPage(items, limit)
}

func relationGrantItems(rows [][]*string, limit int) ([]GrantInfo, bool, error) {
	items := make([]GrantInfo, 0, len(rows))
	for _, r := range rows {
		if len(r) < 9 {
			continue
		}
		items = append(items, GrantInfo{
			Scope: "relation", ObjectType: relKindName(deref(r[2])), Schema: deref(r[0]),
			Name: deref(r[1]), Owner: deref(r[3]), Grantee: deref(r[4]), Grantor: deref(r[5]),
			Privilege: deref(r[6]), Grantable: boolText(r[7]), Source: deref(r[8]),
		})
	}
	return trimGrantPage(items, limit)
}

func functionGrantItems(rows [][]*string, limit int) ([]GrantInfo, bool, error) {
	items := make([]GrantInfo, 0, len(rows))
	for _, r := range rows {
		if len(r) < 10 {
			continue
		}
		objectType := "function"
		if deref(r[2]) == "p" {
			objectType = "procedure"
		}
		items = append(items, GrantInfo{
			Scope: "function", ObjectType: objectType, Schema: deref(r[0]),
			Name: deref(r[1]), Args: deref(r[3]), Owner: deref(r[4]),
			Grantee: deref(r[5]), Grantor: deref(r[6]), Privilege: deref(r[7]),
			Grantable: boolText(r[8]), Source: deref(r[9]),
		})
	}
	return trimGrantPage(items, limit)
}

func trimGrantPage(items []GrantInfo, limit int) ([]GrantInfo, bool, error) {
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}

func boolText(p *string) bool { return p != nil && (*p == "true" || *p == "t") }

func relKindName(kind string) string {
	switch kind {
	case "p":
		return "partitioned_table"
	case "v":
		return "view"
	case "m":
		return "materialized_view"
	case "S":
		return "sequence"
	case "f":
		return "foreign_table"
	default:
		return "table"
	}
}
