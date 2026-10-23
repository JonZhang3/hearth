// Run through playwright-cli run-code after opening source-control-actions.html.
async function checkSourceControlActions(page) {
  page.setDefaultTimeout(8000);
  const checks = [];
  const check = (name, ok) => {
    if (!ok) throw new Error(name);
    checks.push(name);
  };
  await page.getByRole('button', { name: '发布分支', exact: true }).click();
  const dialog = page.getByRole('dialog');
  const publish = dialog.getByRole('button', { name: '发布分支', exact: true });
  check('multiple remotes require a selection', await publish.isDisabled());
  await dialog.getByLabel('目标远程仓库', { exact: true }).click();
  await page.getByRole('menuitemradio', { name: 'backup', exact: true }).click();
  await page.screenshot({ path: 'output/playwright/source-control-publish.png' });
  await publish.click();
  check(
    'publishes to the selected remote',
    await page.evaluate(() => window.sourceActionsFixture.calls.at(-1).remote === 'backup'),
  );
  check('busy publication disables duplicate submission', await publish.isDisabled());
  check(
    'busy operation disables branch creation',
    await page.locator('button[aria-label="创建分支"]').isDisabled(),
  );
  await page.evaluate(() => window.sourceActionsFixture.release());
  await dialog.waitFor({ state: 'hidden' });
  await page.getByRole('button', { name: '创建分支', exact: true }).click();
  await dialog.getByRole('textbox').fill('feature-test');
  await page.evaluate(() => window.sourceActionsFixture.failBranch(true));
  await dialog.getByRole('button', { name: '确认', exact: true }).click();
  await page.waitForFunction(() => window.sourceActionsFixture.calls.at(-1).action === 'create');
  check(
    'failed creation preserves dialog and input',
    (await dialog.getByRole('textbox').inputValue()) === 'feature-test',
  );
  await page.evaluate(() => window.sourceActionsFixture.failBranch(false));
  await dialog.getByRole('button', { name: '确认', exact: true }).click();
  await dialog.waitFor({ state: 'hidden' });
  check('successful creation closes the dialog', true);
  await page.evaluate(() => window.sourceActionsFixture.scenario({ compareFails: true }));
  check(
    'comparison error does not disable publishing',
    await page.getByRole('button', { name: '发布分支', exact: true }).isEnabled(),
  );
  await page.evaluate(() => window.sourceActionsFixture.scenario({ operation: 'merge' }));
  check(
    'Fetch remains available during recovery',
    await page.getByRole('button', { name: '抓取全部', exact: true }).isEnabled(),
  );
  check(
    'branch creation is blocked during recovery',
    await page.locator('button[aria-label="创建分支"]').isDisabled(),
  );
  await page.evaluate(() =>
    window.sourceActionsFixture.scenario({ operation: 'none', remotes: ['team'] }),
  );
  await page.getByRole('button', { name: '发布分支', exact: true }).click();
  check(
    'single remote is selected automatically',
    await page.evaluate(() => window.sourceActionsFixture.calls.at(-1).remote === 'team'),
  );
  await page.evaluate(() => window.sourceActionsFixture.release());
  return checks;
}
