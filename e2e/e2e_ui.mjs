// PgPilot UI E2E：Playwright 驱动 headless Chromium 验证完整界面流程。
import { chromium } from 'playwright';
import fs from 'node:fs';

const BASE = process.env.PGPILOT_E2E_BASE || 'http://127.0.0.1:8080';
const CONN_NAME = `UI测试-${Date.now().toString(36)}`;
let pass = 0, fail = 0;
const ok = (name, cond, detail = '') => {
  if (cond) { pass++; console.log('  ✓', name); }
  else { fail++; console.log('  ✗', name, detail); }
};

const run = async () => {
  console.log('== PgPilot UI E2E ==');
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1500, height: 900 } });
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  page.on('pageerror', (e) => console.log('  [pageerror]', e.message, '\n', (e.stack || '').split('\n').slice(0, 4).join('\n')));
  page.on('console', (m) => { if (m.type() === 'error') console.log('  [console]', m.text().slice(0, 150)); });

  await page.goto(BASE, { waitUntil: 'domcontentloaded' });
  await page.waitForTimeout(1500);

  // 1. 三栏布局渲染
  ok('应用工具栏渲染', await page.locator('.app-toolbar').count() === 1);
  ok('左栏连接面板', await page.locator('.conn-panel').count() === 1);
  ok('对象浏览器', await page.locator('.tree-panel').count() === 1);
  ok('编辑器区域', await page.locator('.editor-area').count() === 1);
  ok('状态栏', await page.locator('.statusbar').count() === 1);
  const logoInfo = await page.locator('.logo-mark').first().evaluate((img) => ({
    complete: img.complete,
    width: img.naturalWidth,
    height: img.naturalHeight,
  })).catch(() => ({ complete: false, width: 0, height: 0 }));
  ok('应用 Logo 加载', logoInfo.complete && logoInfo.width > 0 && logoInfo.height > 0, JSON.stringify(logoInfo));

  // 2. 新建连接对话框
  await page.locator('button', { hasText: '新建连接' }).click();
  await page.waitForTimeout(400);
  ok('连接对话框打开', await page.locator('.dialog').count() === 1);

  await page.locator('.dialog input[placeholder="例如：生产环境-主库"]').fill(CONN_NAME);
  await page.locator('.dialog input[placeholder="127.0.0.1"]').first().fill('127.0.0.1');
  await page.locator('.dialog input[type="number"]').first().fill('15432');
  await page.locator('.dialog input[placeholder="postgres"]').fill('postgres');
  await page.locator('.dialog input').nth(5).fill('pgpilot'); // 用户名字段
  const groupInput = page.locator('.dialog input[placeholder*="可选"]');
  if ((await groupInput.count()) > 0) await groupInput.fill('测试组');
  await page.locator('.dialog-foot button', { hasText: '保存' }).click();
  await page.waitForTimeout(1000);

  // 3. 连接出现在列表（展开分组）
  const groupRow = page.locator('.group-row', { hasText: '测试组' }).first();
  if ((await groupRow.count()) > 0) {
    await groupRow.click();
    await page.waitForTimeout(300);
  }
  const connCount = await page.locator('.conn-row', { hasText: CONN_NAME }).count();
  ok('连接出现在列表', connCount === 1, `count=${connCount}`);
  if (connCount === 0) {
    const toasts = await page.locator('.toast').allTextContents().catch(() => []);
    console.log('  [toasts]', JSON.stringify(toasts).slice(0, 200));
    await page.screenshot({ path: '/tmp/pgpilot-fail.png' });
  }

  // 4. 双击连接 → 打开数据库列表
  await page.locator('.conn-row', { hasText: CONN_NAME }).dblclick();
  await page.waitForTimeout(3000);
  const dbRows = await page.locator('.db-row').count();
  ok('数据库列表展开', dbRows > 0, `rows=${dbRows}`);
  if (dbRows === 0) {
    const toasts = await page.locator('.toast').allTextContents().catch(() => []);
    console.log('  [toasts]', JSON.stringify(toasts).slice(0, 300));
    await page.screenshot({ path: '/tmp/pgpilot-db-fail.png' });
  }

  // 5. 打开 postgres 库 → SQL 标签页
  const pgDb = page.locator('.db-row', { hasText: 'postgres' }).first();
  if ((await pgDb.count()) > 0) {
    await pgDb.dblclick();
    await page.waitForTimeout(2500);
    ok('SQL 标签页打开', (await page.locator('.tab', { hasText: '/postgres' }).count()) >= 1);
  }

  // 6. Monaco 编辑器加载（惰性）
  const monacoCount = await page.locator('.monaco-editor').count();
  ok('Monaco 编辑器已加载', monacoCount >= 1, `count=${monacoCount}`);

  // 7. 输入 SQL 并执行（Ctrl+Enter）
  const editor = page.locator('.monaco-editor .view-lines');
  if ((await editor.count()) > 0) {
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type("SELECT 1 AS one, 'hello' AS greeting");
    await page.waitForTimeout(300);
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(2500);
    const results = await page.locator('.results-panel').innerText();
    ok('执行结果渲染', results.includes('one') && results.includes('greeting'), results.slice(0, 120));
    ok('耗时统计显示', results.includes('耗时'), results.slice(0, 200));

    // 执行历史：清空后应显示空状态，不能卡在加载中。
    await page.locator('.sql-container .toolbar button', { hasText: '执行历史' }).click();
    await page.waitForTimeout(800);
    const historyDialog = page.locator('.dialog', { hasText: '执行历史' });
    ok('执行历史打开', (await historyDialog.count()) === 1);
    await historyDialog.locator('.dialog-head button', { hasText: '清空历史' }).click();
    await page.waitForTimeout(300);
    await page.locator('.dialog-foot button', { hasText: '清空历史' }).last().click();
    await page.waitForTimeout(1200);
    const historyText = await historyDialog.innerText();
    ok('清空历史后显示空状态', historyText.includes('暂无历史记录') && !historyText.includes('加载中'), historyText.slice(0, 220));
    await historyDialog.locator('.dialog-head button', { hasText: '✕' }).click();
    await page.waitForTimeout(300);

    // 结果选区复制（F-R03）
    const firstCell = page.locator('.result-cell').first();
    if ((await firstCell.count()) > 0) {
      await firstCell.click();
      await page.keyboard.press('Control+c');
      await page.waitForTimeout(300);
      const clip = await page.evaluate(() => navigator.clipboard.readText()).catch(() => '');
      ok('结果复制到剪贴板', clip.includes('1') || clip.includes('hello'), String(clip).slice(0, 60));
    }
    ok('结果 CSV 导出入口', (await page.locator('.result-meta button', { hasText: 'CSV' }).count()) >= 1);

    // 重复列别名不应导致 keyed each 崩溃。
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type('SELECT 1 AS a, 2 AS a');
    await page.waitForTimeout(300);
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(1000);
    ok('重复列别名结果渲染', (await page.locator('.result-table thead th').count()) >= 3);

    // 选区多语句执行（F-E04）
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type('SELECT 1 AS first_val; SELECT 2 AS second_val;');
    await page.waitForTimeout(400);
    await page.keyboard.press('Control+A');
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(1500);
    const multi = await page.locator('.results-panel').innerText();
    ok('选区多语句全部执行', multi.includes('first_val') && multi.includes('second_val'), multi.slice(0, 220));

    // 无选区、光标在末尾：只执行当前语句。
    await page.keyboard.press('Control+A');
    await page.keyboard.type('SELECT 111 AS only_first; SELECT 222 AS only_second;');
    await page.waitForTimeout(400);
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(1500);
    const currentResult = await page.locator('.results-panel').innerText();
    ok('当前语句执行', currentResult.includes('only_second') && !currentResult.includes('only_first'), currentResult.slice(0, 220));
  }

  // 8. 执行计划入口（F-R06）
  if ((await editor.count()) > 0) {
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type('SELECT 1 AS plan_only');
    await page.waitForTimeout(300);
    const explainBtn = page.locator('.toolbar button', { hasText: '执行计划' });
    ok('执行计划按钮存在', (await explainBtn.count()) >= 1);
    await explainBtn.first().click();
    await page.waitForTimeout(2000);
    ok('执行计划可视化', (await page.locator('.explain-tree').count()) >= 1);
    const closeExplain = page.locator('.dialog-head button', { hasText: '✕' });
    if ((await closeExplain.count()) > 0) await closeExplain.last().click();
    await page.waitForTimeout(300);
  }

  // 9. 大结果：分页 + 虚拟滚动。
  if ((await editor.count()) > 0) {
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type('SELECT g AS seq FROM generate_series(1,12000) AS g');
    await page.waitForTimeout(400);
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(2200);
    ok('大结果分页渲染', (await page.locator('.vtable').count()) >= 1);
    const footBefore = await page.locator('.vfoot').last().innerText().catch(() => '');
    ok('大结果首页仅加载一页', /已加载\s*200/.test(footBefore), footBefore);
    await page.locator('.vtable-scroll').last().evaluate((el) => { el.scrollTop = el.scrollHeight; });
    await page.waitForTimeout(1800);
    const footAfter = await page.locator('.vfoot').last().innerText().catch(() => '');
    ok('大结果下滑加载下一页', /已加载\s*[4-9]\d\d/.test(footAfter), footAfter);

    // 连续下滑越过内存窗口，再回到顶部，验证丢弃/回补分页不会报错或卡死。
    for (let i = 0; i < 4; i++) {
      await page.locator('.vtable-scroll').last().evaluate((el) => { el.scrollTop = el.scrollHeight; });
      await page.waitForTimeout(900);
    }
    const deepFoot = await page.locator('.vfoot').last().innerText().catch(() => '');
    ok('大结果深度分页', /已加载\s*\d{4,}/.test(deepFoot), deepFoot);
    await page.locator('.vtable-scroll').last().evaluate((el) => { el.scrollTop = 0; });
    await page.waitForTimeout(1200);
    const topFoot = await page.locator('.vfoot').last().innerText().catch(() => '');
    const topErr = await page.locator('.vtable-wrap .text-danger').count();
    ok('大结果向上回补分页', /已加载/.test(topFoot) && topErr === 0, topFoot);
  }

  // 9. 危险 SQL 防呆（headless 下 window.confirm 自动返回 false → 被拦截）
  if ((await editor.count()) > 0) {
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type('UPDATE pg_class SET x = 1');
    await page.waitForTimeout(200);
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(1500);
    const results2 = await page.locator('.results-panel').innerText();
    ok('危险 SQL 被 confirm 拦截', !results2.includes('影响行数'), '');
  }

  // 9. 设置对话框 + 暗色主题
  await page.locator('.app-toolbar button', { hasText: '⚙' }).click();
  await page.waitForTimeout(400);
  ok('设置对话框', (await page.locator('.dialog', { hasText: '设置' }).count()) >= 1);
  const themeSel = page.locator('.dialog select').first();
  if ((await themeSel.count()) > 0) {
    await themeSel.selectOption('dark');
    await page.waitForTimeout(300);
    ok('主题切换为暗色', (await page.locator('html').getAttribute('class'))?.includes('theme-dark') === true);
    await page.locator('.dialog-foot button', { hasText: '保存' }).click();
    await page.waitForTimeout(500);
  }

  // 10. 快捷搜索（Ctrl+P）
  await page.keyboard.press('Control+p');
  await page.waitForTimeout(700);
  ok('全局搜索面板', (await page.locator('input[placeholder*="搜索"]').count()) >= 1);
  await page.keyboard.press('Escape');

  // 11. CSV 导出/导入对话框（M8）
  const uiTable = 'ui_csv_' + Date.now().toString(36);
  if ((await editor.count()) > 0) {
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type(`CREATE TABLE public.${uiTable}(id int PRIMARY KEY, name text);`);
    await page.waitForTimeout(300);
    // 不依赖选区：光标在末尾，Ctrl+Enter 执行当前语句。
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(1200);
    await page.keyboard.press('Control+A');
    await page.keyboard.type(`INSERT INTO public.${uiTable} VALUES (1,'a'),(2,'b');`);
    await page.waitForTimeout(300);
    await page.keyboard.press('Control+Enter');
    await page.waitForTimeout(1200);
  }

  // SQL 导出：对象列表、全选、整库范围。
  await page.locator('.app-toolbar button', { hasText: '导出 SQL 文件' }).click();
  await page.waitForTimeout(1400);
  const objectRows = page.locator('.transfer-dialog .object-row');
  ok('导出对象列表含表/视图', (await objectRows.count()) > 0);
  const selectAll = page.locator('.transfer-dialog .object-toolbar button', { hasText: '全选' });
  if ((await selectAll.count()) > 0) {
    await selectAll.first().click();
    await page.waitForTimeout(300);
    ok('导出对象全选', (await page.locator('.transfer-dialog .object-row input:checked').count()) > 0);
  }
  const schemaMode = page.locator('.transfer-dialog .export-content button', { hasText: '仅结构' });
  if ((await schemaMode.count()) > 0) {
    await schemaMode.first().click();
    await page.waitForTimeout(200);
    const schemaText = await page.locator('.transfer-dialog').innerText();
    ok('仅结构导出提示', schemaText.includes('不写入表数据') && !schemaText.includes('每条 INSERT 行数'), schemaText.slice(0, 260));
  }
  const dataMode = page.locator('.transfer-dialog .export-content button', { hasText: '仅数据' });
  if ((await dataMode.count()) > 0) {
    await dataMode.first().click();
    await page.waitForTimeout(200);
    const dataText = await page.locator('.transfer-dialog').innerText();
    ok('仅数据导出提示', dataText.includes('需导入到已有结构'), dataText.slice(0, 260));
  }
  const wholeScope = page.locator('.transfer-dialog .export-scope label', { hasText: '整个数据库' });
  if ((await wholeScope.count()) > 0) {
    await wholeScope.first().click();
    await page.waitForTimeout(300);
    const scopeText = await page.locator('.transfer-dialog').innerText();
    ok('整库导出范围提示', scopeText.includes('包含 Schema') && scopeText.includes('不包含角色'), scopeText.slice(0, 220));
  }
  const closeSqlExport = page.locator('.transfer-dialog .dialog-head button', { hasText: '✕' });
  if ((await closeSqlExport.count()) > 0) await closeSqlExport.first().click();
  await page.waitForTimeout(400);

  // 角色与权限只读查看。
  await page.locator('.app-toolbar button', { hasText: '权限' }).click();
  await page.waitForTimeout(1000);
  ok('权限对话框打开', (await page.locator('.permissions-dialog').count()) === 1);
  const permText = await page.locator('.permissions-dialog').innerText();
  ok('权限摘要与角色', permText.includes('当前用户') && permText.includes('pgpilot'), permText.slice(0, 260));
  ok('权限页签', (await page.locator('.permissions-dialog .perm-tabs button').count()) >= 5);
  const relationTab = page.locator('.permissions-dialog .perm-tabs button', { hasText: '表 / 视图 / 序列' });
  if ((await relationTab.count()) > 0) {
    await relationTab.first().click();
    await page.waitForTimeout(600);
    const defaultAcl = page.locator('.permissions-dialog .perm-check input[type="checkbox"]');
    if ((await defaultAcl.count()) > 0 && !(await defaultAcl.first().isChecked())) {
      await defaultAcl.first().check();
      await page.waitForTimeout(600);
    }
    ok('权限表/视图列表', (await page.locator('.permissions-dialog .perm-table tbody tr').count()) > 0);
  }
  const closePerm = page.locator('.permissions-dialog .dialog-head button', { hasText: '✕' });
  if ((await closePerm.count()) > 0) await closePerm.first().click();
  await page.waitForTimeout(300);

  const exportPath = '/tmp/pgpilot_ui_export.csv';
  try { fs.unlinkSync(exportPath); } catch {}
  await page.locator('.app-toolbar button', { hasText: '导出 SQL 文件' }).click();
  await page.waitForTimeout(500);
  await page.locator('.transfer-tabs button', { hasText: 'CSV 文件' }).click();
  await page.waitForTimeout(200);
  ok('CSV 导出对话框', (await page.locator('.transfer-dialog').count()) === 1);
  ok('导出文件夹选择入口', (await page.locator('.transfer-dialog button', { hasText: '文件夹' }).count()) >= 1);
  const schemaInput = page.locator('.transfer-dialog input[placeholder="public"]');
  if ((await schemaInput.count()) > 0) await schemaInput.fill('public');
  const tableInput = page.locator('.transfer-dialog input[placeholder="请填写目标表"]');
  if ((await tableInput.count()) > 0) await tableInput.fill(uiTable);
  await page.locator('.transfer-dialog input[placeholder="选择保存路径…"]').fill(exportPath);
  await page.locator('.dialog-foot button', { hasText: '导出 CSV' }).click();
  await page.waitForTimeout(2000);
  ok('CSV 导出文件生成', fs.existsSync(exportPath) && fs.readFileSync(exportPath, 'utf8').includes('id,name'));

  const importPath = '/tmp/pgpilot_ui_import.csv';
  fs.writeFileSync(importPath, 'id,name\n200,张三\n201,李四\n', 'utf8');
  await page.locator('.app-toolbar button', { hasText: '导入 SQL 文件' }).click();
  await page.waitForTimeout(500);
  await page.locator('.transfer-tabs button', { hasText: 'CSV 文件' }).click();
  await page.waitForTimeout(200);
  const tableInput2 = page.locator('.transfer-dialog input[placeholder="请填写目标表"]');
  if ((await tableInput2.count()) > 0) await tableInput2.fill(uiTable);
  await page.locator('.transfer-dialog input[placeholder="选择 .csv 文件…"]').fill(importPath);
  await page.locator('.transfer-dialog button', { hasText: '预览' }).click();
  await page.waitForTimeout(1500);
  ok('CSV 预览与列映射', (await page.locator('.mapping-row').count()) >= 2);
  await page.locator('.dialog-foot button', { hasText: '导入 CSV' }).click();
  await page.waitForTimeout(2500);
  const reportText = await page.locator('.import-report').innerText().catch(() => '');
  ok('CSV 导入报告', reportText.includes('成功') && reportText.includes('2'), reportText.slice(0, 160));
  const closeTransfer = page.locator('.transfer-dialog .dialog-head button', { hasText: '✕' });
  if ((await closeTransfer.count()) > 0) await closeTransfer.click();
  await page.waitForTimeout(400);

  // 12. 数据网格：快速筛选/多选/复制/粘贴
  await page.keyboard.press('Control+p');
  await page.waitForTimeout(400);
  const qsInput = page.locator('input[placeholder*="搜索"]');
  if ((await qsInput.count()) > 0) {
    await qsInput.fill(uiTable);
    await page.waitForTimeout(700);
    await page.keyboard.press('Enter');
    await page.waitForTimeout(1800);
  }
  const gridOpen = (await page.locator('.grid-table').count()) >= 1;
  ok('对象搜索打开数据网格', gridOpen);
  if (gridOpen) {
    const statusText = await page.locator('.statusbar').innerText();
    ok('网格标签状态栏显示连接', statusText.includes(CONN_NAME), statusText);
    const qf = page.locator('.quick-filter');
    await qf.fill('1');
    await page.waitForTimeout(350);
    const gridText = await page.locator('.grid-panel').innerText();
    ok('当前页快速筛选', gridText.includes('命中 2 行'), gridText.slice(0, 220));
    await qf.fill('');
    await page.waitForTimeout(250);

    await page.locator('.grid-panel .rownum.selectable').first().click();
    await page.waitForTimeout(200);
    ok('行选择', (await page.locator('.grid-panel tr.selected-row').count()) === 1);
    await page.locator('.grid-panel button', { hasText: '复制选中' }).click();
    await page.waitForTimeout(300);
    const clip2 = await page.evaluate(() => navigator.clipboard.readText()).catch(() => '');
    ok('复制选中行 TSV', clip2.includes('id') && clip2.includes('\t'), String(clip2).slice(0, 80));

    await page.evaluate(() => navigator.clipboard.writeText('id\tname\n300\tpasted'));
    await page.locator('.grid-panel .table-wrap').click();
    await page.keyboard.press('Control+v');
    await page.waitForTimeout(600);
    ok('粘贴为待插入行', (await page.locator('.grid-panel tr.inserting').count()) === 1);
    const tabsBefore = await page.locator('.tab').count();
    await page.locator('.tab.active .tab-close').click();
    await page.waitForTimeout(500);
    ok('未提交变更关闭保护', (await page.locator('.tab').count()) === tabsBefore);
    ok('删除/变更不提供撤销入口', (await page.locator('.grid-panel button', { hasText: '撤销变更' }).count()) === 0);

    // 网格编辑 → 暂存 → 提交。
    const firstRow = page.locator('.grid-table tbody tr').first();
    const nameCell = firstRow.locator('td.cell').nth(1);
    if ((await nameCell.count()) > 0) {
      await nameCell.dblclick();
      await page.waitForTimeout(150);
      const cellInput = nameCell.locator('input');
      const focused = await cellInput.evaluate((el) => document.activeElement === el).catch(() => false);
      ok('网格编辑自动聚焦', focused);
      await cellInput.fill('edited_name');
      await cellInput.press('Enter');
      await page.waitForTimeout(300);
      const pendingText = await page.locator('.grid-panel').innerText();
      ok('网格编辑暂存', pendingText.includes('未提交变更'), pendingText.slice(0, 160));
      const submit = page.locator('.grid-panel button', { hasText: '提交变更' });
      if ((await submit.count()) > 0) {
        await submit.first().click();
        await page.waitForTimeout(1500);
        const value = await page.locator('.grid-table tbody tr').first().locator('td.cell').nth(1).innerText();
        ok('网格编辑提交', value.includes('edited_name'), value);
      }
    }

    // 网格行删除：先弹确认；取消后行保留。
    const gridFirstRow = page.locator('.grid-panel .grid-table tbody tr').first();
    const gridDelete = gridFirstRow.locator('button[title="删除行"]');
    if ((await gridDelete.count()) > 0) {
      const beforeRows = await page.locator('.grid-panel .grid-table tbody tr').count();
      await gridFirstRow.hover();
      await gridDelete.click();
      await page.waitForTimeout(300);
      const delConfirm = await page.locator('.dialog').last().innerText().catch(() => '');
      ok('网格删除行弹出确认', delConfirm.includes('确定删除'), delConfirm.slice(0, 140));
      await page.locator('.dialog').last().locator('.dialog-foot button', { hasText: '取消' }).click();
      await page.waitForTimeout(300);
      ok('取消删除行仍保留', (await page.locator('.grid-panel .grid-table tbody tr').count()) === beforeRows);
    }

    // M9：数据网格入口 → 表设计器 → 新增列 → 预览 → 应用。
    const structureBtn = page.locator('.grid-panel button', { hasText: '表结构' });
    ok('表结构入口', (await structureBtn.count()) >= 1);
    if ((await structureBtn.count()) > 0) {
      await structureBtn.first().click();
      await page.waitForTimeout(1800);
      ok('表设计器打开', (await page.locator('.table-designer').count()) === 1);
      const colRows = page.locator('.table-designer section').first().locator('tbody tr');
      const addCol = page.locator('.table-designer button', { hasText: '新增列' });
      if ((await addCol.count()) > 0) {
        await addCol.first().click();
        await page.waitForTimeout(300);
        const last = colRows.last();
        const inputs = last.locator('input');
        await inputs.nth(0).fill('ui_added');
        await inputs.nth(1).fill('text');
        await page.locator('.table-designer button', { hasText: '预览 DDL' }).first().click();
        await page.waitForTimeout(1500);
        const previewText = await page.locator('.dialog').last().innerText().catch(() => '');
        ok('表结构预览 DDL', previewText.includes('ADD COLUMN') && previewText.includes('ui_added'), previewText.slice(0, 220));
        const apply = page.locator('.dialog').last().locator('.dialog-foot button', { hasText: '应用变更' });
        if ((await apply.count()) > 0) await apply.first().click();
        await page.waitForTimeout(2200);
        const colNames = await page.locator('.table-designer section').first()
          .locator('tbody tr')
          .evaluateAll((rows) => rows.map((r) => r.querySelector('input')?.value ?? ''));
        ok('表结构应用变更', colNames.includes('ui_added'), colNames.join(','));

        // 索引 + CHECK 约束表单。
        const suffix = uiTable.slice(-6);
        const sections = page.locator('.table-designer section');
        if ((await sections.count()) >= 3) {
          const idxRow = sections.nth(1).locator('.add-row');
          if ((await idxRow.count()) > 0) {
            await idxRow.locator('input').nth(0).fill(`ui_ix_${suffix}`);
            await idxRow.locator('input').nth(1).fill('ui_added');
          }
          const conRow = sections.nth(2).locator('.add-row');
          if ((await conRow.count()) > 0) {
            await conRow.locator('input').nth(0).fill(`ui_ck_${suffix}`);
            await conRow.locator('select').first().selectOption('c');
            await page.waitForTimeout(200);
            await conRow.locator('input').nth(2).fill('ui_added IS NULL OR length(ui_added) > 0');
          }
          await page.locator('.table-designer button', { hasText: '预览 DDL' }).first().click();
          await page.waitForTimeout(1500);
          const preview2 = await page.locator('.dialog').last().innerText().catch(() => '');
          ok('索引/约束预览', preview2.includes('CREATE INDEX') && preview2.includes('CHECK'), preview2.slice(0, 240));
          const apply2 = page.locator('.dialog').last().locator('.dialog-foot button', { hasText: '应用变更' });
          if ((await apply2.count()) > 0) await apply2.first().click();
          await page.waitForTimeout(2200);
          const designer2 = await page.locator('.table-designer').innerText().catch(() => '');
          ok('索引/约束应用变更', designer2.includes(`ui_ix_${suffix}`) && designer2.includes(`ui_ck_${suffix}`), designer2.slice(0, 240));

          // 删除按钮必须先确认；确认后只显示待删除，不提供撤销入口。
          const idxSection = page.locator('.table-designer section').nth(1);
          const idxDelete = idxSection.locator('tbody tr').filter({ hasText: `ui_ix_${suffix}` })
            .locator('button', { hasText: '删除' }).first();
          if ((await idxDelete.count()) > 0) {
            await idxDelete.click();
            await page.waitForTimeout(300);
            const confirmText = await page.locator('.dialog').last().innerText().catch(() => '');
            ok('索引删除弹出确认', confirmText.includes('确定删除索引'), confirmText.slice(0, 160));
            const cancel = page.locator('.dialog').last().locator('.dialog-foot button', { hasText: '取消' });
            await cancel.click();
            await page.waitForTimeout(200);
            const idxStill = await idxSection.innerText();
            ok('取消删除索引仍保留', idxStill.includes(`ui_ix_${suffix}`), idxStill.slice(0, 180));

            await idxDelete.click();
            await page.waitForTimeout(300);
            await page.locator('.dialog').last().locator('.dialog-foot button', { hasText: '删除' }).last().click();
            await page.waitForTimeout(300);
            const idxAfter = await idxSection.innerText();
            ok('确认删除索引后不可撤销', idxAfter.includes('待删除') && !idxAfter.includes('撤销'), idxAfter.slice(0, 180));
          }
        }

        const dataTab = page.locator('.mini-tabs button', { hasText: '数据' });
        if ((await dataTab.count()) > 0) {
          await dataTab.first().click();
          await page.waitForTimeout(1200);
          ok('表数据页打开', (await page.locator('.table-data-view .vtable').count()) >= 1);
          const dataFoot = await page.locator('.table-data-view .vfoot').innerText().catch(() => '');
          ok('表数据页加载数据', /已加载\s*\d+/.test(dataFoot), dataFoot);
          const whereInput = page.locator('.table-data-view .where-input');
          if ((await whereInput.count()) > 0) {
            await whereInput.fill('id > 1');
            await page.locator('.table-data-view button', { hasText: '查询' }).first().click();
            await page.waitForTimeout(1200);
            const filteredFoot = await page.locator('.table-data-view .vfoot').innerText().catch(() => '');
            // 1,2,200,201 + 已提交的粘贴行 300；id > 1 命中 4 行。
            ok('表数据页 WHERE 过滤', /已加载\s*4/.test(filteredFoot), filteredFoot);
          }
          const infoTab = page.locator('.mini-tabs button', { hasText: '信息' });
          if ((await infoTab.count()) > 0) {
            await infoTab.first().click();
            await page.waitForTimeout(500);
            const infoText = await page.locator('.info-body').innerText().catch(() => '');
            ok('对象信息页', infoText.includes('属主') && infoText.includes('总大小'), infoText.slice(0, 180));
          }
          const ddlTab = page.locator('.mini-tabs button', { hasText: 'DDL' });
          if ((await ddlTab.count()) > 0) {
            await ddlTab.first().click();
            await page.waitForTimeout(1200);
            const ddlText = await page.locator('.ddl-pre').innerText().catch(() => '');
            ok('对象 DDL 页', ddlText.includes('CREATE TABLE'), ddlText.slice(0, 160));
          }
        }

        // 展开对象树，测试“新建表”和“数据库属性”。
        const dbNode = page.locator('.tree-panel .tree-node', { hasText: 'postgres' }).first();
        if ((await dbNode.count()) > 0 && (await dbNode.locator('.twist').innerText()) === '▸') {
          await dbNode.click();
          await page.waitForTimeout(700);
        }
        const pubNode = page.locator('.tree-panel .tree-node', { hasText: 'public' }).first();
        if ((await pubNode.count()) > 0 && (await pubNode.locator('.twist').innerText()) === '▸') {
          await pubNode.click();
          await page.waitForTimeout(700);
        }
        if ((await pubNode.count()) > 0) {
          await pubNode.click({ button: 'right' });
          await page.waitForTimeout(300);
          const newTable = page.locator('.ctx-item', { hasText: '新建表' });
          ok('对象树新建表入口', (await newTable.count()) >= 1);
          if ((await newTable.count()) > 0) {
            await newTable.first().click();
            await page.waitForTimeout(400);
            const dlg = page.locator('.dialog').last();
            const draftRows = dlg.locator('tbody tr');
            const draftBefore = await draftRows.count();
            const draftRemove = draftRows.last().locator('button');
            if ((await draftRemove.count()) > 0) {
              await draftRemove.click();
              await page.waitForTimeout(300);
              const draftConfirm = await page.locator('.dialog').last().innerText().catch(() => '');
              ok('新建表删除列弹出确认', draftConfirm.includes('确定删除新增列'), draftConfirm.slice(0, 150));
              await page.locator('.dialog').last().locator('.dialog-foot button', { hasText: '取消' }).click();
              await page.waitForTimeout(300);
              ok('取消删除新增列仍保留', (await draftRows.count()) === draftBefore);
            }
            const tableName = 'ui_created_' + Date.now().toString(36);
            await dlg.locator('input').first().fill(tableName);
            await dlg.locator('.dialog-foot button', { hasText: '创建' }).click();
            await page.waitForTimeout(1800);
            const toastText = await page.locator('.toast').last().innerText().catch(() => '');
            ok('新建表成功', toastText.includes('创建成功'), toastText);
            ok('新建表对话框关闭', (await page.locator('.dialog').count()) === 0);
          }
          // 数据库属性
          const dbAgain = page.locator('.tree-panel .tree-node', { hasText: 'postgres' }).first();
          await dbAgain.click({ button: 'right' });
          await page.waitForTimeout(300);
          const dbInfoItem = page.locator('.ctx-item', { hasText: '数据库属性' });
          ok('对象树数据库属性入口', (await dbInfoItem.count()) >= 1);
          if ((await dbInfoItem.count()) > 0) {
            await dbInfoItem.first().click();
            await page.waitForTimeout(700);
            const dbText = await page.locator('.dialog').last().innerText().catch(() => '');
            ok('数据库属性内容', dbText.includes('postgres') && dbText.includes('编码'), dbText.slice(0, 220));
            await page.locator('.dialog').last().locator('.dialog-foot button').first().click();
          }

          // 表操作：重命名 / 清空 / 删除（位于所有其他表测试之后）。
          // 建表事件可能刷新并折叠了数据库/ Schema 节点，先重新展开。
          const dbForOps = page.locator('.tree-panel .tree-node', { hasText: 'postgres' }).first();
          if ((await dbForOps.count()) > 0 && (await dbForOps.locator('.twist').innerText()) === '▸') {
            await dbForOps.click();
            await page.waitForTimeout(600);
          }
          const pubForOps = page.locator('.tree-panel .tree-node', { hasText: 'public' }).first();
          if ((await pubForOps.count()) > 0 && (await pubForOps.locator('.twist').innerText()) === '▸') {
            await pubForOps.click();
            await page.waitForTimeout(600);
          }
          const tablesGroup = page.locator('.tree-panel .tree-node', { hasText: '表 ' }).first();
          if ((await tablesGroup.count()) > 0 && (await tablesGroup.locator('.twist').innerText()) === '▸') {
            await tablesGroup.click();
            await page.waitForTimeout(700);
          }
          const tableNode = page.locator('.tree-panel .tree-node', { hasText: uiTable }).first();
          ok('对象树表节点存在', (await tableNode.count()) > 0);
          if ((await tableNode.count()) > 0) {
            await tableNode.click({ button: 'right' });
            await page.waitForTimeout(300);
            ok('表操作菜单入口',
              (await page.locator('.ctx-item', { hasText: '重命名表' }).count()) > 0
              && (await page.locator('.ctx-item', { hasText: '清空表' }).count()) > 0
              && (await page.locator('.ctx-item', { hasText: '删除表' }).count()) > 0);
            const renamed = `${uiTable}_renamed`;
            await page.locator('.ctx-item', { hasText: '重命名表' }).first().click();
            await page.waitForTimeout(300);
            const renameDlg = page.locator('.dialog').last();
            await renameDlg.locator('input').first().fill(renamed);
            await renameDlg.locator('.dialog-foot button', { hasText: '确定' }).click();
            await page.waitForTimeout(2200);
            const renameToast = await page.locator('.toast').last().innerText().catch(() => '');
            ok('表重命名', renameToast.includes(renamed), renameToast);

            // 重命名事件会刷新树并折叠节点；重新展开后再执行清空/删除。
            const reopen = async (text) => {
              const n = page.locator('.tree-panel .tree-node', { hasText: text }).first();
              if ((await n.count()) > 0 && (await n.locator('.twist').innerText()) === '▸') {
                await n.click();
                await page.waitForTimeout(1200);
              }
            };
            await reopen('postgres');
            await reopen('public');
            await reopen('表 ');
            const renamedNode = page.locator('.tree-panel .tree-node', { hasText: renamed }).first();
            if ((await renamedNode.count()) > 0) {
              page.once('dialog', async (d) => await d.accept());
              await renamedNode.click({ button: 'right' });
              await page.waitForTimeout(300);
              await page.locator('.ctx-item', { hasText: '清空表' }).first().click();
              await page.waitForTimeout(1200);
              const truncateToast = await page.locator('.toast').last().innerText().catch(() => '');
              ok('表清空', truncateToast.includes('已清空') || truncateToast.includes('清空'), truncateToast);

              await reopen('postgres');
              await reopen('public');
              await reopen('表 ');
              page.once('dialog', async (d) => await d.accept());
              await page.locator('.tree-panel .tree-node', { hasText: renamed }).first().click({ button: 'right' });
              await page.waitForTimeout(300);
              await page.locator('.ctx-item', { hasText: '删除表' }).first().click();
              await page.waitForTimeout(1200);
              const dropToast = await page.locator('.toast').last().innerText().catch(() => '');
              ok('表删除', dropToast.includes('已删除') || dropToast.includes('删除'), dropToast);
            }
          }
        }
      }
    }
  }

  // 13. 最终截图
  await page.screenshot({ path: '/tmp/pgpilot-ui.png', fullPage: false });
  console.log('  📸 截图: /tmp/pgpilot-ui.png');

  await browser.close();
  console.log(`\n结果：${pass} 通过，${fail} 失败`);
  process.exit(fail ? 1 : 0);
};

run().catch((e) => { console.error('FATAL', e); process.exit(1); });
