# PgPilot — 轻量级 PostgreSQL 客户端 · 产品需求文档（Agent 开发版）

> 版本：v1.1 · 日期：2026-11-28 · 许可证：MIT（完全开源）
> v1.1 变更：导入导出统一为 SQL 文件格式（移除 CSV/JSON 文件导出与 CSV 导入）；新增右键新建数据库/Schema（F-T09/T10）；新增查询超时（F-C11/E11）；新增 V1.1 候选清单（§1.5）。
> 本文档面向 Agent 驱动的软件开发流程编写：每个里程碑被拆解为可独立投喂、独立验收的任务包。
> 项目代号 **PgPilot**（工作名，可随时更换，全局搜索替换即可）。

---

## 1. 产品概述

### 1.1 一句话定位

一个仅支持 PostgreSQL、仅面向 Windows 的轻量级桌面客户端，取 DBeaver 的克制与 Navicat 的流畅，聚焦日常开发中最高频的数据库操作场景。

### 1.2 目标用户

- 使用 PostgreSQL 的后端 / 全栈开发者、DBA、数据分析师
- 痛点：DBeaver 基于 Java 启动慢、功能臃肿；Navicat 闭源收费、体积大

### 1.3 设计原则

1. **做少做精**：只做下文定义的功能，任何未列入本文档的功能一律不做
2. **键盘优先**：所有高频操作有快捷键
3. **安全默认**：密码永不落明文；危险 SQL 有防呆
4. **可插拔数据层**：数据库访问必须经由驱动抽象层，为未来支持其他数据库预留接口，但 V1 只实现 PostgreSQL

### 1.4 非目标（明确不做）

- ER 图 / 数据建模 / 可视化查询构建器
- 数据同步、结构对比、库级复制
- 报表、仪表盘、数据字典生成
- 多数据库引擎支持（MySQL、Oracle 等，V1 不做，仅留接口）
- 团队协作、云连接同步
- 存储过程调试器、用户/权限管理界面
- 备份恢复 GUI（pg_dump/pg_restore，留待 V1.1）
- CSV/Excel/JSON 文件格式的导入导出（V1 导入导出统一使用 SQL 文件格式，见 §4.5）
- macOS / Linux 支持（Wails v3 具备能力，但 V1 只验证 Windows）
- 移动端（Wails v3 的 iOS/Android 能力不使用）

### 1.5 V1.1 候选清单（经评审暂不纳入 V1）

以下功能已评估、暂缓，进入 V1.1 排期候选池（按建议优先级排序）：

1. CSV/Excel 导入导出（若用户需求强烈可提前）
2. pg_stat_activity 会话查看器（查看/终止会话）
3. search_path 显示与切换（编辑器补全排序联动）
4. 连接配置导出/导入（换机迁移，剔除密码）
5. Excel 粘贴批量插入网格
6. 表属性速览（行数估计/大小/注释）
7. 网格内查找（Ctrl+F quick filter）
8. LISTEN/NOTIFY 监听面板
9. BYTEA/大对象十六进制查看器
10. 时间戳时区显示设置
11. 表结构可视化编辑器
12. 备份恢复 GUI（pg_dump/pg_restore）

---

## 2. 技术选型

| 层 | 选型 | 版本/说明 |
| --- | --- | --- |
| 桌面框架 | **Wails v3** | v3.0.0 稳定版（2026-10-26 发布）；Go 1.26+；Windows 需 WebView2 运行时 |
| 后端语言 | Go | ≥ 1.26 |
| 数据库驱动 | **jackc/pgx v5** | `pgxpool` 连接池；纯 Go 实现，无 CGO |
| SSH 隧道 | golang.org/x/crypto/ssh | 纯 Go，支持密码与私钥认证 |
| 密码存储 | **danieljoos/wincred** | Windows Credential Manager，纯 Go 封装 |
| 前端框架 | Svelte 5 + TypeScript | Vite 构建；体积小、响应式模型简单，利于 agent 生成一致代码 |
| SQL 编辑器 | **Monaco Editor** | 惰性加载；自带补全引擎、多光标、查找替换 |
| 数据网格 | **AG Grid Community** | MIT 许可，与项目许可证兼容；自带虚拟滚动、行编辑 |
| 打包 | Wails v3 NSIS 打包 | 产出安装包 + 便携版 zip |
| CI | GitHub Actions | Windows runner：lint、test、build、安装包产物 |

**许可证合规**：MIT 项目引入的依赖均需 MIT/Apache-2.0/BSD 类许可证；Monaco（MIT）、AG Grid Community（MIT）、pgx（MIT）、Wails（MIT）均合规。

### 2.1 进程与通信模型

- 单进程：Go 后端以 Wails Service 形式注册；前端通过 v3 自动生成的 TypeScript 绑定调用（内存 IPC，无网络端口）
- 事件推送：查询进度、连接状态变化由后端通过 Wails Events 推送到前端
- 全局状态由 Go 侧持有（连接池、事务会话），前端为纯视图层，不做任何直连数据库的操作

---

## 3. 系统架构

### 3.1 目录结构（agent 必须遵守）

```
pgpilot/
├── main.go                     # Wails 应用入口
├── internal/
│   ├── driver/                 # 驱动抽象层（核心接口）
│   │   ├── driver.go           #   Driver / Connection / Result 接口定义
│   │   ├── registry.go         #   驱动注册表
│   │   └── postgres/           # PostgreSQL 实现（pgx）
│   │       ├── conn.go         #   连接与连接池
│   │       ├── meta.go         #   元数据（对象树、DDL）
│   │       ├── query.go        #   查询执行、多结果集、取消
│   │       ├── edit.go         #   数据编辑（可更新结果集）
│   │       ├── explain.go      #   执行计划解析
│   │       └── tunnel.go       #   SSH 隧道
│   ├── connmgr/                # 连接配置管理（CRUD、分组、颜色）
│   ├── securestore/            # Windows Credential Manager 封装
│   ├── session/                # 查询会话：标签页 ↔ 连接/事务绑定
│   ├── export/                 # SQL 文件导出/导入（流式）
│   ├── sqlhistory/             # 历史记录（SQLite 本地存储）
│   └── app/                    # 注册为 Wails Service 的应用层 API
├── frontend/
│   ├── src/
│   │   ├── lib/wailsjs/        # v3 自动生成的绑定（勿手改）
│   │   ├── components/         # 连接管理、对象树、编辑器、网格等
│   │   ├── stores/             # 前端状态
│   │   └── App.svelte
│   └── package.json
├── Taskfile.yml                # wails3 构建任务
├── build/                      # 安装包配置（NSIS）
├── LICENSE                     # MIT
└── README.md
```

### 3.2 驱动抽象层（未来多库扩展的关键）

```go
// internal/driver/driver.go
type Driver interface {
    ID() string // "postgres"
    Open(ctx context.Context, cfg ConnConfig) (Connection, error)
}

type ConnConfig struct {
    Host, Port, Database, User string
    Password                   string // 运行时从 securestore 解出，仅内存传递
    SSLMode                    string // disable/require/verify-ca/verify-full
    SSLCert, SSLKey, SSLRootCert string
    SSH                        *SSHTunnelConfig // 可为 nil
    PoolSize                   int
    ConnectTimeoutSeconds      int
}

type Connection interface {
    Ping(ctx context.Context) error
    Close() error
    Session(ctx context.Context) (Session, error) // 绑定事务状态的工作会话
    ServerVersion(ctx context.Context) (string, error)
    Meta() MetadataReader
}

type Session interface {
    // 执行 SQL：返回一个或多个结果集 + 执行统计；自动区分查询/DDL/DML
    Exec(ctx context.Context, sql string, maxRows int) (*ExecResult, error)
    Cancel() error                      // pg_cancel_backend(current_pid)
    SetAutoCommit(bool) error
    Commit() error
    Rollback() error
    InTransaction() bool
    UpdateRows(ctx context.Context, table string, pkCols []string,
               updates []RowUpdate, deletes []RowKey, inserts []RowInsert) error
}

type MetadataReader interface {
    Databases(ctx) ([]string, error)
    Schemas(ctx) ([]string, error)
    Tables(schema string) ([]TableInfo, error)      // 含表/视图/外部表/分区表
    Columns(schema, table string) ([]ColumnInfo, error)
    Indexes(schema, table string) ([]IndexInfo, error)
    Constraints(schema, table string) ([]ConstraintInfo, error)
    Sequences(schema string) ([]SequenceInfo, error)
    Functions(schema string) ([]FunctionInfo, error)
    Triggers(schema, table string) ([]TriggerInfo, error)
    DDL(schema, object string) (string, error)      // 从 pg_catalog 重建 DDL
}
```

**规则**：`internal/` 中除 `driver/postgres` 外的任何包不得直接 import `pgx`。验收时以该规则做包依赖检查（`go list -deps` 断言）。

### 3.3 查询执行管线

```
前端标签页 → app.ExecSQL(sessionID, sql, maxRows)
  → session.Exec:
     1. 按分号切分语句（识别 $$...$$ / 字符串字面量内的分号）
     2. 逐条执行；SELECT 走 pgx 批量行读取
     3. 行数达到 maxRows（默认 1000，可调，最大 100000）即停止读取并记录 totalEstimate
     4. 每条语句完成 → Events 发送 statement_done（结果集元数据+首块行）
     5. 全部完成 → 返回汇总（耗时、影响行数、错误）
  → 用户点取消 / Ctrl+Shift+C:
     前端调用 session.Cancel() → Go 侧 context cancel + pg_cancel_backend(pid)
     （pid 在会话建立时通过 SELECT pg_backend_pid() 缓存）
```

### 3.4 密码安全设计

- 凭据存储：Windows Credential Manager，Target Name 规范 `PgPilot/connection/{uuid}`，属性中保存 JSON `{password}`；连接配置 JSON 文件中只存 `hasCredential: true`，不存任何密码字段
- 写入时机：连接对话框勾选「保存密码」时；读取时机：连接建立时
- 运行时密码仅存在于内存，连接关闭后不持久化
- 日志脱敏：任何日志输出必须过滤 password/secret 字段（提供统一日志工具函数，验收时 grep 检查）

---

## 4. 功能规格

每个功能条目编号（F 编号），供里程碑任务包引用与验收清单勾选。

### 4.1 连接管理（模块 M-CONN）

| 编号 | 功能 | 规格 |
| --- | --- | --- |
| F-C01 | 新建/编辑连接 | 对话框字段：名称、主机、端口(默认5432)、数据库、用户、密码、SSL 模式、SSH 隧道(可选)、池大小(默认10)、连接超时(默认10s)、颜色标记(8色)、备注 |
| F-C02 | 保存密码 | 勾选后密码写入 Credential Manager；不勾选则每次连接时弹窗询问 |
| F-C03 | 连接测试 | 「测试连接」按钮：建立真实连接后立即关闭，显示成功（含服务器版本号）或失败原因（网络/认证/SSL 分类提示） |
| F-C04 | 连接列表 | 左侧栏顶部树形：自定义分组（可增删改名）→ 连接；双击连接；支持拖拽改分组 |
| F-C05 | 颜色标记 | 连接激活时，标签栏与状态栏显示该连接的颜色条（Navicat 式体验，防止连错环境） |
| F-C06 | 连接打开行为 | 双击后打开「数据库浏览器」，展示该连接下的数据库列表（pg_database，过滤掉模板库） |
| F-C07 | 断开连接 | 右键菜单「断开」：关闭连接池，树中该连接折叠置灰 |
| F-C08 | 删除/复制连接 | 右键菜单；删除需二次确认（含「同时清除保存的密码」勾选项）；复制连接保留全部配置仅改名称 |
| F-C09 | SSH 隧道 | 主机/端口/用户 + 密码或私钥（私钥路径 + 可选 passphrase，passphrase 亦存 Credential Manager）；隧道建立后 PG 连接指向 127.0.0.1 随机端口 |
| F-C10 | 配置持久化 | `%APPDATA%/PgPilot/connections.json`；schema 变更需带迁移逻辑（版本号字段） |
| F-C11 | 查询超时 | 连接级 statement_timeout 设置：秒数输入（0 = 不限制，默认 0）；会话建立时执行 `SET statement_timeout`；超时报错在结果面板分类显示（超时 vs 其他错误） |

### 4.2 对象浏览器（模块 M-TREE）

| 编号 | 功能 | 规格 |
| --- | --- | --- |
| F-T01 | 树结构 | 数据库 → Schemas(public 优先排前) → [表、视图、物化视图、序列、函数、存储过程]；表节点下：列、索引、约束、触发器 |
| F-T02 | 惰性加载 | 每层节点展开时才查询元数据；系统 schema（pg_*, information_schema）默认隐藏，可在设置中开启 |
| F-T03 | 对象详情面板 | 选中表/视图：右侧显示列定义表格（名称/类型/可空/默认值/注释）+ DDL 标签页 |
| F-T04 | DDL 查看 | 从 pg_catalog 反向生成 CREATE TABLE（含列、约束、索引、注释）；函数显示 CREATE OR REPLACE FUNCTION |
| F-T05 | 快捷生成 SQL | 右键表 → 「SELECT / INSERT / UPDATE / DELETE 语句」→ 在新标签页生成模板语句 |
| F-T06 | 数据预览 | 右键表 → 「查看数据」→ 直接打开数据网格标签页并加载前 1000 行（复用 M-GRID） |
| F-T07 | 刷新 | 右键「刷新」与 F5：重新加载该节点子树（DDL 变更后无需重连） |
| F-T08 | 过滤框 | 树顶部输入框按名称即时过滤（前端过滤已加载节点即可） |
| F-T09 | 新建数据库 | 右键连接节点 →「新建数据库」：名称（必填）、属主（可选下拉，需相应权限）、编码（可选，默认随模板库）；标识符合法性前端校验 + 服务端 `CREATE DATABASE` 失败原样透传 PG 错误；成功后刷新数据库列表 |
| F-T10 | 新建 Schema | 右键已连接数据库 →「新建 Schema」：名称（必填）、属主（可选）；成功后刷新 Schema 列表 |

### 4.3 SQL 编辑器（模块 M-EDITOR）

| 编号 | 功能 | 规格 |
| --- | --- | --- |
| F-E01 | 多标签页 | 每个标签绑定一个连接会话；标签显示连接颜色条；Ctrl+T 新建、Ctrl+W 关闭（关闭未保存时提示） |
| F-E02 | 语法高亮 | 基于 Monaco SQL 语言；关键字/字符串/注释/参数占位符 |
| F-E03 | 自动补全 | 输入时补全：当前连接的 schema/表/列（来自元数据缓存）、SQL 关键字、函数名；表别名感知（FROM x AS y 后 y. 触发列补全） |
| F-E04 | 执行 | Ctrl+Enter 执行全部；选中部分语句时仅执行选中；多个语句按序执行、产生多个结果标签 |
| F-E05 | 取消执行 | Ctrl+Shift+C 或结果面板「取消」按钮；调用 pg_cancel_backend；UI 状态由「执行中」回到可编辑 |
| F-E06 | 事务模式 | 每标签页右上角切换：自动提交（默认）/ 手动事务；手动模式下显示「提交/回滚」按钮与未提交状态指示点 |
| F-E07 | 危险 SQL 防呆 | 手动确认场景：无 WHERE 的 UPDATE/DELETE、TRUNCATE、DROP TABLE/SCHEMA/DATABASE；弹出确认框显示将影响的表名 |
| F-E08 | SQL 格式化 | Ctrl+Shift+F；内置格式化器（可后端用 Go 实现，不引第三方服务） |
| F-E09 | 执行历史 | 后端记录：时间、连接名、SQL 文本、耗时、成功/失败；本地 SQLite 存储；保留最近 5000 条；Ctrl+H 打开历史面板，双击条目插入编辑器 |
| F-E10 | 本地草稿 | 标签页内容自动保存（防崩溃丢失），重启后恢复未关闭标签 |
| F-E11 | 标签页超时覆盖 | 每个标签页可单独覆盖连接级 statement_timeout（含「继承连接设置」选项）；覆盖时执行前对当前会话 `SET statement_timeout`，仅会话级生效，不改服务器全局 |

### 4.4 数据网格（模块 M-GRID）

| 编号 | 功能 | 规格 |
| --- | --- | --- |
| F-G01 | 数据浏览 | 表/视图数据分页加载（默认每页 1000 行，AG Grid 虚拟滚动）；显示列名 + 类型角标；NULL 显示为斜体灰色 `NULL` |
| F-G02 | 排序与筛选 | 列头排序（SQL ORDER BY 重查）；列头筛选菜单生成 WHERE 条件（支持 =、LIKE、IN、IS NULL、区间）；显示当前生效的 WHERE/ORDER BY 且可手写覆盖 |
| F-G03 | 主键识别 | 编辑前提：表必须有主键或唯一非空约束；无主键表数据只读并明确提示 |
| F-G04 | 单元格编辑 | 双击进入编辑；类型感知校验（数值/时间戳格式）；布尔/枚举用下拉；JSONB 用弹出编辑器（带 JSON 校验与格式化） |
| F-G05 | 增删行 | 工具栏「新增行」「删除行」；删除仅标记，未提交可撤销 |
| F-G06 | 变更暂存与提交 | 编辑产生的 INSERT/UPDATE/DELETE 在后端拼接参数化语句；「提交」一次性执行（事务包裹），失败则整批回滚并高亮失败行；「撤销」丢弃全部未提交变更 |
| F-G07 | 待变更标记 | 变更单元格左上角三角标记；底部状态条显示「N 处未提交变更」 |
| F-G08 | LOB 与大字段 | 截断显示超过 1000 字符的值；点击弹出详情查看器（JSON/文本格式化）；不可在网格内编辑超长文本 |

### 4.5 结果集与导入导出（模块 M-RESULT）

| 编号 | 功能 | 规格 |
| --- | --- | --- |
| F-R01 | 结果标签 | 一个 SQL 标签的多次执行结果以子标签纵向排列（结果 1、结果 2…），互不覆盖 |
| F-R02 | 执行统计 | 每个结果显示：耗时、返回/影响行数、语句类型；错误显示完整 PostgreSQL 错误（含 code、position）并点击跳转到出错语句行 |
| F-R03 | 复制 | 选中单元格/行/列复制为 TSV（Ctrl+C），支持「复制为 JSON / INSERT 语句」右键菜单 |
| F-R04 | 导出 SQL 文件 | 当前结果集或整表导出为 `.sql` 文件：可选前置 CREATE TABLE；INSERT 语句一律含列名；提供「单行单条 INSERT / 批量多值 INSERT（默认，每 100 行一条）」；后端流式生成并写出（不整载内存）；UTF-8 编码 |
| F-R05 | 导入 SQL 文件 | 选择 `.sql` 文件 → 解析统计语句数（复用 3.3 语句切分器）并预览前几条 → 执行模式可选「单事务（失败整体回滚）」或「逐语句（失败继续，报告错误）」→ 流式逐条执行 → 完成后报告：成功/失败语句数、耗时、首个错误的位置与内容 |
| F-R06 | EXPLAIN 可视化 | EXPLAIN (ANALYZE, FORMAT JSON) 结果渲染为缩进树：节点类型、实际耗时占比、行数估计 vs 实际（偏差大标橙）、循环次数；提供「切换文本视图」 |
| F-R07 | 图表快捷查看 | 选一列 → 右键「值分布」：按频次聚合展示 Top 20 条形图（简单 SVG/HTML 条，不引入图表库） |
| F-R08 | 导入导出入口 | 网格工具栏与对象树右键菜单均可发起导出/导入；导入前必须显式选择目标连接；导入属于 F-E07 危险操作，无事务模式时提示确认 |

### 4.6 全局与设置（模块 M-APP）

| 编号 | 功能 | 规格 |
| --- | --- | --- |
| F-A01 | 布局 | 三栏：左侧连接+对象树（可折叠）｜右侧上编辑器+下结果/数据网格（分隔条可拖拽，记忆布局） |
| F-A02 | 设置页 | 主题(亮/暗/跟随系统)、每页行数、maxRows 上限、字体与字号、是否显示系统 schema、是否开启危险 SQL 确认（默认开） |
| F-A03 | 全局搜索 | Ctrl+P 弹出面板：搜对象树中的表/视图/函数名（已加载元数据缓存内），回车跳转 |
| F-A04 | 多语言 | V1 仅简体中文（界面文案集中在一份 i18n 资源文件，预留扩展） |
| F-A05 | 单实例 | 二次启动唤起已有窗口 |
| F-A06 | 自动更新 | 使用 Wails v3 内置 updater + GitHub Releases 检查（可选开关，默认提示不静默安装） |

---

## 5. 非功能需求

| 类别 | 指标 |
| --- | --- |
| 启动 | 冷启动到可交互 < 1.5s（Windows 11，SSD） |
| 安装包 | < 40MB；便携版 zip < 35MB |
| 内存 | 空闲（1 个连接）< 150MB |
| 网格性能 | 1000 行 × 50 列渲染 < 500ms；10 万行 SQL 文件导出 < 10s（流式） |
| 取消响应 | 点击取消到语句终止 < 1s（服务端 pg_cancel_backend 生效前提下） |
| 可靠性 | 任何查询异常不得导致应用崩溃或前端白屏；后端 panic 需 recover 并以事件通知前端 |
| 安全 | 密码仅存 Credential Manager；日志脱敏；SQL 一律参数化（用户手输 SQL 除外） |
| 兼容 | Windows 10 21H2+ / Windows 11；PostgreSQL 13–18；WebView2 Runtime（安装包检测并引导安装） |

---

## 6. Agent 开发拆解（里程碑与任务包）

### 6.0 使用说明

- 里程碑按顺序执行；每个任务包是一次独立的 agent 会话投喂单元
- 每个任务包含：目标 / 前置输入 / 任务清单 / 产出物 / 验收标准
- 验收标准均为**可机械验证**的命令或可观察行为，agent 完成后必须自跑验收并报告结果
- 全局约束（附加到每个任务包的系统提示中）：
  - 遵守第 3.1 目录结构与 3.2 抽象层规则
  - Go 代码通过 `gofmt`、`go vet`、`golangci-lint`；前端通过 `eslint` + `tsc --noEmit`
  - 新增依赖需在任务包报告中列出并附许可证类型
  - 所有面向用户文案写入 `frontend/src/i18n/zh-cn.ts`，不得硬编码

---

### 里程碑 M0 · 项目脚手架（任务包 A0）

**目标**：可运行的空壳应用 + 全套工具链。

**任务清单**
1. `wails3 init` 创建项目，Svelte 5 + TS 模板；固定 Go/Wails/Node 依赖版本
2. 建立 3.1 目录结构与空模块占位
3. Taskfile：`dev` / `build` / `package`（NSIS 安装包）/ `test` / `lint`
4. GitHub Actions：Windows runner 上 lint + test + build + 上传安装包 artifact
5. MIT LICENSE、README（简介、截图占位、开发指南、构建说明）
6. 实现 F-A05 单实例互斥、F-A01 三栏空布局（可拖拽分隔条，布局持久化到本地）

**产出物**：可安装运行的窗口应用；CI 绿灯。

**验收标准**
- `wails3 build` 产出安装包，Windows 11 干净机安装后可启动，显示三栏空布局
- `task lint && task test` 全部通过
- 二次启动唤起已有窗口而非新进程（脚本模拟验证）
- CI 在 GitHub Actions 上完整跑通并产出安装包

---

### 里程碑 M1 · 连接与数据层（任务包 A1、A2）

#### A1 · 驱动抽象层 + PostgreSQL 连接
**目标**：driver 接口 + postgres 实现 + securestore。

**任务清单**
1. 定义 3.2 全部接口（含 godoc 注释，注释即规格）
2. `driver/registry.go` 注册表（按 ID 取驱动）
3. `securestore`：wincred 封装 Save/Load/Delete，含 Target Name 规范与错误分类
4. `driver/postgres/conn.go`：pgxpool 建立、Ping、ServerVersion、Close；SSL 各模式参数映射；连接超时
5. `driver/postgres/tunnel.go`：SSH 隧道（密码/私钥认证、host key 宽松模式 V1 可接受但需在 UI 提示）
6. `connmgr`：connections.json 读写、分组管理、schema 版本迁移、密码解引用
7. `app` 层服务：ConnectionService（List/Create/Update/Delete/Test/Connect/Disconnect），注册为 Wails Service，生成 TS 绑定
8. 单元测试：接口契约测试 + securestore 读写往返 + connections.json 迁移

**产出物**：后端连接能力完整，前端尚无 UI（可用绑定测试页验证）。

**验收标准**
- `go test ./internal/...` 通过，覆盖上述 7 类场景
- 对本地/远程真实 PG 实例：Test → Connect → ServerVersion 返回 → Disconnect 全链路成功
- SSH 隧道场景（可用 docker compose 提供 PG + sshd 的 fixture）连接成功
- 断言 `go list -deps ./internal/connmgr` 等包不含 pgx（抽象层规则）
- Credential Manager 中出现 `PgPilot/connection/{uuid}` 条目，connections.json 中无明文密码

#### A2 · 连接管理 UI
**目标**：M-CONN 全部前端功能。

**任务清单**：连接对话框（F-C01/C02/C03/C11 连接级超时字段）、左侧树列表与分组拖拽（F-C04）、颜色标记（F-C05）、数据库列表（F-C06）、右键菜单（F-C07/C08）、SSH 隧道表单（F-C09）、删除确认。

**验收标准**
- 逐条人工核验 F-C01~C10 行为；密码错误时 UI 显示分类错误（认证失败 vs 网络不可达）
- 删除连接后 Credential Manager 条目同步清除
- 重启应用后连接列表、分组、颜色、布局全部还原

---

### 里程碑 M2 · 对象浏览器（任务包 A3）

**目标**：M-TREE 全部功能。

**任务清单**
1. `driver/postgres/meta.go`：实现 MetadataReader 全部方法（查询 pg_catalog/pg_class/pg_attribute/pg_index/pg_constraint/pg_proc 等），含元数据缓存（表名→列信息，供补全使用）
2. `driver/postgres/edit.go` 占位：DDL 反向生成（F-T04）
3. 前端：惰性加载树（F-T01/T02）、详情面板与 DDL 标签（F-T03/T04）、右键生成 SQL（F-T05）、查看数据入口（F-T06）、刷新与过滤（F-T07/T08）、新建数据库/Schema（F-T09/T10）
4. AppService：TreeService（Node/Children/DDL/GenerateSQL），TS 绑定

**验收标准**
- 对含分区表、物化视图、触发器、自定义 enum 的 fixture 库：树展示完整且与 `psql \d` 输出一致（抽查 3 类对象）
- DDL 生成的 CREATE TABLE 可在新库直接执行成功（往返验证）
- 展开万级对象库（fixture 生成 2000 张表）时 UI 不卡顿（惰性加载生效）
- 新建数据库/Schema：非法标识符被前端拦截；合法名称创建成功且树即时刷新；无权限用户收到 PG 原始错误
- `go test` 元数据查询全覆盖（基于真实 PG 测试容器或 CI service container）

---

### 里程碑 M3 · SQL 编辑器与执行（任务包 A4、A5）

#### A4 · 编辑器与执行管线
**任务清单**：Monaco 集成与标签页（F-E01/E02）、执行与选中执行（F-E04）、多结果推送（F-R01/R02，含语句切分器：`$$`/字符串内分号识别 + 对应单元测试）、取消（F-E05）、事务模式切换（F-E06）、错误定位跳转（F-R02）、本地草稿恢复（F-E10）、查询超时（F-C11 连接级生效 + F-E11 标签页覆盖）、SessionService 绑定。

**验收标准**
- 含 `$$` 函数体与字符串分号的脚本切分正确（单测用例 ≥ 8 个边界场景）
- 跑 `SELECT pg_sleep(30)` 后取消，1s 内 UI 恢复可编辑且服务端语句终止（fixture 查询 pg_stat_activity 验证）
- 超时：连接级设 5s 后执行 `SELECT pg_sleep(30)` 约 5s 被服务端终止并显示超时类错误；标签页覆盖为 0 后同一语句不被终止
- 多语句脚本 → 多结果子标签按序出现，第 3 条语句出错时前 2 条结果保留并跳转到出错行
- 手动事务：BEGIN 后改自动提交被阻止并提示；Commit/Rollback 后状态点消失

#### A5 · 补全、格式化与历史
**任务清单**：自动补全（F-E03，数据源为 M2 元数据缓存）、SQL 格式化（F-E08）、历史（F-E09 + `sqlhistory` SQLite 实现）、危险 SQL 防呆（F-E07）、全局对象搜索（F-A03）。

**验收标准**
- `FROM users u WHERE u.` 触发 users 列补全（自动化 UI 测试或人工清单核验）
- 无 WHERE 的 UPDATE 弹确认框且显示目标表名；设置关闭后不再弹
- 历史面板：执行 10 条 → 面板按时间倒序可见；双击插入编辑器；重启后记录仍在

---

### 里程碑 M4 · 数据网格（任务包 A6）

**任务清单**
1. AG Grid 集成：分页浏览、排序筛选（F-G01/G02，后端拼装安全 SQL：标识符一律走 pgx 引用，值一律参数化）
2. 主键识别与只读降级（F-G03）
3. 编辑：单元格校验、JSONB 编辑器、增删行（F-G04/G05/G08）
4. `Session.UpdateRows`：批量参数化执行、事务包裹、失败回滚并标行（F-G06/G07）
5. 「查看数据」入口打通（F-T06 复用）

**验收标准**
- 无主键表只读且有提示；有主键表编辑→提交→刷新后数据一致
- 提交 3 处修改其中 1 处违约 → 整批回滚，UI 高亮失败单元格并显示 PG 错误
- 篩选/排序生成的 SQL 全部参数化（后端日志断言无拼接值）
- 10 万行表翻页流畅；NULL/超长值/JSONB 显示符合规格

---

### 里程碑 M5 · SQL 文件导入导出与执行计划（任务包 A7）

**任务清单**：复制族（F-R03，剪贴板 TSV/JSON/INSERT）、SQL 文件导出（F-R04，后端流式生成 INSERT，含 CREATE TABLE 前置选项与批量 INSERT 分组）、SQL 文件导入（F-R05/R08，流式逐语句执行、单事务/逐语句双模式、结果报告）、EXPLAIN 可视化树（F-R06）、值分布条形图（F-R07）、设置页（F-A02）、i18n 收口检查（F-A04）。

**验收标准**
- 100 万行表导出 SQL 文件：内存峰值 < 300MB、耗时 < 60s、INSERT 覆盖的行数与源表一致
- 导出的 SQL 文件在新库导入回读：目标表行数与源表一致（导出→导入往返验证）
- 导入含故意错误语句的 SQL 文件：逐语句模式下报告的失败条数与位置准确且后续语句继续执行；单事务模式下失败整体回滚（fixture 行数验证）
- EXPLAIN 树：与 `EXPLAIN (ANALYZE, FORMAT JSON)` 字段一致；估计/实际行数偏差 > 10 倍的节点标橙
- 主题三态切换生效；设置项重启后保持

---

### 里程碑 M6 · 发布工程（任务包 A8）

**任务清单**：安装包（NSIS：WebView2 检测与引导、桌面/开始菜单快捷方式、卸载不删除 %APPDATA% 配置）、便携 zip、README 完整化（截图、功能表、构建指南）、版本号与自动更新（F-A06）、全量回归清单执行、发布 GitHub Release。

**验收标准**
- 干净 Windows 11 虚拟机（无 WebView2）安装：检测→引导→装完可用
- 卸载后重装：连接配置保留
- 第 7 章回归清单全部通过并留存记录
- GitHub Release 含安装包、便携包、SHA256 校验值

---

## 7. 全量验收清单（回归用）

- [ ] 连接：新建/测试/连接/断开/删除/复制/分组/颜色/SSH/SSL 全路径
- [ ] 密码：仅存 Credential Manager；配置文件与日志无明文（grep 验证）
- [ ] 对象树：5 类对象 + DDL 往返可执行 + 惰性加载 + 新建数据库/Schema
- [ ] 编辑器：补全/选中执行/多语句/取消/超时/事务/防呆/格式化/历史/草稿恢复
- [ ] 网格：浏览/筛选/编辑/提交回滚/只读降级/JSONB
- [ ] 导入导出：SQL 文件导出/导入（单事务/逐语句双模式、错误报告）+ 大文件流式
- [ ] EXPLAIN：树渲染与偏差标记
- [ ] 异常：杀掉 PG 服务后 UI 提示断连可重连，不崩溃不白屏
- [ ] 非功能：5.1 各项指标实测达标

## 8. 风险与预案

| 风险 | 预案 |
| --- | --- |
| Monaco + AG Grid 包体过大导致启动慢 | 均惰性加载：Monaco 仅在打开 SQL 标签时加载，AG Grid 在打开网格时加载 |
| pgx 无行级 UPDATE 便捷接口 | `UpdateRows` 由后端拼装参数化语句（标识符用 `pgx.Identifier.Quote`），配单测防注入 |
| 可更新结果集边界场景（生成列、无主键） | 明确降级为只读，不做规则推断 |
| Wails v3 刚发布（2026-10）可能有 Weekly 修复 | 锁定 v3.0.x，`go.mod` 固定版本；CI 固定环境；关注 release notes 升级 |
| Credential Manager 单条目大小限制（~2560B） | 只存密码 JSON，体积极小；passphrase 单独条目 |
| SQL 导入大文件内存 | 逐语句流式读取（按分号边界分块读，复用语句切分器），不整文件载入内存；默认推荐逐语句模式 |

---

## 附：给 Agent 的全局系统提示（每个任务包投喂时附带）

```
你负责 PgPilot 项目的一个任务包。规则：
1. 先阅读本文档相关章节与现有代码，再动手；遵守目录结构与抽象层边界。
2. Go：gofmt/go vet/golangci-lint 通过；核心逻辑有表驱动单测；不得在 driver/postgres
   之外的包 import pgx。
3. 前端：eslint + tsc --noEmit 通过；文案全部走 i18n；不引入文档未列出的依赖，
   新依赖需说明并附许可证。
4. 完成后自跑验收标准中的全部命令/行为核验，并在报告中逐条给出证据
   （命令输出摘要或截图说明）。任何验收项无法通过时如实标注，不得虚构结果。
5. 不做本任务包范围外的重构或功能。
```
