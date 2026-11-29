# PgPilot

<p align="center"><img src="docs/logo-lockup.png" alt="PgPilot — PostgreSQL, with a pilot." width="620"></p>

轻量级 PostgreSQL 桌面客户端 —— 取 DBeaver 的克制与 Navicat 的流畅，聚焦日常开发中最高频的数据库操作场景。

品牌资源与图标使用规范见 [docs/BRAND.md](docs/BRAND.md)。

> 纯 Go 后端（pgx v5，无 CGO）· Wails v3 · Svelte 5 + TypeScript · MIT 开源

![PgPilot 截图](docs/screenshot.png)

## 功能

- **连接管理**：分组/颜色标记/SSH 隧道/SSL 各模式/连接级查询超时；密码仅存 Windows 凭据管理器；未保存密码时连接弹窗输入（仅本次运行内存）
- **对象浏览器**：库 → Schema → 表/视图/物化视图/序列/函数/存储过程，惰性加载；从系统目录反向生成 DDL（含 ENUM、序列、索引、注释，可直接在新库执行）；右键新建数据库/Schema、快捷生成 SQL、查看数据、复制名称
- **表结构设计**：结构/信息/DDL 三视图；列、索引、约束可视化编辑，DDL 预览、破坏性变更确认、单事务执行失败回滚；新建表；重命名/清空/删除表；数据库属性与用户类型列表；表/索引/TOAST 大小、行数估计与 VACUUM/ANALYZE 统计
- **SQL 编辑器**：Monaco 多标签页、元数据自动补全（表别名感知、一次拉取缓存）、执行当前语句/选区（Ctrl+Enter）、执行全部（Ctrl+Shift+Enter）、多结果子标签、取消执行（pg_cancel_backend）、手动事务、危险 SQL 防呆（无 WHERE 的 UPDATE/DELETE、TRUNCATE、DROP）、内置格式化器、执行历史（SQLite，5000 条；列表只加载 SQL 预览，双击时按需读取完整 SQL）、草稿自动恢复、标签页级超时覆盖、执行计划（Ctrl+E）
- **数据网格**：分页浏览（翻页不重复 COUNT）、排序/筛选（SQL 重查，值一律参数化）、当前页快速筛选（Ctrl+F）、多选行复制/删除、从 Excel/TSV 粘贴批量插入、主键识别与只读降级、单元格编辑/新增/删除（NULL/空串三态）、变更暂存与事务提交（失败回滚并保留变更、定位失败单元格）、JSONB 编辑器、值分布 Top 20
- **大结果与数据浏览**：截断的 SELECT 结果按 200 行分页懒加载、虚拟滚动只渲染可见行、内存窗口上限 800 行（滑走即释放）；对象详情新增「数据」页，支持表/视图浏览、WHERE 条件、按主键稳定分页（无主键时提示顺序可能不稳定）
- **导入导出**：SQL 文件导出支持选择表/视图（多选、全选、筛选）、单表或结果集导出，以及整库导出（Schema、枚举/域、序列、表结构与数据、约束/索引、视图、物化视图、函数、触发器，可直接导入新库）；支持“结构+数据 / 仅结构 / 仅数据”三种模式，仅结构不写数据、仅数据按外键顺序写入并同步序列值；SQL 文件导入（流式逐语句执行，单事务/逐语句双模式、错误定位报告）；CSV 导出/导入（游标流式、UTF-8/GBK 自动探测、分隔符探测、列映射、NULL 策略、单事务/按批双模式、错误定位、UTF-8 BOM Excel 兼容）；结果集直接导出 CSV 与矩形选区复制（TSV/CSV/JSON/INSERT）
- **EXPLAIN**：`EXPLAIN (ANALYZE, FORMAT JSON)` 计划树/文本视图，耗时占比条、估计/实际行数偏差 >10 倍标橙；编辑器工具栏或 Ctrl+E 打开
- **全局**：亮/暗/跟随系统主题、Ctrl+P 对象搜索、F5 刷新对象树、单实例、三栏布局持久化、简体中文界面
- **删除安全**：连接、表、行、列、索引、约束、执行历史的删除/清空均需二次确认，确认后不提供撤销入口
- **角色与权限**：只读查看角色属性、成员关系、当前用户角色、数据库/Schema/表/视图/序列/函数 ACL；支持筛选、分页和“显示默认属主权限”，不计算角色继承后的有效权限

## 构建

依赖：Go ≥ 1.26、Node ≥ 20、[Task](https://taskfile.dev)、Wails v3 CLI。

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
task build            # 当前平台
task package          # 安装包（Windows NSIS）
GOOS=windows task build  # 交叉编译
```

前端独立开发：

```bash
cd frontend && npm install && npm run dev
```

## 开发

```bash
task dev        # 热重载开发模式
task test       # Go 测试
task lint       # gofmt/go vet/eslint
```

### 集成测试（可选）

针对真实 PostgreSQL 运行：

```bash
PGPILOT_TEST_DSN="postgres://user:pass@127.0.0.1:5432/postgres?sslmode=disable" \
  go test -tags purego ./internal/driver/postgres/
```

### E2E（server 模式）

```bash
go build -tags server,purego -o bin/pgpilot-server .
PGPILOT_NO_SINGLE_INSTANCE=1 ./bin/pgpilot-server   # HTTP :8080
python3 e2e/e2e_bindings.py                          # 42 项绑定层全链路
```

server 模式（`-tags server`）以纯 HTTP 服务运行同一套代码，可用于无 GUI 环境验证。

## 架构

```
main.go                  # 入口：服务注册、窗口、单实例
internal/
  driver/                # 驱动抽象层（Connection/Session/MetadataReader）
    postgres/            #   pgx 实现（连接池/元数据/执行管线/行编辑/EXPLAIN/SSH 隧道）
  sqlsplit/              # 语句切分器（$$ 美元引号/字符串/注释感知）
  sqlfmt/                # 内置 SQL 格式化器
  connmgr/               # 连接配置（connections.json，schema 版本迁移）
  securestore/           # 凭据存储（Windows Credential Manager / 开发环境加密文件）
  session/               # 会话管理（标签页 ↔ 连接/事务绑定）、草稿
  sqlhistory/            # 执行历史（modernc.org/sqlite，纯 Go）
  export/                # SQL 文件导出/导入（流式）
  app/                   # Wails Service 层（前端唯一入口）
frontend/                # Svelte 5 + TS（Monaco/网格惰性加载）
  bindings/              # wails3 自动生成（勿手改）
```

**抽象层规则**：`internal/` 中除 `driver/postgres` 外的任何包不得 import 具体数据库驱动（`go list -deps` 断言）。

## 安全设计

- 密码仅存 Windows Credential Manager（`PgPilot/connection/{uuid}`），配置文件不含任何密码字段
- 网格筛选/排序/行编辑一律参数化（标识符经 `pgx.Identifier` 引用，值经占位符绑定）
- 危险 SQL（无 WHERE 的 UPDATE/DELETE、TRUNCATE、DROP）执行前强制确认（可关）

## 与需求文档的差异（V1 工程决策）

- **数据网格**：未集成 AG Grid，改为内置表格 + 行窗口化虚拟滚动（固定 26px 行高，万行数据分页浏览下渲染性能可控），减少一份大型依赖；接口与交互遵循文档规格
- **平台**：代码保持跨平台可编译；V1 验收目标仍为 Windows 10/11（Linux/macOS 可用 `-tags purego` 构建但不作验收范围）
- **绑定目录**：Wails v3 生成的绑定位于 `frontend/bindings`（v3 约定），前端经 `src/lib/api.ts` 类型化封装调用

## 许可证

MIT。依赖许可证均兼容（pgx/Wails/Monaco/MIT，modernc.org/sqlite 为 BSD/MIT 类）。
