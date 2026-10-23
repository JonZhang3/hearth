// Run through playwright-cli run-code after opening source-control-actions.html.
async function checkRemoteDialogRecoveryAndKeyboard(page) {
  page.setDefaultTimeout(8000);
  await page.reload();
  const checks = [];
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  const dialog = page.getByRole('dialog');
  await page.getByRole('button', { name: '远程仓库 2', exact: true }).click();
  for (const name of ['team', 'team/main']) {
    const row = page.getByRole('button', { name, exact: true });
    await row.click();
    check(
      `${name}: left click does not open a context menu`,
      (await page.getByRole('menu').count()) === 0,
    );
    await row.click({ button: 'right' });
    await page.getByRole('menu').waitFor();
    check(`${name}: right click opens a context menu`, true);
    await page.keyboard.press('Escape');
  }
  await page.getByRole('button', { name: '抓取全部', exact: true }).focus();
  await page.keyboard.press('Tab');
  check(
    'Tab reaches the first remote row',
    await page
      .getByRole('button', { name: 'team', exact: true })
      .evaluate((element) => document.activeElement === element),
  );
  await page.keyboard.press('Shift+F10');
  check(
    'Shift+F10 opens remote actions',
    await page.getByRole('menuitem', { name: '编辑远程地址', exact: true }).isVisible(),
  );
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'team', exact: true }).focus();
  await page.keyboard.press('Shift+F10');
  await page.getByRole('menuitem', { name: '编辑远程地址', exact: true }).press('Enter');
  await dialog.waitFor();
  check(
    'keyboard context menu allows opening a remote form',
    await dialog.getByLabel('远程仓库地址', { exact: true }).isVisible(),
  );
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'hidden' });
  await page.getByRole('button', { name: 'team', exact: true }).focus();
  await page.keyboard.press('Tab');
  check(
    'Tab reaches a remote branch row',
    await page
      .getByRole('button', { name: 'team/main', exact: true })
      .evaluate((element) => document.activeElement === element),
  );
  await page.keyboard.press('Shift+F10');
  check(
    'branch menu is keyboard accessible',
    await page.getByRole('menuitem', { name: '删除远程分支', exact: true }).isVisible(),
  );
  await page.keyboard.press('Escape');

  for (const exit of ['cancel', 'escape', 'close']) {
    await page.evaluate(() => window.sourceActionsFixture.scenario({ remotesFail: false }));
    await page.getByRole('button', { name: '添加远程仓库', exact: true }).click();
    await dialog.getByLabel('远程名称', { exact: true }).fill('new-team');
    await dialog.getByLabel('远程仓库地址', { exact: true }).fill('/tmp/remote.git');
    await page.evaluate(() => window.sourceActionsFixture.scenario({ remotesFail: true }));
    check(
      `metadata failure disables submission (${exit})`,
      await dialog.getByRole('button', { name: '添加远程仓库', exact: true }).isDisabled(),
    );
    check(
      `metadata failure retains input (${exit})`,
      (await dialog.getByLabel('远程名称', { exact: true }).inputValue()) === 'new-team',
    );
    check(
      `metadata failure allows cancelling (${exit})`,
      await dialog.getByRole('button', { name: '取消', exact: true }).isEnabled(),
    );
    const before = await page.evaluate(() => window.sourceActionsFixture.calls.length);
    await dialog.getByLabel('远程仓库地址', { exact: true }).press('Enter');
    check(
      `Enter cannot submit invalid metadata (${exit})`,
      await page.evaluate((count) => window.sourceActionsFixture.calls.length === count, before),
    );
    if (exit === 'cancel') await dialog.getByRole('button', { name: '取消', exact: true }).click();
    else if (exit === 'escape') await page.keyboard.press('Escape');
    else await dialog.getByRole('button', { name: 'Close', exact: true }).click();
    await dialog.waitFor({ state: 'hidden' });
    check(`metadata failure permits ${exit}`, true);
  }
  await page.evaluate(() => window.sourceActionsFixture.scenario({ remotesFail: false }));
  await page.getByRole('button', { name: '添加远程仓库', exact: true }).click();
  await dialog.getByLabel('远程名称', { exact: true }).fill('busy-team');
  await dialog.getByLabel('远程仓库地址', { exact: true }).fill('/tmp/remote.git');
  await dialog.getByRole('button', { name: '添加远程仓库', exact: true }).click();
  check(
    'active mutations still disable cancellation',
    await dialog.getByRole('button', { name: '取消', exact: true }).isDisabled(),
  );
  await page.keyboard.press('Escape');
  check('active mutations still prevent Escape dismissal', await dialog.isVisible());
  await page.evaluate(() => window.sourceActionsFixture.release());
  await dialog.waitFor({ state: 'hidden' });
  return checks;
}
