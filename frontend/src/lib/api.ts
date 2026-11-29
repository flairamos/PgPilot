// API 封装层：统一错误处理与调用入口。
// 底层为 Wails 自动生成的绑定（frontend/bindings，勿手改）。
import * as connService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/connectionservice';
import * as treeService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/treeservice';
import * as sessionService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/sessionservice';
import * as historyService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/historyservice';
import * as exportService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/exportservice';
import * as csvService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/csvservice';
import * as schemaService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/schemaservice';
import * as dialogService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/dialogservice';
import * as permissionService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/permissionservice';
import * as appService from '../../bindings/github.com/pgpilot/pgpilot/internal/app/app.js';
import type {
  BrowseRequest, BrowseResult, CompletionMeta, ConnInput, ConnView, ExportObject,
  GrantFilter, GrantPage, PermissionSummary, RoleInfo,
  CsvExportRequest, CsvImportRequest, CsvImportReport, CsvPreview, CsvPreviewRequest,
  DatabaseInfo, DatabaseProperties, DraftTab, ExecRequest,
  ExecResultSummary, ExplainRoot, ExportRequest, FileFilter,
  GridFilter, HistoryEntry, ImportPreview, ImportReport, RiskCheckResult,
  PageQueryRequest, PageQueryResult, SearchObject, SessionInfo, Settings, TableChangePreview,
  TableChangeReport, TableChangeRequest,
  TableStructure, TestResult, TypeInfo, ValueCount,
} from './types';

// 统一错误提取：Wails 服务错误以字符串拒绝。
export function errText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (typeof e === 'string') return e;
  try {
    return JSON.stringify(e);
  } catch {
    return String(e);
  }
}

export const api = {
  // 连接管理
  listConns: (): Promise<ConnView[]> => connService.List() as unknown as Promise<ConnView[]>,
  groups: (): Promise<string[]> => connService.Groups() as unknown as Promise<string[]>,
  createGroup: (name: string): Promise<void> => connService.CreateGroup(name),
  saveConn: (input: ConnInput): Promise<ConnView> =>
    connService.Save(normalizeConnInput(input) as never) as unknown as Promise<ConnView>,
  deleteConn: (id: string, clearSecret: boolean): Promise<void> =>
    connService.Delete(id, clearSecret),
  duplicateConn: (id: string, newName: string): Promise<ConnView> =>
    connService.Duplicate(id, newName) as unknown as Promise<ConnView>,
  moveToGroup: (id: string, group: string): Promise<void> => connService.MoveToGroup(id, group),
  renameGroup: (from: string, to: string): Promise<void> => connService.RenameGroup(from, to),
  deleteGroup: (name: string): Promise<void> => connService.DeleteGroup(name),
  reorderConns: (ids: string[]): Promise<void> => connService.Reorder(ids),
  testConn: (input: ConnInput): Promise<TestResult> =>
    connService.Test(normalizeConnInput(input) as never) as unknown as Promise<TestResult>,
  connect: (id: string): Promise<DatabaseInfo[]> => connService.Connect(id) as unknown as Promise<DatabaseInfo[]>,
  connectWithPassword: (id: string, password: string): Promise<DatabaseInfo[]> =>
    connService.ConnectWithPassword(id, password) as unknown as Promise<DatabaseInfo[]>,
  savePassword: (id: string, password: string): Promise<void> =>
    connService.SavePassword(id, password),
  isOpen: (id: string): Promise<boolean> => connService.IsOpen(id),
  disconnect: (id: string): Promise<void> => connService.Disconnect(id),
  openDatabase: (id: string, database: string): Promise<void> => connService.OpenDatabase(id, database),
  closeDatabase: (id: string, database: string): Promise<void> => connService.CloseDatabase(id, database),
  hasCredential: (id: string): Promise<boolean> => connService.HasCredential(id),

  queryPage: (req: PageQueryRequest): Promise<PageQueryResult> =>
    sessionService.QueryPage(req as never) as unknown as Promise<PageQueryResult>,

  // 表结构设计（M9）
  schemaStructure: (connId: string, db: string, schema: string, table: string): Promise<TableStructure> =>
    schemaService.Structure(connId, db, schema, table) as unknown as Promise<TableStructure>,
  previewTableChanges: (connId: string, db: string, req: TableChangeRequest): Promise<TableChangePreview> =>
    schemaService.PreviewTableChanges(connId, db, req as never) as unknown as Promise<TableChangePreview>,
  applyTableChanges: (connId: string, db: string, req: TableChangeRequest): Promise<TableChangeReport> =>
    schemaService.ApplyTableChanges(connId, db, req as never) as unknown as Promise<TableChangeReport>,
  databaseProperties: (connId: string, db: string): Promise<DatabaseProperties> =>
    schemaService.DatabaseProperties(connId, db) as unknown as Promise<DatabaseProperties>,
  listTypes: (connId: string, db: string): Promise<TypeInfo[]> =>
    schemaService.ListTypes(connId, db) as unknown as Promise<TypeInfo[]>,

  // 对象树
  schemas: (connId: string, db: string): Promise<string[]> =>
    treeService.Schemas(connId, db) as unknown as Promise<string[]>,
  tables: (connId: string, db: string, schema: string) =>
    treeService.Tables(connId, db, schema),
  columns: (connId: string, db: string, schema: string, table: string) =>
    treeService.Columns(connId, db, schema, table),
  indexes: (connId: string, db: string, schema: string, table: string) =>
    treeService.Indexes(connId, db, schema, table),
  constraints: (connId: string, db: string, schema: string, table: string) =>
    treeService.Constraints(connId, db, schema, table),
  sequences: (connId: string, db: string, schema: string) =>
    treeService.Sequences(connId, db, schema),
  functions: (connId: string, db: string, schema: string) =>
    treeService.Functions(connId, db, schema),
  triggers: (connId: string, db: string, schema: string, table: string) =>
    treeService.Triggers(connId, db, schema, table),
  ddl: (connId: string, db: string, schema: string, object: string): Promise<string> =>
    treeService.DDL(connId, db, schema, object),
  generateSQL: (connId: string, db: string, schema: string, table: string, kind: string): Promise<string> =>
    treeService.GenerateSQL(connId, db, schema, table, kind),
  createDatabase: (connId: string, input: { name: string; owner?: string; encoding?: string }): Promise<void> =>
    treeService.CreateDatabase(connId, input as never),
  createSchema: (connId: string, input: { database: string; name: string; owner?: string }): Promise<void> =>
    treeService.CreateSchema(connId, input as never),
  listRoles: (connId: string, db: string): Promise<string[]> =>
    treeService.ListRoles(connId, db) as unknown as Promise<string[]>,
  searchObjects: (connId: string, db: string, pattern: string): Promise<SearchObject[]> =>
    treeService.Search(connId, db, pattern) as unknown as Promise<SearchObject[]>,
  completionMeta: (connId: string, db: string): Promise<CompletionMeta> =>
    treeService.CompletionMeta(connId, db) as unknown as Promise<CompletionMeta>,
  refreshCompletion: (connId: string, db: string): Promise<void> =>
    treeService.RefreshCompletion(connId, db) as unknown as Promise<void>,

  // 会话与执行
  createSession: (connId: string, db: string): Promise<SessionInfo> =>
    sessionService.CreateSession(connId, db) as unknown as Promise<SessionInfo>,
  closeSession: (id: string): Promise<void> => sessionService.CloseSession(id),
  getSession: (id: string): Promise<SessionInfo> =>
    sessionService.GetSession(id) as unknown as Promise<SessionInfo>,
  execSQL: (req: ExecRequest): Promise<ExecResultSummary> =>
    sessionService.ExecSQL(req as never) as unknown as Promise<ExecResultSummary>,
  cancelExec: (id: string): Promise<void> => sessionService.Cancel(id),
  setAutoCommit: (id: string, auto: boolean): Promise<SessionInfo> =>
    sessionService.SetAutoCommit(id, auto) as unknown as Promise<SessionInfo>,
  commit: (id: string): Promise<SessionInfo> =>
    sessionService.Commit(id) as unknown as Promise<SessionInfo>,
  rollback: (id: string): Promise<SessionInfo> =>
    sessionService.Rollback(id) as unknown as Promise<SessionInfo>,
  setSessionTimeout: (id: string, seconds: number): Promise<void> =>
    sessionService.SetTimeout(id, seconds),
  checkDangerous: (sql: string): Promise<RiskCheckResult> =>
    sessionService.CheckDangerous(sql) as unknown as Promise<RiskCheckResult>,
  browseTable: (req: BrowseRequest): Promise<BrowseResult> =>
    sessionService.BrowseTable(req as never) as unknown as Promise<BrowseResult>,
  updateRows: (req: unknown): Promise<{ inserted: number; updated: number; deleted: number; failedIndex: number; failedOp: string; failedError?: unknown }> =>
    sessionService.UpdateRows(req as never) as unknown as Promise<{ inserted: number; updated: number; deleted: number; failedIndex: number; failedOp: string; failedError?: unknown }>,
  distribute: (connId: string, db: string, schema: string, table: string, column: string,
    filters: GridFilter[], where: string): Promise<ValueCount[]> =>
    sessionService.Distribute(connId, db, schema, table, column, filters as never, where) as unknown as Promise<ValueCount[]>,
  explain: (connId: string, db: string, sql: string, analyze: boolean): Promise<ExplainRoot> =>
    sessionService.Explain({ connId, database: db, sql, analyze } as never) as unknown as Promise<ExplainRoot>,
  statementAt: (sql: string, cursorOffset: number): Promise<string> =>
    sessionService.StatementAt(sql, cursorOffset) as unknown as Promise<string>,

  // 历史
  history: (limit: number): Promise<HistoryEntry[]> =>
    historyService.List(limit) as unknown as Promise<HistoryEntry[]>,
  historyEntry: (id: number): Promise<HistoryEntry | null> =>
    historyService.Get(id) as unknown as Promise<HistoryEntry | null>,
  clearHistory: (): Promise<void> => historyService.Clear(),

  // 导出导入
  exportSQL: (req: ExportRequest): Promise<number> => exportService.Export(req as never),
  listExportObjects: (connId: string, database: string): Promise<ExportObject[]> =>
    exportService.ListExportObjects(connId, database) as unknown as Promise<ExportObject[]>,
  permissionSummary: (connId: string, database: string): Promise<PermissionSummary> =>
    permissionService.GetPermissionSummary(connId, database) as unknown as Promise<PermissionSummary>,
  permissionRoles: (connId: string, database: string): Promise<RoleInfo[]> =>
    permissionService.ListRoles(connId, database) as unknown as Promise<RoleInfo[]>,
  listGrants: (connId: string, database: string, filter: GrantFilter): Promise<GrantPage> =>
    permissionService.ListGrants(connId, database, filter as never) as unknown as Promise<GrantPage>,
  previewImport: (path: string): Promise<ImportPreview> =>
    exportService.PreviewImport(path) as unknown as Promise<ImportPreview>,
  importSQL: (req: { connId: string; database: string; filePath: string; mode: string; preview?: boolean }): Promise<ImportReport> =>
    exportService.Import(req as never) as unknown as Promise<ImportReport>,

  // CSV 导入导出
  exportCSV: (req: CsvExportRequest): Promise<{ rows: number }> =>
    csvService.ExportCSV(req as never) as unknown as Promise<{ rows: number }>,
  previewCSV: (req: CsvPreviewRequest): Promise<CsvPreview> =>
    csvService.PreviewCSV(req as never) as unknown as Promise<CsvPreview>,
  importCSV: (req: CsvImportRequest): Promise<CsvImportReport> =>
    csvService.ImportCSV(req as never) as unknown as Promise<CsvImportReport>,

  // 对话框
  openFileDialog: (title: string, filters: FileFilter[] = []): Promise<string> =>
    dialogService.OpenFileDialog(title, filters as never) as unknown as Promise<string>,
  saveFileDialog: (title: string, defaultName: string, filters: FileFilter[] = []): Promise<string> =>
    dialogService.SaveFileDialog(title, defaultName, filters as never) as unknown as Promise<string>,
  selectDirectory: (title: string): Promise<string> =>
    dialogService.SelectDirectoryDialog(title) as unknown as Promise<string>,

  // 应用
  settings: (): Promise<Settings> => appService.GetSettings() as unknown as Promise<Settings>,
  saveSettings: (s: Settings): Promise<Settings> =>
    appService.SaveSettings(s) as unknown as Promise<Settings>,
  formatSQL: (sql: string): Promise<string> => appService.FormatSQL(sql),
  saveDrafts: (tabs: DraftTab[]): Promise<void> => appService.SaveDrafts(tabs as never),
  loadDrafts: (): Promise<DraftTab[]> => appService.LoadDrafts() as unknown as Promise<DraftTab[]>,
};

function normalizeConnInput(input: ConnInput): unknown {
  return {
    ...input,
    sshCredentials: input.sshCredentials ?? {},
  };
}
