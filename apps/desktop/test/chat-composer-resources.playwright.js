// Run with playwright-cli run-code --filename after opening test/chat-composer-resources.html.
async function runComposerResourceChecks(page) {
  page.setDefaultTimeout(10_000);
  const checks = [];
  const check = (name, condition) => {
    if (!condition) throw new Error(name);
    checks.push(name);
  };
  await page.setViewportSize({ width: 1100, height: 850 });
  const input = page.getByRole('combobox');
  const replaceDraft = async (text) => {
    await input.focus();
    await input.press('ControlOrMeta+A');
    await input.press('Backspace');
    await input.pressSequentially(text);
  };
  await replaceDraft('/');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length > 60);
  await page.evaluate(() => window.composerResourcesFixture.assertComplete());
  check('plugins are grouped once before commands and Skills', true);
  await replaceDraft('Please inspect /');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 6);
  check(
    'inline completion only offers Skills and plugin Skills',
    await page
      .locator('[cmdk-item]')
      .evaluateAll((rows) => rows.every((row) => row.dataset.value.startsWith('skill:'))),
  );
  await replaceDraft('Please inspect /catalog-command');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 0);
  check('inline completion does not offer standalone Provider commands', true);
  await replaceDraft('Please inspect /catalog-skill-0');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 1);
  await input.press('Enter');
  await page.waitForFunction(
    () => window.composerResourcesFixture.draft()?.trim() === 'Please inspect /catalog-skill-0',
  );
  check('inline Skill selection preserves the surrounding user text', true);
  await replaceDraft('/');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length > 60);
  const simplify = page.locator(
    '[cmdk-item][data-value="skill:hearth.code-simplifier/skills/code-simplifier"]',
  );
  check(
    'plugin artwork loads at its native resolution',
    await simplify.locator('img').evaluate((image) => image.complete && image.naturalWidth === 256),
  );
  check(
    'plugin image has no surrounding border',
    await simplify
      .locator('img')
      .evaluate(
        (image) =>
          getComputedStyle(image).borderWidth === '0px' &&
          getComputedStyle(image).boxShadow === 'none',
      ),
  );
  await page.locator('[cmdk-item][data-value="action:status"]').hover();
  await input.press('ArrowDown');
  check(
    'keyboard enters plugin group after product actions',
    await input.evaluate(
      (element) =>
        document.getElementById(element.getAttribute('aria-activedescendant'))?.dataset.value ===
        'skill:hearth.code-simplifier/skills/code-simplifier',
    ),
  );
  await input.press('ArrowDown');
  check(
    'keyboard reaches plugins without a quick action',
    await input.evaluate(
      (element) =>
        document.getElementById(element.getAttribute('aria-activedescendant'))?.dataset.value ===
        'skill:example.review/skills/review-code',
    ),
  );
  await input.press('ArrowDown');
  check(
    'keyboard continues into native commands',
    await input.evaluate(
      (element) =>
        document.getElementById(element.getAttribute('aria-activedescendant'))?.dataset.value ===
        'command:catalog-command-0',
    ),
  );
  await page.locator('[cmdk-item][data-value="command:code-simplifier"]').hover();
  await input.press('ArrowDown');
  check(
    'keyboard continues into ordinary Skills',
    await input.evaluate(
      (element) =>
        document.getElementById(element.getAttribute('aria-activedescendant'))?.dataset.value ===
        'skill:catalog-skill-0',
    ),
  );
  await input.press('ArrowUp');
  check(
    'keyboard moves back across group boundaries',
    await input.evaluate(
      (element) =>
        document.getElementById(element.getAttribute('aria-activedescendant'))?.dataset.value ===
        'command:code-simplifier',
    ),
  );
  await replaceDraft('/simpl');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 2);
  check(
    'search retains the plugin heading',
    (await page.locator('[cmdk-group-heading]').allTextContents()).join(',') === '插件,命令',
  );
  await page.screenshot({ path: 'output/playwright/composer-plugin-light.png', fullPage: true });
  await input.press('Enter');
  await page.waitForFunction(
    () =>
      window.composerResourcesFixture.draft()?.trim() === '/hearth-code-simplifier:code-simplifier',
  );
  check('selection inserts the stable invocation', true);
  const chip = input.locator('[data-chat-skill="hearth-code-simplifier:code-simplifier"]');
  await chip.getByText('Code Simplifier', { exact: true }).waitFor();
  check('selected plugin uses its display name', (await chip.textContent()) === 'Code Simplifier');
  check(
    'selected plugin uses its artwork without a border',
    await chip
      .locator('img')
      .evaluate(
        (image) =>
          image.complete &&
          image.naturalWidth === 256 &&
          getComputedStyle(image).borderWidth === '0px' &&
          getComputedStyle(image).boxShadow === 'none',
      ),
  );
  check(
    'chip tooltip retains the invocation',
    (await chip.getAttribute('title')) === '/hearth-code-simplifier:code-simplifier',
  );
  const historicalChip = page.locator(
    '.markdown-preview [data-chat-skill="hearth-code-simplifier:code-simplifier"]',
  );
  await historicalChip.getByText('Code Simplifier', { exact: true }).waitFor();
  check(
    'historical user message uses the same artwork even for a disabled plugin',
    (await historicalChip.locator('img').getAttribute('src')) ===
      (await chip.locator('img').getAttribute('src')),
  );
  check(
    'Markdown image styles do not enlarge the historical chip',
    await historicalChip.locator('img').evaluate((image) => {
      const style = getComputedStyle(image);
      return style.marginTop === '0px' && style.marginBottom === '0px';
    }),
  );
  check(
    'draft and history share one catalog request',
    await page.evaluate(() => window.composerResourcesFixture.catalogReads() === 1),
  );
  check(
    'selection closes the menu without submitting',
    (await page.locator('[data-chat-composer-menu]').count()) === 0,
  );
  await page.evaluate(() =>
    window.composerResourcesFixture.restoreDraft('hearth-code-simplifier:code-simplifier'),
  );
  await chip.getByText('Code Simplifier', { exact: true }).waitFor();
  check(
    'restored draft resolves plugin presentation from its existing invocation',
    (await chip.locator('img').count()) === 1,
  );
  await page.screenshot({ path: 'output/playwright/plugin-chips-light.png', fullPage: true });
  await replaceDraft('/review');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 1);
  check(
    'generic plugin uses its display name',
    (await page.locator('[cmdk-item]').textContent()).includes('Code Review'),
  );
  check(
    'plugins without artwork retain a fallback icon',
    (await page.locator('[cmdk-item] svg').count()) === 1 &&
      (await page.locator('[cmdk-item] img').count()) === 0,
  );
  await page.locator('[cmdk-item]').click();
  await page.waitForFunction(
    () => window.composerResourcesFixture.draft()?.trim() === '/hearth-review:review-code',
  );
  check('generic plugin supports pointer insertion', true);
  const genericChip = input.locator('[data-chat-skill="hearth-review:review-code"]');
  await genericChip.getByText('Code Review', { exact: true }).waitFor();
  check(
    'plugin chip without artwork keeps its display name and fallback icon',
    (await genericChip.locator('svg').count()) === 1 &&
      (await genericChip.locator('img').count()) === 0,
  );
  await page.evaluate(() => window.composerResourcesFixture.restoreDraft('catalog-skill-0'));
  const ordinaryChip = input.locator('[data-chat-skill="catalog-skill-0"]');
  await ordinaryChip.waitFor();
  check(
    'ordinary Skill keeps its name and book icon',
    (await ordinaryChip.textContent()) === 'catalog-skill-0' &&
      (await ordinaryChip.locator('svg').count()) === 1 &&
      (await ordinaryChip.locator('img').count()) === 0,
  );
  await page.evaluate(() => window.composerResourcesFixture.restoreDraft('removed-plugin'));
  const missingChip = input.locator('[data-chat-skill="removed-plugin"]');
  await missingChip.waitFor();
  check(
    'missing plugin falls back to the original invocation',
    (await missingChip.textContent()) === 'removed-plugin',
  );
  await replaceDraft('/code-simplifier');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 2);
  await page.locator('[cmdk-item][data-value="command:code-simplifier"]').click();
  await page.waitForFunction(
    () => window.composerResourcesFixture.draftDocument()?.nativeCommand === 'code-simplifier',
  );
  check(
    'same-name native command keeps its short invocation',
    await page.evaluate(
      () => window.composerResourcesFixture.draft()?.trim() === '/code-simplifier',
    ),
  );
  await page.evaluate(() => window.composerResourcesFixture.restoreDraft('code-simplifier'));
  const sameNameSkill = input.locator('[data-chat-skill="code-simplifier"]');
  await sameNameSkill.waitFor();
  check(
    'ordinary same-name Skill does not acquire plugin artwork',
    (await sameNameSkill.locator('img').count()) === 0 &&
      (await sameNameSkill.textContent()) === 'code-simplifier',
  );
  await replaceDraft('/catalog-native');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 1);
  check(
    'native-only Skill appears once in Skills without an invented scope badge',
    (await page.locator('[cmdk-group-heading]').textContent()) === '技能' &&
      (await page.locator('[cmdk-item] [data-slot="badge"]').count()) === 0,
  );
  await input.press('Enter');
  await page.waitForFunction(
    () => window.composerResourcesFixture.draftDocument()?.nativeCommand === 'catalog-native-skill',
  );
  check('native Skill selection retains OpenCode command dispatch metadata', true);
  await replaceDraft('/hearth-code-simplifier:code-simplifier');
  await page.waitForFunction(() => document.querySelectorAll('[cmdk-item]').length === 1);
  check('search matches native invocation as well as translated label', true);
  await page.evaluate(() => document.documentElement.classList.add('dark'));
  await page.waitForTimeout(300);
  await page.screenshot({ path: 'output/playwright/composer-plugin-dark.png', fullPage: true });
  await input.press('Escape');
  check(
    'Escape dismisses the plugin group',
    (await page.locator('[data-chat-composer-menu]').count()) === 0,
  );
  await page.evaluate(() =>
    window.composerResourcesFixture.restoreDraft('hearth-code-simplifier:code-simplifier'),
  );
  await chip.waitFor();
  await page.screenshot({ path: 'output/playwright/plugin-chips-dark.png', fullPage: true });
  return { checks };
}
