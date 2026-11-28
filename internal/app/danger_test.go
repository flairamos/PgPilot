package app

import "testing"

func TestCheckDangerous(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []string // 期望命中的 kind 列表（顺序对应）
	}{
		{"select", "SELECT * FROM users", nil},
		{"update with where", "UPDATE users SET a=1 WHERE id=2", nil},
		{"update no where", "UPDATE users SET a=1", []string{"update_no_where"}},
		{"delete no where", "DELETE FROM users", []string{"delete_no_where"}},
		{"delete with where", "DELETE FROM users WHERE id=1", nil},
		{"truncate", "TRUNCATE TABLE users", []string{"truncate"}},
		{"drop table", "DROP TABLE users", []string{"drop_table"}},
		{"drop schema", "DROP SCHEMA app CASCADE", []string{"drop_schema"}},
		{"drop database", "DROP DATABASE mydb", []string{"drop_database"}},
		{"where in subquery", "UPDATE users SET a=(SELECT max(x) FROM y WHERE z=1) WHERE id=9", nil},
		// 子查询里有 WHERE 但外层没有 → 危险
		{"where only in subquery", "UPDATE users SET a=(SELECT max(x) FROM y WHERE z=1)", []string{"update_no_where"}},
		// 字符串中的 where 不算
		{"where in string", "UPDATE users SET note='where x=1'", []string{"update_no_where"}},
		// 多语句
		{"multi", "DELETE FROM a; DROP TABLE b;", []string{"delete_no_where", "drop_table"}},
		// 注释与空白
		{"comment prefix", "-- 清理\nTRUNCATE logs", []string{"truncate"}},
		// CTE 包裹
		{"with update no where", "WITH x AS (SELECT 1) UPDATE t SET a=1", []string{"update_no_where"}},
		{"with delete no where", "WITH x AS (SELECT 1) DELETE FROM t", []string{"delete_no_where"}},
		{"with delete with where", "WITH x AS (SELECT 1) DELETE FROM t WHERE id=1", nil},
		// FOR UPDATE 不得误报
		{"select for update", "WITH x AS (SELECT 1) SELECT * FROM t FOR UPDATE", nil},
		{"plain for update", "SELECT * FROM t FOR UPDATE", nil},
		// 子查询内的 UPDATE 关键字不触发外层判定
		{"update in cte subquery", "WITH x AS (UPDATE t SET a=1 WHERE id=1 RETURNING id) SELECT * FROM x", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckDangerous(tc.sql)
			if len(tc.want) == 0 {
				if !got.Safe {
					t.Fatalf("expected safe, got risks: %+v", got.Risks)
				}
				return
			}
			if got.Safe {
				t.Fatalf("expected risks %v, got safe", tc.want)
			}
			if len(got.Risks) != len(tc.want) {
				t.Fatalf("want %d risks, got %d: %+v", len(tc.want), len(got.Risks), got.Risks)
			}
			for i, w := range tc.want {
				if got.Risks[i].Kind != w {
					t.Errorf("risk[%d] kind = %s, want %s", i, got.Risks[i].Kind, w)
				}
			}
		})
	}
}

func TestCheckDangerous_TruncateTarget(t *testing.T) {
	got := CheckDangerous("TRUNCATE public.big_table")
	if got.Safe || got.Risks[0].Target == "" {
		t.Fatalf("truncate should carry target, got %+v", got.Risks)
	}
	if !contains(got.Risks[0].Target, "big_table") {
		t.Fatalf("target should mention table: %q", got.Risks[0].Target)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOfStr2(s, sub) >= 0)
}

func indexOfStr2(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
