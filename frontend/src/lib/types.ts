// 与 Go 侧模型对应的 TypeScript 类型（镜像 internal/driver 与 internal/app）。

// 错误信息。
export interface ErrorInfo {
  message: string;
  code?: string;
  position?: number;
  line?: number;
  detail?: string;
  hint?: string;
  kind: string; // timeout/auth/network/ssl/constraint/syntax/canceled/other...
}

// 列描述。
export interface ColumnDesc {
  name: string;
  dataType: string;
  nullable: boolean;
  default?: string;
  comment?: string;
}

// 单语句结果。
export interface StatementResult {
  index: number;
  sql: string;
  type: string; // SELECT/DML/DDL/OTHER
  columns: ColumnDesc[];
  rows: (string | null)[][];
  rowCount: number;
  rowsAffected: number;
  durationMs: number;
  truncated: boolean;
  totalEstimate: number;
  error?: ErrorInfo;
}

// 语句事件载荷。
export interface StatementEvent {
  sessionId: string;
  statement: StatementResult;
}

// 连接状态事件。
export interface ConnStatusEvent {
  connId: string;
  database: string;
  status: string; // connecting/open/closed/error/degraded
  message?: string;
}

// 连接配置。
export interface SSHConfig {
  enabled: boolean;
  host: string;
  port: number;
  user: string;
  authType: string; // password | key
  privateKeyPath: string;
  hasPassword: boolean;
  hasPassphrase: boolean;
}

export interface ConnView {
  id: string;
  name: string;
  group: string;
  color: string; // red/orange/yellow/green/cyan/blue/purple/gray/''
  host: string;
  port: number;
  database: string;
  user: string;
  sslMode: string;
  sslCert: string;
  sslKey: string;
  sslRootCert: string;
  ssh: SSHConfig;
  poolSize: number;
  connectTimeoutSecs: number;
  queryTimeoutSecs: number;
  savePassword: boolean;
  hasCredential: boolean;
  comment: string;
  sortOrder: number;
}

export interface ConnInput {
  id?: string;
  name: string;
  group: string;
  color: string;
  host: string;
  port: number;
  database: string;
  user: string;
  password?: string;
  sslMode: string;
  sslCert?: string;
  sslKey?: string;
  sslRootCert?: string;
  ssh: SSHConfig;
  sshCredentials?: { password?: string; passphrase?: string };
  poolSize: number;
  connectTimeoutSecs: number;
  queryTimeoutSecs: number;
  savePassword: boolean;
  comment?: string;
}

export interface DatabaseInfo {
  name: string;
  size?: string;
}

export interface TestResult {
  success: boolean;
  serverVersion?: string;
  latencyMs: number;
  error?: { message: string; kind: string; code?: string; hint?: string };
}

// 元数据。
export interface TableInfo {
  schema: string;
  name: string;
  type: string; // table/view/materialized_view/foreign_table/partitioned_table
  comment?: string;
}

export interface ColumnInfo {
  name: string;
  dataType: string;
  nullable: boolean;
  default?: string;
  comment?: string;
  isPk?: boolean;
}

export interface IndexInfo {
  name: string;
  isUnique: boolean;
  isPrimary: boolean;
  columns: string[];
  definition: string;
  comment?: string;
}

export interface ConstraintInfo {
  name: string;
  type: string; // p/u/f/c/x
  columns: string[];
  foreignSchema?: string;
  foreignTable?: string;
  foreignColumns?: string[];
  checkExpr?: string;
  isDeferrable: boolean;
}

export interface ColumnStructure {
  name: string;
  dataType: string;
  nullable: boolean;
  default?: string;
  comment?: string;
  identity?: string; // a=ALWAYS d=BY DEFAULT
  generated?: string; // s=STORED
  collation?: string;
  position: number;
  isPk?: boolean;
}

export interface TableStats {
  liveTuples: number;
  deadTuples: number;
  lastVacuum?: string;
  lastAutovacuum?: string;
  lastAnalyze?: string;
  lastAutoanalyze?: string;
}

export interface TableStructure {
  schema: string;
  table: string;
  kind: string;
  owner: string;
  comment?: string;
  rowEstimate: number;
  totalBytes: number;
  tableBytes: number;
  indexBytes: number;
  toastBytes: number;
  columns: ColumnStructure[];
  indexes: IndexInfo[];
  constraints: ConstraintInfo[];
  stats: TableStats;
  editable: boolean;
}

export interface NewColumn {
  name: string;
  type: string;
  nullable: boolean;
  default?: string;
  comment?: string;
}

export interface NewTableSpec {
  name: string;
  comment?: string;
  columns: NewColumn[];
  primaryKey?: string[];
  indexes?: IndexChange[];
}

export interface ColumnChange {
  action: 'add' | 'alter' | 'drop';
  original?: string;
  name: string;
  type?: string;
  nullable?: boolean | null;
  default?: string | null;
  comment?: string | null;
  using?: string;
}

export interface IndexChange {
  action: 'add' | 'drop';
  name?: string;
  unique?: boolean;
  method?: string;
  columns?: string[];
  where?: string;
}

export interface ConstraintChange {
  action: 'add' | 'drop';
  name: string;
  type?: string;
  columns?: string[];
  foreignSchema?: string;
  foreignTable?: string;
  foreignColumns?: string[];
  checkExpr?: string;
  onDelete?: string;
  onUpdate?: string;
  deferrable?: boolean;
}

export interface PageQueryRequest {
  sessionId: string;
  sql: string;
  offset: number;
  limit: number;
}

export interface PageQueryResult {
  columns: ColumnDesc[];
  rows: (string | null)[][];
  offset: number;
  hasMore: boolean;
  durationMs: number;
  sql: string;
}

export interface TableChangeRequest {
  schema: string;
  table?: string;
  newTable?: NewTableSpec;
  columns?: ColumnChange[];
  indexes?: IndexChange[];
  constraints?: ConstraintChange[];
  renameTable?: string;
  truncate?: boolean;
  restartIdentity?: boolean;
  dropTable?: boolean;
  confirmDestructive?: boolean;
}

export interface DDLStatement {
  sql: string;
  description: string;
  destructive?: boolean;
}

export interface ChangeWarning {
  level: string; // info/warn
  message: string;
}

export interface TableChangePreview {
  statements: DDLStatement[];
  warnings: ChangeWarning[];
  destructive: boolean;
}

export interface TableChangeReport {
  executed: number;
  durationMs: number;
  statements: string[];
  failedIndex: number;
  error?: ErrorInfo;
}

export interface DatabaseProperties {
  name: string;
  owner: string;
  encoding: string;
  collate: string;
  ctype: string;
  connLimit: number;
  size: string;
  comment?: string;
}

export interface TypeInfo {
  schema: string;
  name: string;
  kind: string;
}

export interface SequenceInfo {
  schema: string;
  name: string;
  dataType: string;
  start: number;
  increment: number;
  comment?: string;
}

export interface FunctionInfo {
  schema: string;
  name: string;
  args: string;
  returns?: string;
  kind: string;
  language?: string;
  definition?: string;
  comment?: string;
}

export interface TriggerInfo {
  name: string;
  table: string;
  timing: string;
  events: string;
  statement: string;
  definition: string;
  comment?: string;
}

export interface SearchObject {
  type: string;
  schema: string;
  name: string;
}

// SQL 编辑器补全元数据。
export interface CompletionColumn {
  name: string;
  type: string;
}

export interface CompletionTable {
  schema: string;
  name: string;
  type: string;
  columns: CompletionColumn[];
}

export interface CompletionMeta {
  tables: CompletionTable[];
  truncated?: boolean;
}

// 会话。
export interface SessionInfo {
  id: string;
  connId: string;
  database: string;
  connName: string;
  color: string;
  autoCommit: boolean;
  inTx: boolean;
  timeoutSecs?: number;
}

export interface ExecRequest {
  sessionId: string;
  sql: string;
  maxRows?: number;
  timeoutOverrideSecs?: number | null;
}

export interface ExecResultSummary {
  statementCount: number;
  inTx?: boolean;
  autoCommit?: boolean;
  durationMs: number;
  errorCount: number;
  statements?: StatementResult[];
}

export interface RiskItem {
  stmtIndex: number;
  kind: string;
  target: string;
  sql: string;
}

export interface RiskCheckResult {
  safe: boolean;
  risks?: RiskItem[];
}

export interface HistoryEntry {
  truncated?: boolean;
  id: number;
  timestamp: number;
  connName: string;
  database?: string;
  sql: string;
  durationMs: number;
  success: boolean;
  errorMsg?: string;
}

// 网格。
export interface GridFilter {
  column: string;
  op: string; // eq,ne,gt,lt,ge,le,like,in,isnull,notnull,between
  value?: string;
  value2?: string;
}

export interface BrowseRequest {
  connId: string;
  database: string;
  schema: string;
  table: string;
  filters?: GridFilter[];
  where?: string;
  orderBy?: string;
  offset: number;
  limit: number;
  count?: boolean;
}

export interface BrowseResult {
  columns: ColumnDesc[];
  rows: (string | null)[][];
  total: number;
  totalCounted?: boolean;
  offset: number;
  editable: boolean;
  pkCols?: string[];
}

export interface RowKey {
  values: Record<string, unknown>;
}

export interface RowUpdate {
  key: RowKey;
  column: string;
  value: unknown;
}

export interface RowInsert {
  values: Record<string, unknown>;
}

export interface UpdateRowsReport {
  inserted: number;
  updated: number;
  deleted: number;
  failedIndex: number;
  failedOp: string;
  failedError?: ErrorInfo;
}

export interface ValueCount {
  value: string;
  count: number;
}

// EXPLAIN。
export interface ExplainNode {
  nodeType: string;
  relation?: string;
  alias?: string;
  actualTotalTimeMs?: number;
  actualRows?: number;
  actualLoops?: number;
  planRows?: number;
  planWidth?: number;
  totalCost?: number;
  actualStartupTimeMs?: number;
  filter?: string;
  indexCond?: string;
  joinFilter?: string;
  hashCond?: string;
  sortKey?: string[];
  sortMethod?: string;
  sharedHitBlocks?: number;
  sharedReadBlocks?: number;
  selfTimeMs?: number;
  rowDeviation?: number;
  children?: ExplainNode[];
}

export interface ExplainRoot {
  root: ExplainNode;
  planningTimeMs?: number;
  executionTimeMs?: number;
  analyzed: boolean;
  totalRootTimeMs: number;
}

// 导入/导出对话框预设（由树/网格/结果面板发起）。
export interface TransferPreset {
  direction: 'import' | 'export';
  format: 'sql' | 'csv';
  connId?: string;
  database?: string;
  schema?: string;
  table?: string;
  source?: 'table' | 'grid' | 'result' | 'query';
  sql?: string;
  filters?: GridFilter[];
  where?: string;
  orderBy?: string;
}

// 文件对话框过滤器。
export interface FileFilter {
  name: string;
  pattern: string;
}

// 角色与权限（只读）。
export interface RoleInfo {
  name: string;
  login: boolean;
  superuser: boolean;
  createDb: boolean;
  createRole: boolean;
  inherit: boolean;
  replication: boolean;
  bypassRls: boolean;
  connLimit: number;
  validUntil?: string;
  memberOf: string[];
}

export interface GrantInfo {
  scope: string;
  objectType: string;
  schema?: string;
  name: string;
  args?: string;
  owner: string;
  grantee: string;
  grantor?: string;
  privilege: string;
  grantable: boolean;
  source: string;
}

export interface GrantFilter {
  scope: string;
  search?: string;
  includeDefault: boolean;
  offset: number;
  limit: number;
}

export interface GrantPage {
  items: GrantInfo[];
  hasMore: boolean;
}

export interface PermissionSummary {
  currentUser: string;
  sessionUser: string;
  currentRoles: string[];
  databaseOwner: string;
}

// CSV 导出。
export interface CsvExportOptions {
  delimiter: string;
  header: boolean;
  bom: boolean;
  nullText: string;
  formulaSafe: boolean;
}

export interface CsvExportRequest {
  connId: string;
  database: string;
  schema?: string;
  table?: string;
  sql?: string;
  filters?: GridFilter[];
  where?: string;
  orderBy?: string;
  filePath: string;
  options: CsvExportOptions;
}

// CSV 导入。
export interface CsvColumnMapping {
  csvHeader?: string;
  csvIndex: number;
  column: string;
}

export interface CsvImportOptions {
  delimiter: string;
  header: boolean;
  encoding: string;
  emptyAsNull: boolean;
  batchSize: number;
  mode: string;
  columns?: CsvColumnMapping[];
  lazyQuotes?: boolean;
}

export interface CsvImportRequest {
  connId: string;
  database: string;
  schema: string;
  table: string;
  filePath: string;
  options: CsvImportOptions;
}

export interface CsvPreviewRequest {
  connId: string;
  database: string;
  schema: string;
  table: string;
  filePath: string;
  header: boolean;
  encoding?: string;
  delimiter?: string;
  lazyQuotes?: boolean;
}

export interface CsvPreview {
  encoding: string;
  delimiter: string;
  headers: string[];
  samples: string[][];
  rowsRead: number;
  sizeBytes: number;
  columns: ColumnInfo[];
}

export interface CsvRowError {
  row: number;
  line?: number;
  column?: string;
  message: string;
  code?: string;
}

export interface CsvImportReport {
  total: number;
  success: number;
  failed: number;
  durationMs: number;
  hasError: boolean;
  errors?: CsvRowError[];
}

// 导出/导入。
export type ExportMode = 'both' | 'schema' | 'data';

export interface ExportOptions {
  includeCreateTable: boolean;
  batchRows: number;
  mode?: ExportMode;
}

export interface ExportObject {
  schema: string;
  name: string;
  type: string;
}

export interface ExportRequest {
  connId: string;
  database: string;
  schema?: string;
  table?: string;
  objects?: ExportObject[];
  wholeDatabase?: boolean;
  sql?: string;
  targetTable?: string;
  filePath: string;
  options: ExportOptions;
}

export interface ImportReport {
  total: number;
  success: number;
  failed: number;
  durationMs: number;
  hasError: boolean;
  errStmtIdx: number;
  errLine: number;
  errMsg?: string;
  errKind?: string;
  errSqlSnippet?: string;
}

export interface ImportPreview {
  statements: number;
  samples: string[];
}

export interface ExportProgressEvent {
  phase: string;
  current: number;
  total: number;
  done: boolean;
  error?: string;
  connId: string;
  database: string;
}

// 设置。
export interface Settings {
  theme: string; // light/dark/system
  pageSize: number;
  maxRows: number;
  fontFamily: string;
  fontSize: number;
  showSystemSchemas: boolean;
  dangerConfirm: boolean;
  editorWordWrap: boolean;
  checkUpdateOnStart: boolean;
  execScope: string;
}

// 草稿。
export interface DraftTab {
  id: string;
  title: string;
  connId?: string;
  database?: string;
  content: string;
  active?: boolean;
  order: number;
}
