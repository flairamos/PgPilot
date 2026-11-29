#!/usr/bin/env python3
"""PgPilot E2E：经 Wails server HTTP 绑定层驱动全部服务（与前端同一条 IPC 路径）。"""
import csv
import json
import os
import subprocess
import sys
import time
import urllib.request

BASE = os.getenv("PGPILOT_E2E_BASE", "http://127.0.0.1:8080") + "/wails/runtime"
CID = "e2e-client"

PASS = 0
FAIL = 0


def call(service_file, func, method_id, args=None):
    """调用绑定方法（methodID 与生成的绑定文件一致）。"""
    body = {
        "object": 0,
        "method": 0,
        "args": {"call-id": f"call-{time.time_ns()}", "methodID": method_id, "args": args or []},
    }
    req = urllib.request.Request(
        BASE,
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json", "x-wails-client-id": CID},
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            raw = resp.read().decode()
    except urllib.error.HTTPError as e:
        raw = e.read().decode()  # 服务端错误以 422 + 文本返回
    try:
        return json.loads(raw)
    except json.JSONDecodeError:
        return raw


def check(name, cond, detail=""):
    global PASS, FAIL
    if cond:
        PASS += 1
        print(f"  ✓ {name}")
    else:
        FAIL += 1
        print(f"  ✗ {name} {detail}")


def method_id_of(service, fn):
    """从生成绑定文件提取 methodID。"""
    import re
    path = f"frontend/bindings/github.com/pgpilot/pgpilot/internal/app/{service}.js"
    src = open(path).read()
    m = re.search(rf"export function {fn}\([^)]*\) \{{\s*return \$Call\.ByID\((\d+)", src)
    if not m:
        raise RuntimeError(f"method {fn} not found in {service}")
    return int(m.group(1))


def main():
    print("== PgPilot E2E（HTTP 绑定层）==")

    # ---- 连接管理 ----
    mid = lambda s, f: method_id_of(s, f)

    conns = call("connectionservice", "List", mid("connectionservice", "List"))
    if isinstance(conns, list) and conns:
        for c in conns:  # 清理上次运行的残留
            call("connectionservice", "Delete", mid("connectionservice", "Delete"), [c["id"], True])
        conns = call("connectionservice", "List", mid("connectionservice", "List"))
    check("List 初始为空", conns == [], str(conns))

    save_id = mid("connectionservice", "Save")
    saved = call("connectionservice", "Save", save_id, [{
        "name": "e2e-local", "group": "测试组", "color": "blue",
        "host": "127.0.0.1", "port": 15432, "database": "postgres",
        "user": "pgpilot", "sslMode": "disable",
        "ssh": {"enabled": False, "host": "", "port": 22, "user": "", "authType": "password",
                "privateKeyPath": "", "hasPassword": False, "hasPassphrase": False},
        "sshCredentials": {},
        "poolSize": 5, "connectTimeoutSecs": 5, "queryTimeoutSecs": 0,
        "savePassword": False, "comment": "E2E 连接",
    }])
    conn_id = saved["id"] if isinstance(saved, dict) else None
    check("Save 新建连接", bool(conn_id), str(saved))
    check("Save 规范化默认值", saved.get("port") == 15432 and saved.get("sslMode") == "disable", str(saved))

    tr = call("connectionservice", "Test", mid("connectionservice", "Test"), [saved])
    check("Test 连接成功", tr.get("success") is True and "PostgreSQL" in (tr.get("serverVersion") or ""), str(tr))

    # 错误分类：错误端口 → 网络错误
    bad = dict(saved, port=15999)
    tr_bad = call("connectionservice", "Test", mid("connectionservice", "Test"), [bad])
    check("Test 网络失败被分类", tr_bad.get("success") is False, str(tr_bad))

    # ---- 连接 + 库列表 ----
    dbs = call("connectionservice", "Connect", mid("connectionservice", "Connect"), [conn_id])
    names = [d["name"] for d in dbs] if isinstance(dbs, list) else []
    check("Connect 返回库列表", "postgres" in names and "template0" not in names, str(names))
    check("Connect 返回库大小", any(d.get("size") for d in dbs), str(dbs)[:200])

    dbs_pw = call("connectionservice", "ConnectWithPassword", mid("connectionservice", "ConnectWithPassword"),
                  [conn_id, "pgpilot"])
    check("ConnectWithPassword", isinstance(dbs_pw, list) and "postgres" in [d["name"] for d in dbs_pw], str(dbs_pw)[:200])

    sp = call("connectionservice", "SavePassword", mid("connectionservice", "SavePassword"), [conn_id, "pgpilot"])
    check("SavePassword", sp in (None, {}, ""), str(sp))
    check("保存密码后 HasCredential", call("connectionservice", "HasCredential",
                                            mid("connectionservice", "HasCredential"), [conn_id]) is True)

    od = call("connectionservice", "OpenDatabase", mid("connectionservice", "OpenDatabase"), [conn_id, "postgres"])
    check("OpenDatabase", od in (None, {}, ""), str(od))

    # ---- 对象树 ----
    schemas = call("treeservice", "Schemas", mid("treeservice", "Schemas"), [conn_id, "postgres"])
    check("Schemas 含 public", isinstance(schemas, list) and "public" in schemas, str(schemas))
    check("Schemas 隐藏系统库", "pg_catalog" not in schemas and "information_schema" not in schemas, str(schemas))

    # fixture 未建 → tables 应为空但不报错
    tables = call("treeservice", "Tables", mid("treeservice", "Tables"), [conn_id, "postgres", "public"])
    check("Tables 返回列表", isinstance(tables, list), str(tables))

    # 建测试对象（经 SQL）
    sid = call("sessionservice", "CreateSession", mid("sessionservice", "CreateSession"), [conn_id, "postgres"])["id"]
    setup_sql = """
    DROP TABLE IF EXISTS e2e_users CASCADE;
    CREATE TABLE e2e_users (id bigint PRIMARY KEY, name text NOT NULL, email text UNIQUE, note text);
    COMMENT ON TABLE e2e_users IS 'E2E 表';
    INSERT INTO e2e_users VALUES (1,'alice','a@x.com','row1'), (2,'bob',NULL,'row2');
    DROP ROLE IF EXISTS e2e_perm_role;
    CREATE ROLE e2e_perm_role NOLOGIN;
    GRANT SELECT ON e2e_users TO e2e_perm_role;
    """
    r = call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
             [{"sessionId": sid, "sql": setup_sql, "maxRows": 100}])
    check("ExecSQL 建表", isinstance(r, dict) and r.get("errorCount") == 0, str(r))

    tables = call("treeservice", "Tables", mid("treeservice", "Tables"), [conn_id, "postgres", "public"])
    e2e = [t for t in tables if t["name"] == "e2e_users"]
    check("Tables 含 e2e_users", len(e2e) == 1 and e2e[0]["comment"] == "E2E 表", str(e2e))

    cols = call("treeservice", "Columns", mid("treeservice", "Columns"), [conn_id, "postgres", "public", "e2e_users"])
    check("Columns 含主键标记", any(c.get("isPk") for c in cols), str(cols))

    cm = call("treeservice", "CompletionMeta", mid("treeservice", "CompletionMeta"), [conn_id, "postgres"])
    cm_tables = cm.get("tables", []) if isinstance(cm, dict) else []
    e2e_cm = next((t for t in cm_tables if t.get("name") == "e2e_users"), None)
    check("CompletionMeta 含表与列",
          bool(e2e_cm) and any(c.get("name") == "id" for c in e2e_cm.get("columns", [])),
          str(cm)[:300])
    call("treeservice", "RefreshCompletion", mid("treeservice", "RefreshCompletion"), [conn_id, "postgres"])

    ddl = call("treeservice", "DDL", mid("treeservice", "DDL"), [conn_id, "postgres", "public", "e2e_users"])
    check("DDL 生成", 'CREATE TABLE "public"."e2e_users"' in ddl and "COMMENT ON TABLE" in ddl, ddl[:120])

    gsql = call("treeservice", "GenerateSQL", mid("treeservice", "GenerateSQL"),
                [conn_id, "postgres", "public", "e2e_users", "select"])
    check("GenerateSQL SELECT", "SELECT" in gsql and "FROM" in gsql, gsql)

    # ---- 执行管线（多语句 + 事件） ----
    r = call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
             [{"sessionId": sid, "sql": "SELECT 1 AS a;\nSELECT 'x;y' AS b;\nSELECT * FROM e2e_users ORDER BY id;", "maxRows": 100}])
    check("多语句执行", isinstance(r, dict) and r.get("statementCount") == 3, str(r))

    sa = call("sessionservice", "StatementAt", mid("sessionservice", "StatementAt"),
              ["SELECT 1;\nSELECT 2;", 11])
    check("StatementAt 定位当前语句", sa == "SELECT 2", repr(sa))

    ex_bad = call("sessionservice", "Explain", mid("sessionservice", "Explain"),
                  [{"connId": conn_id, "database": "postgres", "sql": "SELECT 1; SELECT 2", "analyze": False}])
    check("Explain 拒绝多语句", "单条语句" in str(ex_bad), str(ex_bad)[:160])

    hist = call("historyservice", "List", mid("historyservice", "List"), [5])
    check("历史已记录", isinstance(hist, list) and len(hist) >= 2 and any("SELECT 1 AS a" in h["sql"] for h in hist), str(hist)[:200])

    big_sql = "SELECT '" + ("x" * 5000) + "' AS big_value"
    call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
         [{"sessionId": sid, "sql": big_sql, "maxRows": 1}])
    hist_big = call("historyservice", "List", mid("historyservice", "List"), [10])
    big_entry = next((h for h in (hist_big or []) if h.get("truncated") is True), None)
    check("历史列表返回 SQL 预览", big_entry is not None and len(big_entry.get("sql", "")) <= 512,
          str(big_entry)[:200])
    if big_entry:
        full_entry = call("historyservice", "Get", mid("historyservice", "Get"), [big_entry["id"]])
        check("历史完整 SQL 按需读取", isinstance(full_entry, dict)
              and len(full_entry.get("sql", "")) > 5000, str(full_entry)[:120])

    # 危险 SQL
    risk = call("sessionservice", "CheckDangerous", mid("sessionservice", "CheckDangerous"), ["UPDATE e2e_users SET name='x'"])
    check("危险 SQL 检测", risk.get("safe") is False and risk["risks"][0]["kind"] == "update_no_where", str(risk))
    risk2 = call("sessionservice", "CheckDangerous", mid("sessionservice", "CheckDangerous"),
                 ["UPDATE e2e_users SET name='x' WHERE id=1"])
    check("带 WHERE 不告警", risk2.get("safe") is True, str(risk2))

    # 事务
    sinfo = call("sessionservice", "SetAutoCommit", mid("sessionservice", "SetAutoCommit"), [sid, False])
    check("切手动事务", sinfo.get("autoCommit") is False, str(sinfo))
    tx_exec = call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
                   [{"sessionId": sid, "sql": "INSERT INTO e2e_users VALUES (99,'tx','tx@x',NULL)", "maxRows": 10}])
    check("ExecSQL 返回事务状态", tx_exec.get("inTx") is True and tx_exec.get("autoCommit") is False, str(tx_exec)[:160])
    sinfo = call("sessionservice", "GetSession", mid("sessionservice", "GetSession"), [sid])
    check("InTx 标记", sinfo.get("inTx") is True, str(sinfo))
    blocked = call("sessionservice", "SetAutoCommit", mid("sessionservice", "SetAutoCommit"), [sid, True])
    check("事务中切自动提交被拒", "未提交" in str(blocked), str(blocked))
    sinfo = call("sessionservice", "Rollback", mid("sessionservice", "Rollback"), [sid])
    check("Rollback", sinfo.get("inTx") is False, str(sinfo))
    sinfo = call("sessionservice", "SetAutoCommit", mid("sessionservice", "SetAutoCommit"), [sid, True])
    check("回滚后可切自动提交", sinfo.get("autoCommit") is True, str(sinfo))

    # ---- 网格 ----
    br = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
              [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_users",
                "filters": [{"column": "name", "op": "eq", "value": "alice"}], "offset": 0, "limit": 100}])
    check("BrowseTable 过滤", br.get("total") == 1 and br.get("editable") is True, str(br)[:200])
    check("BrowseTable 列类型", br["columns"][0]["dataType"] == "bigint", str(br["columns"]))

    upd = call("sessionservice", "UpdateRows", mid("sessionservice", "UpdateRows"),
               [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_users",
                 "updates": [{"key": {"values": {"id": "1"}}, "column": "name", "value": "alice-e2e"}],
                 "deletes": [{"values": {"id": "2"}}], "inserts": [{"values": {"id": "3", "name": "carol", "email": None, "note": None}}]}])
    check("UpdateRows", upd.get("updated") == 1 and upd.get("inserted") == 1 and upd.get("deleted") == 1, str(upd))

    # 分页总数：首页 count，翻页不 count 且复用前端缓存
    call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
         [{"sessionId": sid, "sql":
           "DROP TABLE IF EXISTS e2e_pages; CREATE TABLE e2e_pages(id int PRIMARY KEY); "
           "INSERT INTO e2e_pages SELECT generate_series(1,2500);", "maxRows": 10}])
    page0 = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
                 [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_pages",
                   "offset": 0, "limit": 1000, "count": True}])
    check("分页首页统计总数", page0.get("total") == 2500 and page0.get("totalCounted") is True, str(page0)[:150])
    check("无排序时默认主键稳定分页", page0["rows"][0][0] == "1", str(page0["rows"][:1]))
    page1 = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
                 [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_pages",
                   "offset": 1000, "limit": 1000, "count": False}])
    check("翻页不重复统计", page1.get("totalCounted") is False and len(page1.get("rows", [])) == 1000
          and page1["rows"][0][0] == "1001", str(page1)[:150])

    # 无主键只读
    call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
         [{"sessionId": sid, "sql": "DROP TABLE IF EXISTS e2e_nopk; CREATE TABLE e2e_nopk(a int); INSERT INTO e2e_nopk VALUES (1)", "maxRows": 10}])
    br2 = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
               [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_nopk",
                 "offset": 0, "limit": 100}])
    check("无主键只读", br2.get("editable") is False, str(br2))
    gsql_nopk = call("treeservice", "GenerateSQL", mid("treeservice", "GenerateSQL"),
                     [conn_id, "postgres", "public", "e2e_nopk", "update"])
    check("GenerateSQL 无主键拒绝", "没有主键" in str(gsql_nopk), str(gsql_nopk)[:160])

    # 排序防注入
    bad_order = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
                     [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_users",
                       "orderBy": "id; DROP TABLE e2e_users", "offset": 0, "limit": 10}])
    check("ORDER BY 防注入", "不存在" in str(bad_order) or "不合法" in str(bad_order), str(bad_order)[:100])

    # 值分布
    dist = call("sessionservice", "Distribute", mid("sessionservice", "Distribute"),
                [conn_id, "postgres", "public", "e2e_users", "name", [], ""])
    check("值分布 TopN", isinstance(dist, list) and len(dist) >= 1, str(dist)[:120])

    # ---- EXPLAIN ----
    ex = call("sessionservice", "Explain", mid("sessionservice", "Explain"),
              [{"connId": conn_id, "database": "postgres", "sql": "SELECT * FROM e2e_users WHERE id > 0", "analyze": True}])
    check("EXPLAIN 树", isinstance(ex, dict) and ex.get("analyzed") is True and ex.get("root", {}).get("nodeType"), str(ex)[:150])

    # ---- 格式化 ----
    fmt = call("app", "FormatSQL", method_id_of("app", "FormatSQL"), ["select a,b from t where x=1"])
    check("FormatSQL", "SELECT" in fmt and "\nFROM" in fmt, repr(fmt))

    # ---- 草稿 ----
    ld = call("app", "SaveDrafts", method_id_of("app", "SaveDrafts"),
              [[{"id": "t1", "title": "草稿", "connId": conn_id, "database": "postgres",
                 "content": "SELECT 'draft';", "active": True, "order": 0}]])
    check("SaveDrafts", ld in (None, {}, ""), str(ld))
    ld = call("app", "LoadDrafts", method_id_of("app", "LoadDrafts"), [])
    check("LoadDrafts 往返", isinstance(ld, list) and len(ld) == 1 and ld[0]["content"] == "SELECT 'draft';", str(ld)[:150])

    # ---- 设置 ----
    st = call("app", "GetSettings", method_id_of("app", "GetSettings"), [])
    check("GetSettings 可读取", st.get("pageSize", 0) >= 100 and st.get("theme") in ("light", "dark", "system"), str(st))
    st2 = call("app", "SaveSettings", method_id_of("app", "SaveSettings"), [dict(st, theme="dark", pageSize=500)])
    check("SaveSettings", st2.get("theme") == "dark" and st2.get("pageSize") == 500, str(st2))
    st3 = call("app", "GetSettings", method_id_of("app", "GetSettings"), [])
    check("设置已持久化", st3.get("theme") == "dark", str(st3))
    st_sys = call("app", "SaveSettings", method_id_of("app", "SaveSettings"),
                  [dict(st3, showSystemSchemas=True)])
    schemas_sys = call("treeservice", "Schemas", mid("treeservice", "Schemas"), [conn_id, "postgres"])
    check("显示系统 Schema 设置生效", "pg_catalog" in (schemas_sys or []), str(schemas_sys)[:200])
    call("app", "SaveSettings", method_id_of("app", "SaveSettings"),
         [dict(st_sys, showSystemSchemas=False)])

    # ---- 文件对话框服务（server 模式下无原生窗口，调用应返回空串而不是报错） ----
    dir_pick = call("dialogservice", "SelectDirectoryDialog", mid("dialogservice", "SelectDirectoryDialog"),
                    ["选择保存文件夹"])
    check("SelectDirectoryDialog 可调用", isinstance(dir_pick, str)
          or "server mode" in str(dir_pick), repr(dir_pick))

    # ---- 导出/导入（经服务，文件对话框在 UI 层） ----
    exp_path = "/tmp/pgpilot_e2e_export.sql"
    exp = call("exportservice", "Export", mid("exportservice", "Export"),
               [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_users",
                 "filePath": exp_path, "options": {"includeCreateTable": True, "batchRows": 2}}])
    check("Export 成功", exp == 0 or exp is None, str(exp))
    content = open(exp_path, encoding="utf-8").read()
    check("导出内容含 INSERT+列名+事务", "INSERT INTO" in content and "BEGIN;" in content and '"id"' in content, content[:200])

    schema_path = "/tmp/pgpilot_e2e_schema.sql"
    call("exportservice", "Export", mid("exportservice", "Export"),
         [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_users",
           "filePath": schema_path, "options": {"batchRows": 2, "mode": "schema"}}])
    schema_text = open(schema_path, encoding="utf-8").read() if os.path.exists(schema_path) else ""
    check("单表仅结构导出", "CREATE TABLE" in schema_text and "INSERT INTO" not in schema_text, schema_text[:200])

    data_path = "/tmp/pgpilot_e2e_data.sql"
    call("exportservice", "Export", mid("exportservice", "Export"),
         [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_users",
           "filePath": data_path, "options": {"batchRows": 2, "mode": "data"}}])
    data_text = open(data_path, encoding="utf-8").read() if os.path.exists(data_path) else ""
    check("单表仅数据导出", "INSERT INTO" in data_text and "CREATE TABLE" not in data_text
          and "BEGIN;" not in data_text, data_text[:200])

    # 导入预览
    pv = call("exportservice", "PreviewImport", mid("exportservice", "PreviewImport"), [exp_path])
    check("PreviewImport 语句统计", pv.get("statements", 0) >= 2, str(pv))

    # 导入到同一库会冲突（对象已存在）→ 用逐语句模式验证错误报告能力
    imp = call("exportservice", "Import", mid("exportservice", "Import"),
               [{"connId": conn_id, "database": "postgres", "filePath": exp_path, "mode": "per"}])
    check("Import 逐语句报告失败数", isinstance(imp, dict) and imp.get("failed", 0) >= 1 and imp.get("hasError") is True, str(imp)[:200])

    # ---- CSV 导出/预览/导入 ----
    call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
         [{"sessionId": sid, "sql":
           "DROP TABLE IF EXISTS e2e_csv; CREATE TABLE e2e_csv(id int PRIMARY KEY, name text, note text); "
           "INSERT INTO e2e_csv VALUES (1,'a','x'),(2,'b',NULL);", "maxRows": 10}])

    csv_path = "/tmp/pgpilot_e2e.csv"
    csv_exp = call("csvservice", "ExportCSV", mid("csvservice", "ExportCSV"),
                   [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                     "filePath": csv_path,
                     "options": {"delimiter": ",", "header": True, "bom": True,
                                 "nullText": "NULL", "formulaSafe": False}}])
    check("CSV 导出成功", isinstance(csv_exp, dict) and csv_exp.get("rows") == 2, str(csv_exp))
    raw = open(csv_path, "rb").read()
    text = raw.decode("utf-8-sig")
    check("CSV 导出 BOM", raw.startswith(b"\xef\xbb\xbf"), repr(raw[:8]))
    check("CSV 导出表头与 NULL", "id,name,note" in text and "NULL" in text, text[:200])

    import_path = "/tmp/pgpilot_e2e_import.csv"
    with open(import_path, "w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        w.writerow(["id", "name", "note"])
        w.writerow([10, "张三", "hello"])
        w.writerow([11, "李,四", "line1\nline2"])

    pv_csv = call("csvservice", "PreviewCSV", mid("csvservice", "PreviewCSV"),
                  [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                    "filePath": import_path, "header": True}])
    check("CSV 预览编码/分隔符", pv_csv.get("encoding") == "utf-8" and pv_csv.get("delimiter") == ",", str(pv_csv)[:200])
    check("CSV 预览表头/目标列",
          pv_csv.get("headers") == ["id", "name", "note"] and any(c.get("name") == "name" for c in pv_csv.get("columns", [])),
          str(pv_csv)[:200])

    imp_csv = call("csvservice", "ImportCSV", mid("csvservice", "ImportCSV"),
                   [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                     "filePath": import_path,
                     "options": {"delimiter": ",", "header": True, "encoding": "utf-8",
                                 "emptyAsNull": True, "batchSize": 100, "mode": "single",
                                 "columns": [
                                     {"csvHeader": "id", "csvIndex": 0, "column": "id"},
                                     {"csvHeader": "name", "csvIndex": 1, "column": "name"},
                                     {"csvHeader": "note", "csvIndex": 2, "column": "note"},
                                 ]}}])
    check("CSV 导入成功", imp_csv.get("success") == 2 and imp_csv.get("failed") == 0, str(imp_csv)[:200])

    br_csv = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
                  [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                    "filters": [{"column": "id", "op": "ge", "value": "10"}], "offset": 0, "limit": 100}])
    check("CSV 导入后行数", br_csv.get("total") == 2, str(br_csv)[:200])

    # 单事务模式：类型错误整体回滚。
    bad_path = "/tmp/pgpilot_e2e_bad.csv"
    with open(bad_path, "w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        w.writerow(["id", "name"])
        w.writerow(["not-an-int", "x"])
    bad = call("csvservice", "ImportCSV", mid("csvservice", "ImportCSV"),
               [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                 "filePath": bad_path,
                 "options": {"delimiter": ",", "header": True, "encoding": "utf-8",
                             "emptyAsNull": True, "batchSize": 100, "mode": "single"}}])
    check("CSV 单事务错误回滚", bad.get("success") == 0 and bad.get("failed") == 1 and bad.get("hasError") is True,
          str(bad)[:200])
    br_csv = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
                  [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                    "filters": [{"column": "id", "op": "ge", "value": "10"}], "offset": 0, "limit": 100}])
    check("CSV 失败不落库", br_csv.get("total") == 2, str(br_csv)[:150])

    # 批模式：坏行跳过，好行保留。
    batch_path = "/tmp/pgpilot_e2e_batch.csv"
    with open(batch_path, "w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        w.writerow(["id", "name"])
        w.writerow([20, "ok"])
        w.writerow(["bad", "nope"])
        w.writerow([21, "ok2"])
    batch = call("csvservice", "ImportCSV", mid("csvservice", "ImportCSV"),
                 [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                   "filePath": batch_path,
                   "options": {"delimiter": ",", "header": True, "encoding": "utf-8",
                               "emptyAsNull": True, "batchSize": 1, "mode": "batch"}}])
    check("CSV 批模式继续执行", batch.get("success") == 2 and batch.get("failed") == 1 and batch.get("hasError") is True,
          str(batch)[:200])

    # GBK 编码自动探测。
    gbk_path = "/tmp/pgpilot_e2e_gbk.csv"
    with open(gbk_path, "wb") as f:
        f.write("id,name\n30,中文\n".encode("gbk"))
    pv_gbk = call("csvservice", "PreviewCSV", mid("csvservice", "PreviewCSV"),
                  [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                    "filePath": gbk_path, "header": True}])
    check("CSV GBK 自动探测", pv_gbk.get("encoding") == "gbk", str(pv_gbk)[:120])
    imp_gbk = call("csvservice", "ImportCSV", mid("csvservice", "ImportCSV"),
                   [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_csv",
                     "filePath": gbk_path,
                     "options": {"delimiter": ",", "header": True, "encoding": "auto",
                                 "emptyAsNull": True, "batchSize": 100, "mode": "single"}}])
    check("CSV GBK 导入", imp_gbk.get("success") == 1, str(imp_gbk)[:160])

    # 查询结果导出。
    q_path = "/tmp/pgpilot_e2e_query.csv"
    q_exp = call("csvservice", "ExportCSV", mid("csvservice", "ExportCSV"),
                 [{"connId": conn_id, "database": "postgres",
                   "sql": "SELECT id, name FROM e2e_csv WHERE id < 30 ORDER BY id",
                   "filePath": q_path,
                   "options": {"delimiter": ",", "header": True, "bom": False,
                               "nullText": "", "formulaSafe": False}}])
    check("CSV 查询导出", isinstance(q_exp, dict) and q_exp.get("rows", 0) >= 4, str(q_exp))
    q_text = open(q_path, encoding="utf-8").read()
    check("CSV 查询导出表头", q_text.startswith("id,name"), q_text[:80])

    # 剪贴板族（前端能力，此处验证数据 API 已覆盖）

    # ---- M9 表结构设计 ----
    st = call("schemaservice", "Structure", mid("schemaservice", "Structure"),
              [conn_id, "postgres", "public", "e2e_users"])
    check("Schema Structure", isinstance(st, dict) and len(st.get("columns") or []) == 4
          and st.get("columns")[0].get("isPk") is True and st.get("editable") is True, str(st)[:300])

    call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
         [{"sessionId": sid, "sql": "CREATE OR REPLACE VIEW e2e_view AS SELECT id, name FROM e2e_users",
           "maxRows": 10}])
    view_st = call("schemaservice", "Structure", mid("schemaservice", "Structure"),
                   [conn_id, "postgres", "public", "e2e_view"])
    check("Schema 视图只读", isinstance(view_st, dict) and view_st.get("kind") == "view"
          and view_st.get("editable") is False and len(view_st.get("columns") or []) == 2, str(view_st)[:260])
    view_br = call("sessionservice", "BrowseTable", mid("sessionservice", "BrowseTable"),
                   [{"connId": conn_id, "database": "postgres", "schema": "public", "table": "e2e_view",
                     "offset": 0, "limit": 10, "count": True}])
    check("视图数据可浏览", isinstance(view_br, dict) and len(view_br.get("rows") or []) >= 1
          and view_br.get("editable") is False, str(view_br)[:200])

    exp_objs = call("exportservice", "ListExportObjects", mid("exportservice", "ListExportObjects"),
                    [conn_id, "postgres"])
    keys = {(o.get("schema"), o.get("name"), o.get("type")) for o in (exp_objs or [])}
    check("导出对象列表含表与视图", ("public", "e2e_users", "table") in keys
          and ("public", "e2e_view", "view") in keys, str(sorted(keys))[:300])

    multi_path = "/tmp/pgpilot_e2e_multi.sql"
    multi = call("exportservice", "Export", mid("exportservice", "Export"),
                 [{"connId": conn_id, "database": "postgres",
                   "objects": [{"schema": "public", "name": "e2e_users", "type": "table"},
                               {"schema": "public", "name": "e2e_view", "type": "view"}],
                   "filePath": multi_path,
                   "options": {"includeCreateTable": False, "batchRows": 1}}])
    content = open(multi_path, encoding="utf-8").read() if os.path.exists(multi_path) else ""
    check("多对象导出包含表数据与视图", ("CREATE TABLE" in content and "INSERT INTO" in content
                                     and "CREATE VIEW" in content), content[:240])

    whole_path = "/tmp/pgpilot_e2e_whole.sql"
    whole = call("exportservice", "Export", mid("exportservice", "Export"),
                 [{"connId": conn_id, "database": "postgres", "wholeDatabase": True,
                   "filePath": whole_path,
                   "options": {"includeCreateTable": False, "batchRows": 100}}])
    whole_text = open(whole_path, encoding="utf-8").read() if os.path.exists(whole_path) else ""
    check("整库导出生成 SQL", "-- PgPilot database export" in whole_text
          and "CREATE TABLE" in whole_text and "CREATE VIEW" in whole_text,
          whole_text[:200] + " err=" + str(whole)[:120])

    whole_schema_path = "/tmp/pgpilot_e2e_whole_schema.sql"
    call("exportservice", "Export", mid("exportservice", "Export"),
         [{"connId": conn_id, "database": "postgres", "wholeDatabase": True,
           "filePath": whole_schema_path,
           "options": {"batchRows": 100, "mode": "schema"}}])
    whole_schema_text = open(whole_schema_path, encoding="utf-8").read() if os.path.exists(whole_schema_path) else ""
    check("整库仅结构导出", "CREATE TABLE" in whole_schema_text
          and "\nINSERT INTO \"" not in whole_schema_text
          and "WITH NO DATA" in whole_schema_text, whole_schema_text[:200])

    whole_data_path = "/tmp/pgpilot_e2e_whole_data.sql"
    call("exportservice", "Export", mid("exportservice", "Export"),
         [{"connId": conn_id, "database": "postgres", "wholeDatabase": True,
           "filePath": whole_data_path,
           "options": {"batchRows": 100, "mode": "data"}}])
    whole_data_text = open(whole_data_path, encoding="utf-8").read() if os.path.exists(whole_data_path) else ""
    check("整库仅数据导出", "INSERT INTO" in whole_data_text
          and "\nCREATE TABLE \"" not in whole_data_text
          and "pg_catalog.setval" in whole_data_text, whole_data_text[:200])

    pv = call("schemaservice", "PreviewTableChanges", mid("schemaservice", "PreviewTableChanges"),
              [conn_id, "postgres", {
                  "schema": "public", "table": "e2e_users",
                  "columns": [{"action": "add", "name": "age", "type": "integer", "nullable": True}],
                  "indexes": [{"action": "add", "name": "e2e_users_email_ix", "unique": True, "columns": ["email"]}],
                  "constraints": [{"action": "add", "name": "e2e_users_age_ck", "type": "c", "checkExpr": "age IS NULL OR age >= 0"}],
              }])
    check("Schema 预览生成 DDL", isinstance(pv, dict) and len(pv.get("statements") or []) >= 3
          and not pv.get("destructive"), str(pv)[:400])

    applied = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
                   [conn_id, "postgres", {
                       "schema": "public", "table": "e2e_users",
                       "columns": [{"action": "add", "name": "age", "type": "integer", "nullable": True}],
                       "indexes": [{"action": "add", "name": "e2e_users_email_ix", "unique": True, "columns": ["email"]}],
                       "constraints": [{"action": "add", "name": "e2e_users_age_ck", "type": "c", "checkExpr": "age IS NULL OR age >= 0"}],
                   }])
    check("Schema 应用变更", isinstance(applied, dict) and applied.get("error") is None and applied.get("failedIndex") == -1,
          str(applied)[:300])
    st = call("schemaservice", "Structure", mid("schemaservice", "Structure"),
              [conn_id, "postgres", "public", "e2e_users"])
    check("Schema 变更后列/索引/约束", len(st.get("columns") or []) == 5
          and any(i.get("name") == "e2e_users_email_ix" for i in st.get("indexes") or [])
          and any(c.get("name") == "e2e_users_age_ck" for c in (st.get("constraints") or [])), str(st)[:400])

    rejected = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
                    [conn_id, "postgres", {
                        "schema": "public", "table": "e2e_users",
                        "columns": [{"action": "drop", "original": "age"}],
                    }])
    check("Schema 破坏性变更需确认", "confirm_required" in str(rejected) or "确认" in str(rejected), str(rejected)[:200])

    dropped = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
                   [conn_id, "postgres", {
                       "schema": "public", "table": "e2e_users", "confirmDestructive": True,
                       "columns": [{"action": "drop", "original": "age"}],
                   }])
    check("Schema 确认后删除列", isinstance(dropped, dict) and dropped.get("error") is None, str(dropped)[:200])

    # 执行期失败回滚：新增列 + 与现有数据冲突的 CHECK。
    failed = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
                  [conn_id, "postgres", {
                      "schema": "public", "table": "e2e_users",
                      "columns": [{"action": "add", "name": "tmp_col", "type": "integer", "nullable": True}],
                      "constraints": [{"action": "add", "name": "e2e_users_neg_ck", "type": "c", "checkExpr": "id < 0"}],
                  }])
    check("Schema 执行失败报告", isinstance(failed, dict) and failed.get("error") is not None and failed.get("failedIndex", -1) >= 0,
          str(failed)[:300])
    st = call("schemaservice", "Structure", mid("schemaservice", "Structure"),
              [conn_id, "postgres", "public", "e2e_users"])
    check("Schema 失败整体回滚", not any(c.get("name") == "tmp_col" for c in st.get("columns") or []), str(st)[:300])

    created = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
                   [conn_id, "postgres", {
                       "schema": "public",
                       "newTable": {"name": "e2e_schema_created", "comment": "M9 建表",
                                    "columns": [{"name": "id", "type": "bigint", "nullable": False},
                                                {"name": "label", "type": "text", "nullable": True}],
                                    "primaryKey": ["id"]},
                   }])
    check("Schema 新建表", isinstance(created, dict) and created.get("error") is None, str(created)[:300])
    stn = call("schemaservice", "Structure", mid("schemaservice", "Structure"),
               [conn_id, "postgres", "public", "e2e_schema_created"])
    check("Schema 新建表结构", stn.get("comment") == "M9 建表" and len(stn.get("columns") or []) == 2, str(stn)[:300])

    # 表级操作：清空 → 重命名 → 删除。
    call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
         [{"sessionId": sid, "sql": "INSERT INTO e2e_schema_created (id, label) VALUES (1, 'x')", "maxRows": 10}])
    trunc = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
                 [conn_id, "postgres", {"schema": "public", "table": "e2e_schema_created",
                                        "truncate": True, "confirmDestructive": True}])
    cnt = call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
               [{"sessionId": sid, "sql": "SELECT count(*) AS n FROM e2e_schema_created", "maxRows": 10}])
    check("Schema 清空表", isinstance(trunc, dict) and trunc.get("error") is None
          and cnt["statements"][0]["rows"][0][0] == "0", str(trunc)[:160] + str(cnt)[:120])

    ren = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
               [conn_id, "postgres", {"schema": "public", "table": "e2e_schema_created",
                                      "renameTable": "e2e_schema_renamed", "confirmDestructive": True}])
    st_ren = call("schemaservice", "Structure", mid("schemaservice", "Structure"),
                  [conn_id, "postgres", "public", "e2e_schema_renamed"])
    check("Schema 重命名表", isinstance(ren, dict) and ren.get("error") is None
          and st_ren.get("table") == "e2e_schema_renamed", str(ren)[:160] + str(st_ren)[:160])

    drp = call("schemaservice", "ApplyTableChanges", mid("schemaservice", "ApplyTableChanges"),
               [conn_id, "postgres", {"schema": "public", "table": "e2e_schema_renamed",
                                      "dropTable": True, "confirmDestructive": True}])
    gone = call("schemaservice", "Structure", mid("schemaservice", "Structure"),
                [conn_id, "postgres", "public", "e2e_schema_renamed"])
    check("Schema 删除表", isinstance(drp, dict) and drp.get("error") is None and "不存在" in str(gone), str(drp)[:160] + str(gone)[:120])

    bad_type = call("schemaservice", "PreviewTableChanges", mid("schemaservice", "PreviewTableChanges"),
                    [conn_id, "postgres", {"schema": "public", "table": "e2e_users",
                                           "columns": [{"action": "add", "name": "x", "type": "not_a_real_type"}]}])
    check("Schema 拒绝未知类型", "未知列类型" in str(bad_type), str(bad_type)[:160])

    props = call("schemaservice", "DatabaseProperties", mid("schemaservice", "DatabaseProperties"),
                 [conn_id, "postgres"])
    check("Schema 数据库属性", isinstance(props, dict) and props.get("name") == "postgres" and props.get("size"), str(props)[:250])
    types = call("schemaservice", "ListTypes", mid("schemaservice", "ListTypes"), [conn_id, "postgres"])
    check("Schema 用户类型列表", isinstance(types, list), str(types)[:150])

    # ---- 角色与权限（只读） ----
    psum = call("permissionservice", "GetPermissionSummary",
                mid("permissionservice", "GetPermissionSummary"), [conn_id, "postgres"])
    check("权限摘要", isinstance(psum, dict) and psum.get("currentUser")
          and psum.get("databaseOwner") and isinstance(psum.get("currentRoles"), list), str(psum)[:260])
    proles = call("permissionservice", "ListRoles",
                  mid("permissionservice", "ListRoles"), [conn_id, "postgres"])
    role_ok = next((r for r in (proles or []) if r.get("name") == "e2e_perm_role"), None)
    check("权限角色列表", role_ok is not None and role_ok.get("login") is False, str(role_ok)[:200])
    rel_grants = call("permissionservice", "ListGrants",
                      mid("permissionservice", "ListGrants"),
                      [conn_id, "postgres", {"scope": "relation", "search": "e2e_users",
                                             "includeDefault": True, "offset": 0, "limit": 100}])
    rel_items = rel_grants.get("items", []) if isinstance(rel_grants, dict) else []
    explicit = [g for g in rel_items if g.get("grantee") == "e2e_perm_role"
                and g.get("privilege") == "SELECT" and g.get("source") == "explicit"]
    check("权限表级 ACL", len(explicit) == 1, str(rel_items)[:300])
    schema_grants = call("permissionservice", "ListGrants",
                         mid("permissionservice", "ListGrants"),
                         [conn_id, "postgres", {"scope": "schema", "search": "public",
                                                "includeDefault": True, "offset": 0, "limit": 100}])
    check("权限 Schema ACL", isinstance(schema_grants, dict)
          and isinstance(schema_grants.get("items"), list), str(schema_grants)[:220])
    db_grants = call("permissionservice", "ListGrants",
                     mid("permissionservice", "ListGrants"),
                     [conn_id, "postgres", {"scope": "database", "includeDefault": True,
                                            "offset": 0, "limit": 100}])
    check("权限数据库 ACL", isinstance(db_grants, dict)
          and isinstance(db_grants.get("items"), list), str(db_grants)[:220])
    fn_grants = call("permissionservice", "ListGrants",
                     mid("permissionservice", "ListGrants"),
                     [conn_id, "postgres", {"scope": "function", "includeDefault": True,
                                            "offset": 0, "limit": 100}])
    check("权限函数 ACL", isinstance(fn_grants, dict)
          and isinstance(fn_grants.get("items"), list), str(fn_grants)[:220])

    # ---- M10 大结果分页 ----
    p1 = call("sessionservice", "QueryPage", mid("sessionservice", "QueryPage"),
              [{"sessionId": sid, "sql": "SELECT * FROM e2e_pages ORDER BY id", "offset": 0, "limit": 200}])
    check("QueryPage 首页", isinstance(p1, dict) and len(p1.get("rows") or []) == 200
          and p1.get("hasMore") is True and p1["rows"][0][0] == "1", str(p1)[:180])
    p2 = call("sessionservice", "QueryPage", mid("sessionservice", "QueryPage"),
              [{"sessionId": sid, "sql": "SELECT * FROM e2e_pages ORDER BY id", "offset": 2400, "limit": 200}])
    check("QueryPage 末页", isinstance(p2, dict) and len(p2.get("rows") or []) == 100
          and p2.get("hasMore") is False and p2["rows"][-1][0] == "2500", str(p2)[:180])
    bad_page = call("sessionservice", "QueryPage", mid("sessionservice", "QueryPage"),
                    [{"sessionId": sid, "sql": "SELECT 1; SELECT 2", "offset": 0, "limit": 20}])
    check("QueryPage 拒绝多语句", "仅支持单条 SELECT" in str(bad_page), str(bad_page)[:160])
    bad_dml = call("sessionservice", "QueryPage", mid("sessionservice", "QueryPage"),
                   [{"sessionId": sid, "sql": "UPDATE e2e_pages SET id = id", "offset": 0, "limit": 20}])
    check("QueryPage 拒绝非 SELECT", "仅支持单条 SELECT" in str(bad_dml), str(bad_dml)[:160])

    # ---- 历史清空 ----
    call("historyservice", "Clear", mid("historyservice", "Clear"), [])
    hist_empty = call("historyservice", "List", mid("historyservice", "List"), [5])
    check("清空历史返回空数组", hist_empty == [], str(hist_empty)[:120])

    # ---- 清理 ----
    call("sessionservice", "ExecSQL", mid("sessionservice", "ExecSQL"),
         [{"sessionId": sid, "sql": "DROP TABLE IF EXISTS e2e_schema_created; DROP TABLE IF EXISTS e2e_schema_renamed; DROP VIEW IF EXISTS e2e_view; DROP TABLE IF EXISTS e2e_users; DROP TABLE IF EXISTS e2e_nopk; DROP TABLE IF EXISTS e2e_pages; DROP TABLE IF EXISTS e2e_csv; DROP ROLE IF EXISTS e2e_perm_role;", "maxRows": 10}])
    call("sessionservice", "CloseSession", mid("sessionservice", "CloseSession"), [sid])
    call("connectionservice", "Disconnect", mid("connectionservice", "Disconnect"), [conn_id])
    call("connectionservice", "Delete", mid("connectionservice", "Delete"), [conn_id, True])
    conns = call("connectionservice", "List", mid("connectionservice", "List"))
    check("删除后列表为空", conns == [], str(conns))

    print(f"\n结果：{PASS} 通过，{FAIL} 失败")
    sys.exit(1 if FAIL else 0)


if __name__ == "__main__":
    main()
