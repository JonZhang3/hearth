// Run through playwright-cli run-code after opening source-control-actions.html.
async function checkSourceControlRemotes(page) {
  page.setDefaultTimeout(8000);
  await page.reload();
  const checks = [];
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  const last = () => page.evaluate(() => window.sourceActionsFixture.calls.at(-1));
  const release = () => page.evaluate(() => window.sourceActionsFixture.release());
  const dialog = page.getByRole('dialog');
  await page.getByRole('button', { name: '添加远程仓库', exact: true }).click();
  check(
    'add requires name and URL',
    await dialog.getByRole('button', { name: '添加远程仓库', exact: true }).isDisabled(),
  );
  await dialog.getByLabel('远程名称', { exact: true }).fill('new-team');
  await dialog.getByLabel('远程仓库地址', { exact: true }).fill('/tmp/remote.git');
  check(
    'fetch after add defaults checked',
    await dialog.getByLabel('添加后立即获取远程分支').isChecked(),
  );
  await dialog.getByLabel('远程仓库地址', { exact: true }).press('Enter');
  check('keyboard submits typed add', (await last()).action === 'add' && (await last()).fetch);
  check(
    'add blocks duplicate submission',
    await dialog.getByRole('button', { name: '添加远程仓库', exact: true }).isDisabled(),
  );
  await release();
  await dialog.waitFor({ state: 'hidden' });
  await page.getByRole('button', { name: '远程仓库 2', exact: true }).click();
  const remoteRow = page
    .locator('[data-source-control-section="remotes"]')
    .getByText('team', { exact: true });
  await remoteRow.click({ button: 'right' });
  await page.getByRole('menuitem', { name: '编辑远程地址', exact: true }).click();
  check(
    'edit does not prefill display URLs',
    (await dialog.getByLabel('远程仓库地址', { exact: true }).inputValue()) === '',
  );
  await dialog.getByLabel('推送地址', { exact: true }).fill('/tmp/push.git');
  await dialog.getByRole('button', { name: '编辑远程地址', exact: true }).click();
  check(
    'untouched fetch URL omitted',
    !('url' in (await last())) && (await last()).pushUrl === '/tmp/push.git',
  );
  await release();
  await dialog.waitFor({ state: 'hidden' });
  await remoteRow.click({ button: 'right' });
  await page.getByRole('menuitem', { name: '移除远程仓库', exact: true }).click();
  check(
    'remove explains server preservation',
    (await dialog.textContent()).includes('不会删除服务器'),
  );
  await dialog.getByRole('button', { name: '取消', exact: true }).click();
  const remoteBranch = page
    .locator('[data-source-control-section="remotes"]')
    .getByRole('button', { name: 'team/main', exact: true });
  await remoteBranch.click({ button: 'right' });
  await page.getByRole('menuitem', { name: '检出并跟踪', exact: true }).click();
  await dialog.getByLabel('本地分支名称').fill('tracking-main');
  await dialog.getByRole('button', { name: '检出并跟踪', exact: true }).click();
  await dialog.waitFor({ state: 'hidden' });
  check('checkout uses canonical remote ref', (await last()).upstream === 'refs/remotes/team/main');
  await remoteBranch.click({ button: 'right' });
  await page.getByRole('menuitem', { name: '删除远程分支', exact: true }).click();
  check('remote delete names server target', (await dialog.textContent()).includes('team/main'));
  await dialog.getByRole('button', { name: '删除远程分支', exact: true }).click();
  check(
    'remote delete submits exact target',
    (await last()).action === 'delete-branch' && (await last()).branch === 'main',
  );
  await release();
  await dialog.waitFor({ state: 'hidden' });
  await page.getByRole('button', { name: '分支 1', exact: true }).click();
  await page.evaluate(() =>
    window.sourceActionsFixture.scenario({ localBranchAlias: 'heads/main' }),
  );
  await page
    .locator('[data-source-control-section="branches"]')
    .getByText('heads/main', { exact: true })
    .click({ button: 'right' });
  await page.getByRole('menuitem', { name: '设为上游分支', exact: true }).click();
  await dialog.getByLabel('目标远程仓库', { exact: true }).click();
  await page.getByRole('menuitemradio', { name: 'team', exact: true }).click();
  await dialog.getByLabel('远程分支', { exact: true }).click();
  await page.getByRole('menuitemradio', { name: 'main', exact: true }).click();
  await dialog.getByRole('button', { name: '设为上游分支', exact: true }).click();
  await dialog.waitFor({ state: 'hidden' });
  check('set upstream does not push', (await last()).action === 'set-upstream');
  check('set upstream uses actual local branch name', (await last()).branch === 'main');
  await page.evaluate(() => window.sourceActionsFixture.scenario({ upstream: 'team/main' }));
  await page.evaluate(() =>
    window.sourceActionsFixture.scenario({ localBranchAlias: 'heads/main' }),
  );
  await page
    .locator('[data-source-control-section="branches"]')
    .getByText('heads/main', { exact: true })
    .click({ button: 'right' });
  await page.getByRole('menuitem', { name: '取消上游分支', exact: true }).click();
  check(
    'unset upstream uses actual local branch name',
    (await last()).action === 'unset-upstream' && (await last()).branch === 'main',
  );
  await page.evaluate(() => window.sourceActionsFixture.scenario({ upstream: null }));
  const openPushTo = async () => {
    await page.getByRole('button', { name: '更多操作', exact: true }).nth(1).click();
    await page.getByRole('menuitem', { name: '推送到…', exact: true }).click();
  };
  await openPushTo();
  check(
    'no upstream defaults tracking on',
    await dialog.getByLabel('设为上游分支', { exact: true }).isChecked(),
  );
  await dialog.getByRole('button', { name: '取消', exact: true }).click();
  await page.evaluate(() => window.sourceActionsFixture.scenario({ upstream: 'team/main' }));
  await openPushTo();
  check(
    'existing upstream defaults tracking off',
    !(await dialog.getByLabel('设为上游分支', { exact: true }).isChecked()),
  );
  await dialog.getByLabel('目标远程仓库', { exact: true }).click();
  await page.getByRole('menuitemradio', { name: 'backup', exact: true }).click();
  await dialog.getByLabel('远程分支', { exact: true }).fill('review/topic');
  await page.evaluate(() => window.sourceActionsFixture.failRemote(true));
  await dialog.getByRole('button', { name: '推送到…', exact: true }).click();
  await release();
  await page.waitForFunction(
    () => !document.querySelector('[role="dialog"] button[type="submit"]').disabled,
  );
  check(
    'failed push retains target',
    (await dialog.getByLabel('远程分支', { exact: true }).inputValue()) === 'review/topic',
  );
  check(
    'push-to preserves upstream explicitly',
    (await last()).setUpstream === false && (await last()).remote === 'backup',
  );
  await page.evaluate(() => window.sourceActionsFixture.failRemote(false));
  await page.setViewportSize({ width: 420, height: 740 });
  await page.screenshot({ path: 'output/playwright/source-control-push-to.png' });
  check(
    'dialog fits narrow viewport',
    await dialog.evaluate((element) => element.getBoundingClientRect().right <= innerWidth),
  );
  await dialog.getByRole('button', { name: '取消', exact: true }).click();
  await page.evaluate(() =>
    window.sourceActionsFixture.scenario({ branch: null, head: 'detached-commit' }),
  );
  await page.getByRole('button', { name: '创建分支', exact: true }).click();
  await dialog.getByRole('textbox').fill('from-detached');
  await dialog.getByRole('button', { name: '确认', exact: true }).click();
  await dialog.waitFor({ state: 'hidden' });
  check('detached branch starts at HEAD', (await last()).startPoint === 'HEAD');
  await page.evaluate(() => window.sourceActionsFixture.scenario({ branch: 'main', head: null }));
  const unbornCreate = page.getByRole('button', { name: '创建分支', exact: true });
  check('unborn branch creation stays disabled', await unbornCreate.isDisabled());
  await unbornCreate.locator('..').hover();
  await page.getByRole('tooltip').filter({ hasText: '请先完成首次提交' }).waitFor();
  check('unborn branch explains its disabled state in a Tooltip', true);
  return checks;
}
