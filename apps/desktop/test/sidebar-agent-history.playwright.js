// Run with playwright-cli run-code --filename after opening sidebar-agent-history.html.
async function runSidebarHistoryChecks(page) {
  const checks = [];
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  await page.setViewportSize({ width: 900, height: 500 });
  await page.reload();
  const expand = page.getByRole('button', { name: '展开显示', exact: true });
  const collapse = page.getByRole('button', { name: '折叠', exact: true });
  await expand.waitFor();
  check(
    'first page reads only eight summaries',
    await page.evaluate(
      () =>
        window.sidebarHistory.state().items.length === 8 &&
        window.sidebarHistory.reads.length === 1,
    ),
  );
  check('collapse is absent before expansion', (await collapse.count()) === 0);
  await expand.click();
  await page.waitForFunction(() => window.sidebarHistory.state().items.length === 16);
  check(
    'click appends exactly one page',
    await page.evaluate(() => window.sidebarHistory.reads.length === 2),
  );
  await collapse.scrollIntoViewIfNeeded();
  const geometry = await expand.evaluate((button) => {
    const row = button.parentElement;
    const icon = row.querySelector('button[aria-label="折叠"]');
    const left = button.getBoundingClientRect();
    const right = icon.getBoundingClientRect();
    const bounds = row.getBoundingClientRect();
    return {
      left: left.left - bounds.left,
      right: bounds.right - right.right,
      centers: Math.abs((left.top + left.bottom) / 2 - (right.top + right.bottom) / 2),
      gap: right.left - left.right,
    };
  });
  check(
    'controls align to both row edges and share a centerline',
    geometry.left === 0 && geometry.right === 0 && geometry.centers < 1 && geometry.gap > 30,
  );
  check(
    'collapse is icon-only',
    (await collapse.innerText()).trim() === '' && (await collapse.locator('svg').count()) === 1,
  );
  await collapse.hover();
  await page.getByRole('tooltip', { name: '折叠', exact: true }).waitFor();
  check('collapse has a localized tooltip', true);
  await collapse.focus();
  await page.keyboard.press('Enter');
  await page.waitForFunction(
    () =>
      window.sidebarHistory.state().visibleCount === 8 &&
      document.activeElement?.textContent === '展开显示',
  );
  const visible = await expand.evaluate((button) => {
    const rect = button.getBoundingClientRect();
    const scroll = document.querySelector('[data-testid="history-scroll"]').getBoundingClientRect();
    return rect.top >= scroll.top && rect.bottom <= scroll.bottom;
  });
  check('keyboard collapse restores focus and keeps the footer in view', visible);
  await expand.click();
  check(
    're-expansion reuses the cached page',
    await page.evaluate(
      () =>
        window.sidebarHistory.state().visibleCount === 16 &&
        window.sidebarHistory.reads.length === 2,
    ),
  );
  await page.evaluate(() => window.sidebarHistory.fail());
  await expand.click();
  const retry = page.getByRole('button', { name: '重试', exact: true });
  await retry.waitFor();
  check(
    'failure retains loaded rows',
    await page.evaluate(() => window.sidebarHistory.state().items.length === 16),
  );
  await retry.click();
  await page.waitForFunction(() => window.sidebarHistory.state().items.length === 24);
  check(
    'retry uses the same cursor',
    await page.evaluate(
      () =>
        JSON.stringify(window.sidebarHistory.reads[2].cursor) ===
        JSON.stringify(window.sidebarHistory.reads[3].cursor),
    ),
  );
  await page.evaluate(() => window.sidebarHistory.delay(300));
  await expand.click();
  await collapse.click();
  await page.waitForFunction(
    () =>
      !window.sidebarHistory.state().loading && window.sidebarHistory.state().items.length === 27,
  );
  check(
    'late page is cached without reopening',
    await page.evaluate(() => window.sidebarHistory.state().visibleCount === 8),
  );
  for (let index = 0; index < 3; index++) await expand.click();
  await expand.waitFor({ state: 'hidden' });
  check(
    'end of history keeps only the collapse icon',
    (await collapse.count()) === 1 &&
      (await page.evaluate(() => window.sidebarHistory.reads.length === 5)),
  );
  await page.evaluate(() =>
    document
      .querySelector('[data-slot="sidebar-wrapper"]')
      .style.setProperty('--sidebar-width', '220px'),
  );
  await collapse.scrollIntoViewIfNeeded();
  check(
    'narrow sidebar does not overflow horizontally',
    await page
      .getByTestId('history-scroll')
      .evaluate((element) => element.scrollWidth <= element.clientWidth),
  );
  await page.screenshot({ path: 'output/playwright/sidebar-history-end.png' });
  await collapse.click();
  await expand.click();
  await collapse.scrollIntoViewIfNeeded();
  await page.screenshot({ path: 'output/playwright/sidebar-history-expanded.png' });
  await page.evaluate(() => document.documentElement.classList.add('dark'));
  await page.screenshot({ path: 'output/playwright/sidebar-history-dark.png' });
  await page.reload();
  await expand.waitFor();
  await expand.click();
  await page.waitForFunction(() => window.sidebarHistory.state().items.length === 16);
  const promoted = await page.evaluate(() => window.sidebarHistory.promote(10));
  await page.waitForFunction(
    () => window.sidebarHistory.reads.length === 4 && !window.sidebarHistory.state().loading,
  );
  check(
    'second-page Chat moves to the top while two pages stay expanded',
    await page.evaluate((id) => {
      const state = window.sidebarHistory.state();
      return (
        state.visibleCount === 16 &&
        state.items[0].threadId === id &&
        new Set(state.items.map((item) => item.threadId)).size === 16 &&
        JSON.stringify(state.items.map((item) => item.threadId)) ===
          JSON.stringify(window.sidebarHistory.order().slice(0, 16))
      );
    }, promoted),
  );
  check(
    'rendered first row follows the promoted Chat',
    (await page.locator('[data-chat]').first().getAttribute('data-chat')) === promoted,
  );
  await collapse.click();
  await page.waitForFunction(() => window.sidebarHistory.state().visibleCount === 8);
  const afterCollapse = await page.evaluate(() => window.sidebarHistory.promote(12));
  await page.waitForFunction(
    () => window.sidebarHistory.reads.length === 5 && !window.sidebarHistory.state().loading,
  );
  check(
    'promotion after collapse refreshes only the first page',
    await page.evaluate(
      (id) =>
        window.sidebarHistory.state().visibleCount === 8 &&
        window.sidebarHistory.state().items.length === 8 &&
        window.sidebarHistory.state().items[0].threadId === id,
      afterCollapse,
    ),
  );
  await expand.click();
  await page.waitForFunction(
    () => window.sidebarHistory.reads.length === 6 && !window.sidebarHistory.state().loading,
  );
  check(
    'expansion after promotion has no missing or duplicate Chats',
    await page.evaluate(
      () =>
        JSON.stringify(window.sidebarHistory.state().items.map((item) => item.threadId)) ===
        JSON.stringify(window.sidebarHistory.order().slice(0, 16)),
    ),
  );
  const collapsePendingPage = async (fail = false) => {
    await page.reload();
    await expand.waitFor();
    await page.evaluate((shouldFail) => {
      window.sidebarHistory.delay(1200);
      if (shouldFail) window.sidebarHistory.fail();
    }, fail);
    await expand.click();
    await collapse.focus();
    await page.keyboard.press('Enter');
    await page.waitForFunction(
      () =>
        window.sidebarHistory.state().visibleCount === 8 &&
        document.activeElement?.getAttribute('role') === 'group',
    );
  };
  await collapsePendingPage();
  check(
    'keyboard collapse retains focus on the operation group while the button is disabled',
    await page.evaluate(
      () =>
        window.sidebarHistory.state().loading &&
        document.activeElement?.getAttribute('role') === 'group',
    ),
  );
  await page.waitForFunction(
    () =>
      !window.sidebarHistory.state().loading && document.activeElement?.textContent === '展开显示',
  );
  check(
    'completion restores focus to the enabled expand action',
    await expand.evaluate((button) => !button.disabled && document.activeElement === button),
  );
  await collapsePendingPage();
  const chat = page.getByRole('button', { name: 'Conversation 8', exact: true });
  await chat.focus();
  await page.waitForFunction(() => !window.sidebarHistory.state().loading);
  check(
    'completion never takes focus back after the user moves to a Chat',
    await chat.evaluate((button) => document.activeElement === button),
  );
  await collapsePendingPage(true);
  await page.waitForFunction(
    () => !window.sidebarHistory.state().loading && document.activeElement?.textContent === '重试',
  );
  check(
    'failure restores focus to the enabled retry action',
    await page
      .getByRole('button', { name: '重试', exact: true })
      .evaluate((button) => !button.disabled && document.activeElement === button),
  );
  for (const change of ['create', 'send', 'replace-empty', 'replace-empty-fx']) {
    await page.reload();
    await expand.waitFor();
    if (change.startsWith('replace-empty')) {
      await page.evaluate(() => window.sidebarHistory.create());
      await page.waitForFunction(() => !window.sidebarHistory.state().loading);
    }
    await page.mouse.move(600, 100);
    await page.evaluate(async () => {
      for (let frame = 0; frame < 12; frame++) await new Promise(requestAnimationFrame);
    });
    const frames = await page.evaluate(async (kind) => {
      const button = [...document.querySelectorAll('button')].find(
        (candidate) => candidate.textContent === '展开显示',
      );
      const footer = button.parentElement;
      const scroll = document.querySelector('[data-testid="history-scroll"]');
      const header = scroll.firstElementChild;
      const sample = () => ({
        width: button.getBoundingClientRect().width,
        opacity: getComputedStyle(button).opacity,
        background: getComputedStyle(button).backgroundColor,
        color: getComputedStyle(button).color,
        label: button.textContent,
        spinner: Boolean(button.querySelector('svg')),
        connected: button.isConnected && footer.isConnected && button.parentElement === footer,
        scrollTop: scroll.scrollTop,
        headerTop: header.getBoundingClientRect().top,
        footerTop: footer.getBoundingClientRect().top,
        count: document.querySelectorAll('[data-chat]').length,
        loading: window.sidebarHistory.state().loading,
      });
      const before = sample();
      const samples = [];
      window.sidebarHistory.delay(300);
      const changedId =
        kind === 'create'
          ? window.sidebarHistory.create()
          : kind === 'send'
            ? window.sidebarHistory.promote(5)
            : window.sidebarHistory.replaceEmpty(kind === 'replace-empty-fx');
      let loadingSeen = false;
      let completedFrames = 0;
      for (let frame = 0; frame < 180; frame++) {
        await new Promise(requestAnimationFrame);
        const current = sample();
        samples.push(current);
        loadingSeen ||= current.loading;
        completedFrames = loadingSeen && !current.loading ? completedFrames + 1 : 0;
        if (completedFrames >= 3) break;
      }
      return {
        before,
        samples,
        loadingSeen,
        complete: completedFrames >= 3,
        firstId: window.sidebarHistory.state().items[0]?.threadId,
        changedId,
      };
    }, change);
    check(
      `${change}: the actual background reconciliation completed`,
      frames.loadingSeen &&
        frames.complete &&
        (change.startsWith('replace-empty')
          ? frames.firstId !== frames.changedId
          : frames.firstId === frames.changedId),
    );
    check(
      `${change}: the pagination label, width, opacity and hover colors stay stable on every frame`,
      frames.samples.every(
        (frame) =>
          frame.label === frames.before.label &&
          !frame.spinner &&
          frame.opacity === frames.before.opacity &&
          frame.background === frames.before.background &&
          frame.color === frames.before.color &&
          Math.abs(frame.width - frames.before.width) < 0.1,
      ),
    );
    check(
      `${change}: the footer and Workspace stay mounted without viewport jumps`,
      frames.samples.every(
        (frame) =>
          frame.connected &&
          Math.abs(frame.scrollTop - frames.before.scrollTop) < 0.5 &&
          Math.abs(frame.headerTop - frames.before.headerTop) < 0.5,
      ),
    );
    if (change === 'create') {
      check(
        'creating a Chat keeps all eight existing rows visible throughout reconciliation',
        frames.before.count === 8 && frames.samples.every((frame) => frame.count === 9),
      );
    }
    if (change.startsWith('replace-empty')) {
      check(
        `${change}: removes one extra row without a shrink-and-refill bounce`,
        frames.samples.every(
          (frame) =>
            frame.footerTop <= frames.before.footerTop + 0.5 &&
            frame.footerTop >= frames.before.footerTop - 30.5,
        ),
      );
      check(
        `${change}: removes its interaction immediately and keeps the original eight Chats`,
        frames.before.count === 9 &&
          frames.samples.every((frame) => frame.count === 8) &&
          frames.samples.at(-1).count === 8 &&
          (await page.locator(`[data-chat="${frames.changedId}"]`).count()) === 0,
      );
    }
  }
  for (const temporary of [false, true]) {
    await page.reload();
    await expand.waitFor();
    if (temporary) {
      await page.evaluate(() => window.sidebarHistory.create());
      await page.waitForFunction(() => !window.sidebarHistory.state().loading);
    }
    const trace = await page.evaluate(async () => {
      const original = [...document.querySelectorAll('[data-chat]')].slice(1);
      const sample = () => original.every((row) => row.isConnected);
      window.sidebarHistory.delay(75);
      window.sidebarHistory.replaceEmpty('manual');
      // Let the removal commit before a new arrival, while the ghost still holds its slot.
      for (let frame = 0; frame < 6; frame++) await new Promise(requestAnimationFrame);
      const created = window.sidebarHistory.create();
      const samples = [];
      for (let frame = 0; frame < 30; frame++) {
        await new Promise(requestAnimationFrame);
        samples.push(sample());
      }
      const loading = window.sidebarHistory.state().loading;
      const newChatVisible = Boolean(document.querySelector(`[data-chat="${created}"]`));
      window.sidebarHistory.finishDeparture();
      for (let frame = 0; frame < 30; frame++) {
        await new Promise(requestAnimationFrame);
        samples.push(sample());
      }
      return { samples, loading, newChatVisible };
    });
    check(
      `new Chat during ${temporary ? 'temporary' : 'history'} removal keeps every surviving original row mounted`,
      trace.samples.every(Boolean),
    );
    check(
      `new Chat during ${temporary ? 'temporary' : 'history'} removal stays visible after reconciliation`,
      trace.newChatVisible && !trace.loading,
    );
  }
  for (const latency of [50, 600]) {
    await page.reload();
    await expand.waitFor();
    const trace = await page.evaluate(async (delay) => {
      const second = document.querySelector('[data-chat="chat-026"]');
      const footer = document.querySelector('[role="group"][aria-label="展开显示"]');
      const before = {
        secondTop: second.getBoundingClientRect().top,
        footerTop: footer.getBoundingClientRect().top,
      };
      window.sidebarHistory.delay(delay);
      window.sidebarHistory.replaceEmpty('manual');
      const start = performance.now();
      const samples = [];
      let released = false;
      while (performance.now() - start < 1000) {
        await new Promise(requestAnimationFrame);
        if (!released && performance.now() - start >= 200) {
          window.sidebarHistory.finishDeparture();
          released = true;
        }
        samples.push({
          held: !released,
          secondTop: second.getBoundingClientRect().top,
          footerTop: footer.getBoundingClientRect().top,
          loading: window.sidebarHistory.state().loading,
        });
      }
      return {
        before,
        samples,
        count: document.querySelectorAll('[data-chat]').length,
        removed: Boolean(document.querySelector('[data-chat="chat-027"]')),
      };
    }, latency);
    check(
      `departure with ${latency}ms history: neighbours stay put until the ghost finishes`,
      trace.samples.some((sample) => sample.held) &&
        trace.samples
          .filter((sample) => sample.held)
          .every((sample) => Math.abs(sample.secondTop - trace.before.secondTop) < 0.5),
    );
    check(
      `departure with ${latency}ms history: footer never reserves the removed row twice`,
      trace.samples.every((sample) => Math.abs(sample.footerTop - trace.before.footerTop) < 0.5),
    );
    check(
      `departure with ${latency}ms history: release fills eight Chats and closes the original gap`,
      trace.count === 8 &&
        !trace.removed &&
        !trace.samples.at(-1).loading &&
        Math.abs(trace.samples.at(-1).secondTop - trace.before.secondTop + 30) < 0.5,
    );
  }
  await page.reload();
  await expand.waitFor();
  await expand.click();
  await page.waitForFunction(() => window.sidebarHistory.state().items.length === 16);
  await page.getByTestId('history-scroll').evaluate((element) => {
    element.scrollTop = 300;
  });
  const readingAnchor = await page.evaluate(async () => {
    for (let frame = 0; frame < 4; frame++) await new Promise(requestAnimationFrame);
    const scroll = document.querySelector('[data-testid="history-scroll"]');
    const bounds = scroll.getBoundingClientRect();
    const row = [...document.querySelectorAll('[data-chat]')].find((item) => {
      const rect = item.getBoundingClientRect();
      return rect.bottom > bounds.top && rect.top < bounds.bottom;
    });
    return { id: row.getAttribute('data-chat'), top: row.getBoundingClientRect().top };
  });
  await page.evaluate(() => window.sidebarHistory.promote(12));
  await page.waitForFunction(
    () => window.sidebarHistory.reads.length === 4 && !window.sidebarHistory.state().loading,
  );
  await page.evaluate(
    () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
  );
  const readingTop = await page
    .locator(`[data-chat="${readingAnchor.id}"]`)
    .evaluate((row) => row.getBoundingClientRect().top);
  check(
    'rank changes preserve the reading position when the list beginning is above the viewport',
    Math.abs(readingTop - readingAnchor.top) < 1,
  );
  return { checks, geometry };
}
