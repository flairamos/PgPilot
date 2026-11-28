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

  const exportPath = '/tmp/pgpilot_ui_export.csv';
  try { fs.unlinkSync(exportPath); } catch {}
  await page.locator('.app-toolbar button', { hasText: '导出 SQL 文件' }).click();
  await page.waitForTimeout(500);
  await page.locator('.transfer-tabs button', { hasText: 'CSV 文件' }).click();
  await page.waitForTimeout(200);
  ok('CSV 导出对话框', (await page.locator('.transfer-dialog').count()) === 1);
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
    const revert = page.locator('.grid-panel button', { hasText: '撤销变更' });
    if ((await revert.count()) > 0) await revert.click();
    await page.waitForTimeout(800);
  }

  // 13. 最终截图
  await page.screenshot({ path: '/tmp/pgpilot-ui.png', fullPage: false });
  console.log('  📸 截图: /tmp/pgpilot-ui.png');

  await browser.close();
  console.log(`\n结果：${pass} 通过，${fail} 失败`);
  process.exit(fail ? 1 : 0);
};

run().catch((e) => { console.error('FATAL', e); process.exit(1); });
