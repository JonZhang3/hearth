// Run through playwright-cli run-code after opening source-control-actions.html.
async function checkBranchIndicators(page) {
  page.setDefaultTimeout(8000);
  await page.setViewportSize({ width: 420, height: 900 });
  await page.reload();
  await page.evaluate(() =>
    window.sourceActionsFixture.scenario({
      branchIndicators: { ahead: 3, behind: 100, inUse: true },
    }),
  );
  await page.getByRole('button', { name: '分支 1', exact: true }).click();
  const section = page.locator('[data-source-control-section="branches"]');
  const ahead = section.getByRole('img', { name: '比 team/main 领先 3 个提交', exact: true });
  const behind = section.getByRole('img', { name: '比 team/main 落后 100 个提交', exact: true });
  const occupiedLabel = '已在另一个 worktree 中检出，请前往该 worktree 使用此分支。';
  const occupied = section.getByRole('img', { name: occupiedLabel, exact: true });
  const checks = [];
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  for (const dark of [false, true]) {
    await page.evaluate((value) => document.documentElement.classList.toggle('dark', value), dark);
    await behind.hover();
    await page.getByRole('tooltip').filter({ hasText: '比 team/main 落后 100 个提交' }).waitFor();
    check(
      'behind tooltip includes Fetch freshness',
      (await page.getByRole('tooltip').textContent()).includes('Fetch'),
    );
    check(
      'direction colors differ',
      (await ahead.evaluate((element) => getComputedStyle(element).color)) !==
        (await behind.evaluate((element) => getComputedStyle(element).color)),
    );
    await page
      .getByRole('tooltip')
      .evaluate((element) =>
        Promise.all(
          element.getAnimations({ subtree: true }).map((animation) => animation.finished),
        ),
      );
    await page.screenshot({
      path: `output/playwright/branch-indicators-${dark ? 'dark' : 'light'}.png`,
    });
    await page.keyboard.press('Escape');
    await page.mouse.move(415, 450, { steps: 10 });
    await page
      .getByRole('tooltip')
      .filter({ hasText: '比 team/main 落后 100 个提交' })
      .waitFor({ state: 'hidden' });
    await occupied.hover();
    await page.getByRole('tooltip').filter({ hasText: occupiedLabel }).waitFor();
    check('worktree indicator uses an icon', (await occupied.locator('svg').count()) === 1);
    check('old dot is removed', !(await occupied.textContent()).includes('●'));
    await page.keyboard.press('Escape');
    await page.mouse.move(415, 450, { steps: 10 });
    await page.getByRole('tooltip').filter({ hasText: occupiedLabel }).waitFor({ state: 'hidden' });
  }
  await page.mouse.move(0, 0);
  await page.keyboard.press('Escape');
  await ahead.focus();
  await page.getByRole('tooltip').filter({ hasText: '比 team/main 领先 3 个提交' }).waitFor();
  check('keyboard focus opens synchronization tooltip', true);
  await page.keyboard.press('Tab');
  check(
    'Tab reaches behind status',
    await behind.evaluate((element) => document.activeElement === element),
  );
  await page.keyboard.press('Tab');
  await page.getByRole('tooltip').filter({ hasText: occupiedLabel }).waitFor();
  check(
    'Tab reaches worktree status and opens its tooltip',
    await occupied.evaluate((element) => document.activeElement === element),
  );
  check(
    'status inspection performs no mutation',
    await page.evaluate(() => window.sourceActionsFixture.calls.length === 0),
  );
  await page.keyboard.press('Escape');
  await page.evaluate(() =>
    window.sourceActionsFixture.scenario({
      branchIndicators: { ahead: 0, behind: 0, inUse: false },
    }),
  );
  const indicators = section.locator('[role="img"][tabindex="0"]');
  await indicators.first().waitFor({ state: 'hidden' });
  check('zero counts and current-worktree occupancy are hidden', (await indicators.count()) === 0);
  return checks;
}
