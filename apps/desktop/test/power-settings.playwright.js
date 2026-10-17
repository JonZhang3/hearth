async function runPowerSettingsChecks(page) {
  const checks = [];
  const check = (name, result) => {
    if (!result) throw new Error(name);
    checks.push(name);
  };
  const master = page.getByRole('switch', { name: '运行时防止自动休眠', exact: true });
  const lid = page.getByRole('switch', { name: 'Agent 运行时合盖保持运行', exact: true });
  await master.waitFor();
  check('lid depends on master', await lid.isDisabled());
  await master.focus();
  await page.keyboard.press('Space');
  await page.waitForFunction(() => window.powerFixture.status().preferences.preventSleep);
  check('keyboard enables master', (await master.getAttribute('aria-checked')) === 'true');
  await lid.click();
  await page.waitForFunction(() => window.powerFixture.status().preferences.keepAwakeOnLidClose);
  await master.click();
  check(
    'master disables lid without discarding preference',
    (await lid.isDisabled()) && (await lid.getAttribute('aria-checked')) === 'true',
  );
  await page.evaluate(() => window.powerFixture.fail(true));
  await master.click();
  await page.getByRole('alert').waitFor();
  check(
    'save failure keeps previous preference',
    (await master.getAttribute('aria-checked')) === 'false',
  );
  await page.evaluate(() => window.powerFixture.fail(false));
  await master.click();
  await page.getByRole('alert').waitFor({ state: 'hidden' });
  await page.evaluate(() => window.powerFixture.platform('darwin'));
  await page.locator('#general-lid-awake').waitFor({ state: 'hidden' });
  check('macOS has no ineffective lid switch', (await page.getByRole('switch').count()) === 1);
  await page.evaluate(() => window.powerFixture.platform('win32'));
  await page.locator('#general-lid-awake').waitFor({ state: 'hidden' });
  check(
    'Windows hides nonconfigurable lid settings',
    (await page.getByRole('switch').count()) === 1,
  );
  for (const locale of ['en', 'zh-CN', 'zh-TW', 'zh-HK', 'ja']) {
    await page.evaluate((value) => window.powerFixture.language(value), locale);
    check(
      `translated labels: ${locale}`,
      !(await page.locator('main').innerText()).includes('settings.power'),
    );
  }
  await page.evaluate(async () => {
    await window.powerFixture.language('zh-CN');
    window.powerFixture.platform('linux');
  });
  await page.setViewportSize({ width: 420, height: 900 });
  check(
    'narrow layout has no horizontal overflow',
    await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
  );
  await page.screenshot({ path: 'output/playwright/power-settings-light.png', fullPage: true });
  await page.evaluate(() => document.documentElement.classList.add('dark'));
  await page.screenshot({ path: 'output/playwright/power-settings-dark.png', fullPage: true });
  await page.goto('http://127.0.0.1:5183/test/power-settings.html?fail-load');
  await page.getByRole('alert').waitFor();
  check('load failure disables writes', await page.getByRole('switch').isDisabled());
  await page.evaluate(() => window.powerFixture.fail(false));
  await page.getByRole('button', { name: '重试', exact: true }).click();
  await page.getByRole('alert').waitFor({ state: 'hidden' });
  check('load retry restores controls', await master.isEnabled());
  return checks;
}
