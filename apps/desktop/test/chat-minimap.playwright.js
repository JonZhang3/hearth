// Run with playwright-cli run-code --filename after opening test/chat-minimap.html.
async function runMinimapChecks(page) {
  await page.waitForFunction(() =>
    document.querySelector('#report')?.textContent?.startsWith('PASS'),
  );
  const checks = [];
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  const viewport = page.locator('[data-chat-viewport]');
  const track = page.locator('[data-chat-minimap] [role=scrollbar]');
  const rail = page.locator('[data-chat-minimap]');
  await track.focus();
  await page.keyboard.press('Home');
  await page.waitForTimeout(500);
  check('trusted Home', await viewport.evaluate((el) => el.scrollTop < 2));
  check(
    'manual navigation persists reading mode',
    await page.evaluate(async () => {
      const { useAppStore } = await import('/src/renderer/store/app-store.ts');
      return useAppStore.getState().chatScrollByThread['fixture-chat']?.followOutput === false;
    }),
  );
  await page.keyboard.press('End');
  await page.waitForTimeout(500);
  check(
    'trusted End',
    await viewport.evaluate((el) => Math.abs(el.scrollHeight - el.clientHeight - el.scrollTop) < 2),
  );
  const beforeStream = await viewport.evaluate((el) => el.scrollHeight);
  await page.getByRole('button', { name: 'Append streaming content', exact: true }).click();
  await page.waitForTimeout(400);
  check(
    'streaming content updates range',
    (await viewport.evaluate((el) => el.scrollHeight)) > beforeStream,
  );
  const oldTrackHeight = await track.evaluate((el) => el.clientHeight);
  await page.getByRole('button', { name: 'Grow Composer', exact: true }).click();
  await page.waitForTimeout(300);
  check(
    'Composer growth updates track inset',
    (await track.evaluate((el) => el.clientHeight)) < oldTrackHeight,
  );
  const anchor = rail.locator('button').last();
  await anchor.focus();
  await page.waitForTimeout(300);
  check(
    'keyboard preview with loaded numbering and time',
    (await page.locator('[data-slot=hover-card-content], [data-slot=popover-content]').count()) > 0,
  );
  if (await page.locator('[data-slot=popover-content]').count())
    await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await page.waitForTimeout(150);
  check(
    'jump target visibly highlighted',
    await page
      .locator('[data-chat-row]')
      .evaluateAll((els) => els.some((el) => el.getAnimations().length > 0)),
  );
  await page.waitForTimeout(900);
  check(
    'highlight clears',
    await page
      .locator('[data-chat-row]')
      .evaluateAll((els) => els.every((el) => el.getAnimations().length === 0)),
  );
  const box = await track.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height - 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2, box.y + 1, { steps: 12 });
  await page.mouse.up();
  await page.waitForTimeout(400);
  check('drag reaches top', await viewport.evaluate((el) => el.scrollTop < 2));
  await page.mouse.move(900, 400);
  await track.focus();
  await page.waitForTimeout(200);
  await page.getByRole('button', { name: 'Prepend history', exact: true }).click();
  await page.waitForTimeout(500);
  check('history remains represented', (await rail.locator('button').count()) > 5);
  await page.getByRole('button', { name: 'Dense questions', exact: true }).click();
  await page.waitForTimeout(500);
  const beforeWidthChange = await viewport.evaluate((el) => ({
    scrollTop: el.scrollTop,
    scrollHeight: el.scrollHeight,
    thumbTransform: document.querySelector('.chat-minimap-thumb').style.transform,
  }));
  await viewport.evaluate((el) => {
    el.style.width = '90%';
  });
  await page.waitForTimeout(500);
  check(
    'width-only resize preserves the latest scroll mapping',
    await viewport.evaluate(
      (el, before) =>
        el.scrollTop === before.scrollTop &&
        el.scrollHeight === before.scrollHeight &&
        document.querySelector('.chat-minimap-thumb').style.transform === before.thumbTransform,
      beforeWidthChange,
    ),
  );
  await viewport.evaluate((el) => {
    el.style.width = '';
  });
  await page.waitForTimeout(500);
  const grouped = page.getByRole('button', { name: /个已加载提问/ }).first();
  await grouped.click();
  await page.waitForTimeout(300);
  const content = page.locator('[data-slot=popover-content]');
  check('dense group offers individual choices', (await content.locator('button').count()) > 1);
  await grouped.focus();
  await page.keyboard.press('ArrowDown');
  check(
    'group choices are keyboard reachable',
    await content
      .locator('button')
      .first()
      .evaluate((el) => el === document.activeElement),
  );
  await page.keyboard.press('Enter');
  await page.waitForTimeout(400);
  check('group selection closes preview', (await content.count()) === 0);
  // Drag starting on a message marker must suppress its click and preview.
  const marker = rail.locator('button').nth(Math.floor((await rail.locator('button').count()) / 2));
  const markerBox = await marker.boundingBox();
  await page.mouse.move(markerBox.x + 12, markerBox.y + 6);
  await page.mouse.down();
  await page.mouse.move(markerBox.x + 12, markerBox.y + 12);
  await rail.evaluate((el) => el.releasePointerCapture(1));
  await page.mouse.move(markerBox.x + 12, box.y + 1, { steps: 15 });
  check('anchor drag closes navigation preview', (await content.count()) === 0);
  await page.mouse.up();
  await page.mouse.move(900, 400);
  await page.waitForTimeout(400);
  check('anchor drag suppresses click', (await content.count()) === 0);
  check(
    'drag continues after premature pointer capture loss',
    await viewport.evaluate((el) => el.scrollTop < 2),
  );
  await page.mouse.move(900, 400);
  await page.waitForTimeout(200);
  await page.getByRole('button', { name: 'Toggle theme', exact: true }).click();
  await page.screenshot({ path: 'output/playwright/chat-minimap-dark.png' });
  await page.getByRole('button', { name: 'Toggle theme', exact: true }).click();
  await page.screenshot({ path: 'output/playwright/chat-minimap-light.png' });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await track.focus();
  await page.keyboard.press('Home');
  await page.waitForTimeout(300);
  check('reduced motion navigation', await viewport.evaluate((el) => el.scrollTop < 2));
  await page.getByRole('button', { name: 'Sparse long reply', exact: true }).click();
  await page.waitForTimeout(400);
  check(
    'two questions and one long reply use only 36px',
    await track.evaluate((el) => el.clientHeight === 36),
  );
  check('sparse questions remain separate anchors', (await rail.locator('button').count()) === 2);
  check(
    'long reply creates one background marker',
    (await rail.locator('[aria-hidden=true] > span').count()) === 3,
  );
  const sparseBox = await track.boundingBox();
  const availableBox = await rail.boundingBox();
  check(
    'compact overview is vertically centered in the available area',
    Math.abs(sparseBox.y + sparseBox.height / 2 - availableBox.y - availableBox.height / 2) < 1,
  );
  await page.mouse.move(sparseBox.x + 20, sparseBox.y + 10);
  await page.mouse.down();
  await page.mouse.move(sparseBox.x + 20, sparseBox.y + sparseBox.height - 1, { steps: 12 });
  await page.mouse.up();
  await page.waitForTimeout(400);
  check(
    'compact rail can still drag to the end',
    await viewport.evaluate((el) => Math.abs(el.scrollTop - el.scrollHeight + el.clientHeight) < 2),
  );
  await page.mouse.move(900, 400);
  await page.waitForTimeout(200);
  await page.screenshot({ path: 'output/playwright/chat-minimap-compact.png' });
  await page.getByRole('button', { name: 'Add question', exact: true }).click();
  await page.waitForTimeout(300);
  const expandedBox = await track.boundingBox();
  check(
    'added conversation content expands equally upwards and downwards',
    Math.abs(
      sparseBox.y -
        expandedBox.y -
        (expandedBox.y + expandedBox.height - sparseBox.y - sparseBox.height),
    ) < 1 && expandedBox.height > sparseBox.height,
  );
  check(
    'overview keeps its center while growing',
    Math.abs(expandedBox.y + expandedBox.height / 2 - sparseBox.y - sparseBox.height / 2) < 1,
  );
  await page.evaluate(async () => {
    const { useAppStore } = await import('/src/renderer/store/app-store.ts');
    const current = useAppStore.getState().chatThreads['fixture-chat'];
    const sample = current.snapshot.messages[0];
    const messages = Array.from({ length: 2000 }, (_, i) => ({
      ...sample,
      id: `long-history-${i}`,
      ordinal: i,
      content: `Question ${i}`,
    }));
    useAppStore.setState({
      chatThreads: {
        'fixture-chat': { ...current, snapshot: { ...current.snapshot, messages } },
      },
    });
  });
  await page.waitForTimeout(800);
  await viewport.evaluate((el) => {
    el.scrollTop = 0;
  });
  await page.waitForTimeout(500);
  await page.evaluate(() => {
    window.minimapOriginalDateFormat = Date.prototype.toLocaleString;
    window.minimapDateFormatCalls = 0;
    Date.prototype.toLocaleString = function (...args) {
      window.minimapDateFormatCalls++;
      return window.minimapOriginalDateFormat.apply(this, args);
    };
  });
  try {
    await viewport.evaluate((el) => {
      el.scrollTop = 500;
    });
    await page.waitForTimeout(500);
    check(
      'closed previews do no date formatting while scrolling long history',
      await page.evaluate(() => window.minimapDateFormatCalls === 0),
    );
    await rail.locator('button').first().focus();
    await page.waitForTimeout(300);
    check(
      'opening a grouped preview generates its content on demand',
      await page.evaluate(
        () =>
          window.minimapDateFormatCalls > 0 &&
          document.querySelector('[data-slot=popover-content] button') !== null,
      ),
    );
  } finally {
    await page.evaluate(() => {
      Date.prototype.toLocaleString = window.minimapOriginalDateFormat;
      delete window.minimapOriginalDateFormat;
      delete window.minimapDateFormatCalls;
    });
  }
  await page.getByRole('button', { name: 'Short conversation', exact: true }).click();
  await page.waitForTimeout(400);
  check(
    'non-overflowing conversation hides overview',
    await rail.evaluate((el) => getComputedStyle(el).visibility === 'hidden'),
  );
  return { fixture: await page.locator('#report').textContent(), interactionChecks: checks };
}
