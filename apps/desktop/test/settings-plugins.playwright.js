// Run with playwright-cli run-code --filename after opening test/settings-plugins.html.
async function runPluginCatalogChecks(page) {
  const checks = [];
  const check = (name, condition) => {
    if (!condition) throw new Error(name);
    checks.push(name);
  };
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.getByRole('button', { name: '查看 Code Simplifier 的详情', exact: true }).waitFor();
  check('groups omit empty categories', (await page.locator('section').count()) === 3);
  await page.getByRole('textbox', { name: '搜索插件' }).fill('设计');
  await page.getByRole('button', { name: '查看 Design Notes 的详情', exact: true }).waitFor();
  check('search matches localized categories', (await page.getByRole('listitem').count()) === 1);
  await page.getByRole('textbox', { name: '搜索插件' }).fill('no-such-plugin');
  await page.getByRole('status').waitFor();
  check('search has an empty state', (await page.getByRole('listitem').count()) === 0);
  await page.getByRole('textbox', { name: '搜索插件' }).fill('');
  await page.getByRole('button', { name: '已启用', exact: true }).click();
  check(
    'enabled filter excludes disabled plugins',
    (await page.getByRole('listitem').count()) === 3,
  );
  await page.getByRole('switch', { name: 'Code Simplifier', exact: true }).click();
  await page.waitForFunction(
    () => window.pluginFixture.enabled('hearth.code-simplifier') === false,
  );
  check(
    'toggle persists and removes disabled entry from enabled view',
    (await page.getByRole('listitem').count()) === 2,
  );
  await page.getByRole('button', { name: '全部', exact: true }).click();
  check(
    'all filter retains disabled entries',
    (await page
      .getByRole('switch', { name: 'Code Simplifier', exact: true })
      .getAttribute('aria-checked')) === 'false',
  );
  await page.getByRole('button', { name: '查看 Code Simplifier 的详情', exact: true }).focus();
  await page.keyboard.press('Enter');
  await page.getByRole('dialog').waitFor();
  check(
    'details work from the keyboard',
    (await page.getByRole('dialog').getByText('Establish the scope', { exact: true }).count()) ===
      1,
  );
  await page.keyboard.press('Escape');
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  await page.evaluate(() => window.pluginFixture.reset('empty'));
  await page.getByRole('status').waitFor();
  check('empty catalog has no empty groups', (await page.locator('section').count()) === 0);
  await page.evaluate(() => window.pluginFixture.reset('error'));
  await page.getByRole('alert').waitFor();
  check('catalog failure is visible', (await page.getByRole('alert').count()) === 1);
  return { checks };
}
