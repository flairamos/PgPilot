// PgPilot UI E2E：Playwright 驱动 headless Chromium 验证完整界面流程。
import { chromium } from 'playwright';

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
  page.on('pageerror', (e) => console.log('  [pageerror]', e.message.slice(0, 120)));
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

  // 11. 最终截图
  await page.screenshot({ path: '/tmp/pgpilot-ui.png', fullPage: false });
  console.log('  📸 截图: /tmp/pgpilot-ui.png');

  await browser.close();
  console.log(`\n结果：${pass} 通过，${fail} 失败`);
  process.exit(fail ? 1 : 0);
};

run().catch((e) => { console.error('FATAL', e); process.exit(1); });
