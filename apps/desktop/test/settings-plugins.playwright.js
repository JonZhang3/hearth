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
  const developerGroup = page.getByRole('region', { name: '开发工具 2', exact: true });
  const rows = developerGroup.getByRole('listitem');
  const first = await rows.nth(0).boundingBox();
  const second = await rows.nth(1).boundingBox();
  check(
    'wide catalog uses two columns',
    first && second && Math.abs(first.y - second.y) < 1 && second.x > first.x,
  );
  check(
    'bundled PNG is decoded by the browser',
    await page
      .locator('img')
      .first()
      .evaluate((image) => image.complete && image.naturalWidth === 256),
  );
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
  check(
    'details reuse the bundled illustration',
    (await page.getByRole('dialog').locator('img').count()) === 1,
  );
  await page.keyboard.press('Escape');
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  await page.evaluate(() => {
    document.documentElement.classList.add('dark');
    window.pluginFixture.reset();
  });
  await page.getByRole('region', { name: '开发工具 2', exact: true }).waitFor();
  await page.waitForFunction(
    () =>
      document
        .querySelector('[role="switch"][aria-labelledby="plugin-hearth.code-simplifier-label"]')
        ?.getAttribute('aria-checked') === 'true',
  );
  // Wait for theme and switch transitions before capturing the settled visual state.
  await page.waitForTimeout(300);
  await page.screenshot({ path: 'output/playwright/plugins-grouped-dark.png', fullPage: true });
  await page.setViewportSize({ width: 420, height: 900 });
  const narrowFirst = await rows.nth(0).boundingBox();
  const narrowSecond = await rows.nth(1).boundingBox();
  check(
    'narrow catalog uses one column',
    narrowFirst &&
      narrowSecond &&
      narrowSecond.y > narrowFirst.y &&
      Math.abs(narrowSecond.x - narrowFirst.x) < 1,
  );
  check(
    'narrow catalog has no horizontal overflow',
    await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
  );
  await page.screenshot({ path: 'output/playwright/plugins-narrow-dark.png', fullPage: true });
  await page.evaluate(() => {
    document.documentElement.style.setProperty('--ui-font-size', '16px');
  });
  check(
    'large UI font has no horizontal overflow',
    await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
  );
  await page.evaluate(() => window.pluginFixture.reset('empty'));
  await page.getByRole('status').waitFor();
  check('empty catalog has no empty groups', (await page.locator('section').count()) === 0);
  await page.evaluate(() => window.pluginFixture.reset('error'));
  await page.getByRole('alert').waitFor();
  check('catalog failure is visible', (await page.getByRole('alert').count()) === 1);
  await page.evaluate(() => {
    document.documentElement.classList.remove('dark');
    document.documentElement.style.removeProperty('--ui-font-size');
    window.pluginFixture.reset('original');
  });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.getByRole('region', { name: '开发工具 1', exact: true }).waitFor();
  await page.waitForTimeout(300);
  await page.screenshot({ path: 'output/playwright/plugins-original-light.png', fullPage: true });
  check('single real plugin remains grouped', (await page.getByRole('listitem').count()) === 1);
  return { checks };
}
