// Run through playwright-cli run-code after opening source-control-actions.html.
async function checkSourceControlTooltips(page) {
  page.setDefaultTimeout(8000);
  await page.setViewportSize({ width: 420, height: 900 });
  await page.reload();
  const checks = [];
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  const hoverTip = async (control, text, disabled = false) => {
    await page.keyboard.press('Escape');
    await page.mouse.move(415, 450, { steps: 10 });
    await (disabled ? control.locator('..') : control).hover();
    await page.getByRole('tooltip').filter({ hasText: text }).waitFor();
    check(`${text} uses a Tooltip`, true);
    check(`${text} has no native title`, (await control.getAttribute('title')) === null);
  };
  for (const name of ['创建分支', '添加远程仓库', '抓取全部']) {
    await hoverTip(page.getByRole('button', { name, exact: true }), name);
  }
  await hoverTip(
    page.getByRole('button', { name: '提交历史范围', exact: true }),
    '当前由对比分支控制',
    true,
  );
  await page.keyboard.press('Escape');
  const generate = page.getByRole('button', { name: '生成提交消息', exact: true });
  const bounds = await generate.boundingBox();
  await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2, { steps: 10 });
  await page.getByRole('tooltip').filter({ hasText: '请先在' }).waitFor({ state: 'hidden' });
  check(
    'disabled generation control does not show an added explanation',
    await generate.isDisabled(),
  );
  const more = page.getByRole('button', { name: '更多操作', exact: true }).first();
  await hoverTip(more, '更多操作');
  await more.click();
  await page.getByRole('menu').waitFor();
  check('Tooltip does not block menu clicks', true);
  check('Tooltip closes when its menu opens', (await page.getByRole('tooltip').count()) === 0);
  await page.keyboard.press('Escape');
  await page.mouse.move(415, 450, { steps: 10 });
  const create = page.getByRole('button', { name: '创建分支', exact: true });
  await create.focus();
  await page.getByRole('tooltip').filter({ hasText: '创建分支' }).waitFor();
  check('enabled buttons show a Tooltip on keyboard focus', true);
  await page.keyboard.press('Escape');
  await page.evaluate(() => window.sourceActionsFixture.scenario({ head: null }));
  await hoverTip(create, '请先完成首次提交', true);
  await create.locator('..').focus();
  await page.getByRole('tooltip').filter({ hasText: '请先完成首次提交' }).waitFor();
  check('disabled buttons explain their state on focus', await create.isDisabled());
  check(
    'viewing Tooltips performs no mutation',
    await page.evaluate(() => window.sourceActionsFixture.calls.length === 0),
  );
  await page.screenshot({ path: 'output/playwright/source-control-disabled-tooltip.png' });
  return checks;
}
