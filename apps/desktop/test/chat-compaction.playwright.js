// Run with playwright-cli run-code --filename after opening test/chat-message-queue.html.
async function runCompactionChecks(page) {
  const checks = [];
  const check = (name, passed) => {
    if (!passed) throw new Error(name);
    checks.push(name);
  };
  for (const trigger of ['manual', 'auto']) {
    await page.reload();
    await page.waitForFunction(() => document.querySelector('#report')?.textContent === 'Ready');
    await page.evaluate((value) => window.chatQueueFixture.compaction(value), trigger);
    const editor = page.getByRole('combobox');
    check(`${trigger}: editable Composer`, await editor.isEditable());
    await editor.fill(`Queued during ${trigger} compaction`);
    await page.keyboard.press('Enter');
    await page.waitForFunction(() => window.chatQueueFixture.state().queue.items.length === 1);
    check(
      `${trigger}: Enter queues without optimistic turn`,
      await page.evaluate(() => {
        const state = window.chatQueueFixture.state();
        return !state.optimisticMessage && state.draft === '';
      }),
    );
    await editor.fill('A second message');
    await page.getByRole('button', { name: '发送消息', exact: true }).click();
    await page.waitForFunction(() => window.chatQueueFixture.state().queue.items.length === 2);
    check(`${trigger}: send button queues`, true);
    await editor.fill('New unsent draft');
    // This isolated Chat View does not mount the Workbench shortcut dispatcher.
    await page.evaluate(() => window.chatQueueFixture.stop());
    await page.waitForFunction(() => window.chatQueueFixture.state().queue.paused);
    check(
      `${trigger}: Stop preserves draft and queue`,
      await page.evaluate(() => {
        const state = window.chatQueueFixture.state();
        return (
          state.draft === 'New unsent draft' &&
          state.queue.items.length === 2 &&
          state.queue.reason === 'stopped'
        );
      }),
    );
  }
  await page.reload();
  await page.waitForFunction(() => document.querySelector('#report')?.textContent === 'Ready');
  await page.evaluate(() => window.chatQueueFixture.compaction('manual'));
  const editor = page.getByRole('combobox');
  await page.getByRole('button', { name: '停止响应', exact: true }).click();
  await page.waitForFunction(() => window.chatQueueFixture.state().queue.paused);
  check('manual: empty Composer retains Stop button', true);
  await page.evaluate(() => window.chatQueueFixture.compaction('manual'));
  await editor.fill('Take this back');
  await page.keyboard.press('Enter');
  await page.waitForFunction(() => window.chatQueueFixture.state().queue.items.length === 1);
  await page.getByRole('button', { name: '移回输入框修改', exact: true }).click();
  await page.waitForFunction(() => window.chatQueueFixture.state().draft === 'Take this back');
  check(
    'manual: take queued message back into draft',
    await page.evaluate(() => window.chatQueueFixture.state().queue.items.length === 0),
  );
  return { interactionChecks: checks };
}
