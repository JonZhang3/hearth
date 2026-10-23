// Run through playwright-cli run-code after opening source-control-actions.html.
async function checkSharedWorktreeInvalidation(page) {
  page.setDefaultTimeout(8000);
  await page.reload();
  const checks = [];
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  const dialog = page.getByRole('dialog');
  // Reproduce a local mutation rejected while another worktree owns the repository lock.
  await page.getByRole('button', { name: '创建分支', exact: true }).click();
  await dialog.getByRole('textbox').fill('busy-rejected');
  await page.evaluate(() => window.sourceActionsFixture.failBranch(true));
  await dialog.getByRole('button', { name: '确认', exact: true }).click();
  await page.waitForFunction(
    () =>
      window.sourceActionsFixture.calls.length === 1 &&
      !document.querySelector('[role="dialog"] button:last-child').disabled,
  );
  await dialog.getByRole('button', { name: '取消', exact: true }).click();
  await page.getByRole('button', { name: '分支 1', exact: true }).waitFor();
  await page.evaluate(() => {
    window.sourceActionsFixture.sharedFetchCompleted();
    window.sourceActionsFixture.emitGitChanged('repository');
  });
  // This must refresh while the five-second local mutation suppression window is still active.
  await page.getByRole('button', { name: '分支 2', exact: true }).waitFor({ timeout: 3000 });
  check('shared branch changes bypass local mutation suppression', true);
  await page.waitForFunction(
    () => window.sourceActionsFixture.snapshot().status.behind === 2,
    undefined,
    { timeout: 3000 },
  );
  check(
    'shared invalidation refreshes behind counts',
    await page.evaluate(() => window.sourceActionsFixture.snapshot().status.behind === 2),
  );
  check(
    'shared invalidation refreshes the upstream',
    await page.evaluate(
      () => window.sourceActionsFixture.snapshot().status.upstream === 'team/main',
    ),
  );
  return checks;
}
