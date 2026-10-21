// Run with playwright-cli run-code --filename after opening test/chat-composer-submission.html.
async function runComposerFocusChecks(page) {
  const checks = [];
  const input = page.getByRole('combobox');
  const focused = () =>
    input.evaluate((element) => element.ownerDocument.activeElement === element);
  const check = (name, condition) => {
    if (!condition) throw new Error(name);
    checks.push(name);
  };
  const settle = async (status) => {
    await page.evaluate((value) => window.composerSubmissionFixture.settle(value), status);
    await page.waitForFunction(
      () => document.querySelector('[role="combobox"]')?.getAttribute('contenteditable') === 'true',
    );
  };

  await page.reload();
  await input.fill('First message');
  await input.press('Enter');
  await page.waitForFunction(() => window.composerSubmissionFixture.state().busy);
  check('Enter keeps focus while submission is pending', await focused());
  await page.keyboard.type('blocked');
  check('pending submission remains read-only', (await input.textContent()) === '');
  await settle('started');
  check('starting the turn preserves focus', await focused());
  await page.keyboard.type('Second message');
  check(
    'typing continues without clicking the Composer',
    (await input.textContent()) === 'Second message',
  );

  await page.evaluate(() => window.composerSubmissionFixture.mode('queue'));
  await input.press('Enter');
  await page.waitForFunction(() => window.composerSubmissionFixture.state().commands === 2);
  check('queued Enter submission preserves focus', await focused());
  await page.keyboard.type('Next draft');
  check('queued submission allows continued typing', (await input.textContent()) === 'Next draft');

  await page.reload();
  await input.fill('Rejected message');
  await input.press('Enter');
  await settle('failed');
  check('failed submission preserves focus', await focused());
  await page.waitForFunction(
    () => window.composerSubmissionFixture.state().draft === 'Rejected message',
  );
  check('failed submission restores the draft', (await input.textContent()) === 'Rejected message');

  await page.reload();
  await input.fill('Move focus during submission');
  await input.press('Enter');
  // A separate control models intentional navigation while the native send is pending.
  await page.evaluate(() => {
    const button = document.createElement('button');
    button.id = 'focus-target';
    button.textContent = 'Other control';
    document.body.append(button);
    button.focus();
  });
  await settle('started');
  check(
    'completion does not steal focus from another control',
    await page.evaluate(() => document.activeElement?.id === 'focus-target'),
  );
  return { checks };
}
