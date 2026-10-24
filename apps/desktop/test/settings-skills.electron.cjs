require('../../../scripts/require-window-tests.cjs')();
// Run while Renderer Vite serves apps/desktop on port 5187. Does not use or restart the user's Hearth.
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, mkdirSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join, resolve } = require('node:path');
const directory = mkdtempSync(join(tmpdir(), 'hearth-skills-ui-'));
app.setPath('userData', directory);
let window;
const timer = setTimeout(() => finish(1), 60000);
function finish(code) {
  clearTimeout(timer);
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  app.exit(code);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      width: 1000,
      height: 800,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        backgroundThrottling: false,
      },
    });
    window.webContents.on('console-message', async (event) => {
      if (event.level === 'error') console.error(event.message);
      if (event.message.startsWith('SKILLS_SETTINGS_UI: FAIL')) {
        console.error(event.message);
        finish(1);
        return;
      }
      if (event.message !== 'SKILLS_SETTINGS_UI: READY') return;
      try {
        const output = resolve('output/playwright/skills-settings');
        mkdirSync(output, { recursive: true });
        for (const theme of ['light', 'dark']) {
          for (const size of [11, 16]) {
            await window.webContents.executeJavaScript(
              `document.activeElement?.blur(); document.documentElement.classList.toggle('dark', ${theme === 'dark'}); document.documentElement.style.setProperty('--ui-font-size', '${size}px'); new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 150)));`,
            );
            const font = await window.webContents.executeJavaScript(
              "getComputedStyle(document.querySelector('#skill-review h3')).fontSize",
            );
            if (font !== `${size}px`) throw new Error(`UI font preference lost: ${font}`);
            writeFileSync(
              join(output, `${theme}-${size}.png`),
              (await window.capturePage()).toPNG(),
            );
          }
        }
        for (const language of ['zh-CN', 'en']) {
          await window.webContents.executeJavaScript(
            `import('/src/renderer/i18n/index.ts').then(({ desktopI18n }) => desktopI18n.changeLanguage('${language}')).then(() => undefined)`,
          );
          for (const width of [600, 1000]) {
            window.setSize(width, 800);
            await window.webContents.executeJavaScript(
              'new Promise(resolve => setTimeout(resolve, 150))',
            );
            const toolbar = await window.webContents.executeJavaScript(`(() => {
              const toolbar = document.querySelector('[data-slot="skill-toolbar"]');
              const actions = document.querySelector('[data-slot="skill-toolbar-actions"]');
              return { tops: [...actions.querySelectorAll('button')].map(button => button.getBoundingClientRect().top), width: toolbar.getBoundingClientRect().width, scrollWidth: toolbar.scrollWidth };
            })()`);
            if (
              toolbar.tops.length !== 2 ||
              new Set(toolbar.tops).size !== 1 ||
              toolbar.scrollWidth > toolbar.width + 1
            )
              throw new Error('Skill toolbar actions wrapped or overflowed');
            writeFileSync(
              join(output, `toolbar-${language}-${width}.png`),
              (await window.capturePage()).toPNG(),
            );
          }
        }
        await window.webContents.executeJavaScript(
          "document.getElementById('skill-review').click()",
        );
        await window.webContents.executeJavaScript(
          'new Promise(resolve => setTimeout(resolve, 150))',
        );
        writeFileSync(join(output, 'detail-collapsed.png'), (await window.capturePage()).toPNG());
        await window.webContents.executeJavaScript(
          `document.querySelector('[data-slot="collapsible-trigger"]').click()`,
        );
        for (const language of ['zh-CN', 'en']) {
          await window.webContents.executeJavaScript(
            `import('/src/renderer/i18n/index.ts').then(({ desktopI18n }) => desktopI18n.changeLanguage('${language}')).then(() => undefined)`,
          );
          for (const theme of ['light', 'dark']) {
            for (const size of [11, 16]) {
              await window.webContents.executeJavaScript(
                `document.activeElement?.blur(); document.documentElement.classList.toggle('dark', ${theme === 'dark'}); document.documentElement.style.setProperty('--ui-font-size', '${size}px'); new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 150)));`,
              );
              const geometry = await window.webContents.executeJavaScript(`(() => {
                const metadata = document.querySelector('[data-slot="skill-metadata"]');
                const labels = [...metadata.querySelectorAll('dt')].map(item => item.getBoundingClientRect().x);
                const values = [...metadata.querySelectorAll('dd')].map(item => item.getBoundingClientRect().x);
                const action = metadata.querySelector('button').getBoundingClientRect();
                const rect = metadata.getBoundingClientRect();
                return { labels, values, titleLeft: document.querySelector('[data-slot="dialog-title"]').getBoundingClientRect().x, dividerLeft: metadata.closest('[data-slot="collapsible"]').getBoundingClientRect().x, right: rect.right, actionRight: action.right, scrollWidth: metadata.scrollWidth, width: rect.width };
              })()`);
              if (
                geometry.labels.length !== 5 ||
                Math.abs(geometry.labels[0] - geometry.titleLeft) > 1 ||
                Math.abs(geometry.dividerLeft - geometry.titleLeft) > 1 ||
                new Set(geometry.labels).size !== 1 ||
                new Set(geometry.values).size !== 1
              )
                throw new Error(`Metadata columns are not aligned: ${JSON.stringify(geometry)}`);
              if (geometry.scrollWidth > geometry.width + 1)
                throw new Error('Metadata action alignment or overflow failed');
              writeFileSync(
                join(output, `detail-${language}-${theme}-${size}.png`),
                (await window.capturePage()).toPNG(),
              );
            }
          }
        }
        window.setSize(600, 800);
        await window.webContents.executeJavaScript(
          'new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 150)))',
        );
        const overflow = await window.webContents.executeJavaScript(`(() => {
          const metadata = document.querySelector('[data-slot="skill-metadata"]');
          return metadata.scrollWidth > metadata.getBoundingClientRect().width + 1;
        })()`);
        if (overflow) throw new Error('Narrow dialog metadata overflow');
        writeFileSync(
          join(output, 'detail-en-dark-16-narrow.png'),
          (await window.capturePage()).toPNG(),
        );
        await window.webContents.executeJavaScript(
          `document.querySelector('[data-slot="collapsible-trigger"]').click()`,
        );
        await window.webContents.executeJavaScript(
          'new Promise(resolve => setTimeout(resolve, 150))',
        );
        const summaryOverflow = await window.webContents.executeJavaScript(`(() => {
          const summary = document.querySelector('[data-slot="skill-metadata-summary"]');
          return summary.scrollWidth > summary.getBoundingClientRect().width + 1;
        })()`);
        if (summaryOverflow) throw new Error('Narrow collapsed summary overflow');
        writeFileSync(
          join(output, 'detail-collapsed-narrow.png'),
          (await window.capturePage()).toPNG(),
        );
        console.log('SKILLS_SETTINGS_UI: PASS');
        finish(0);
      } catch (error) {
        console.error(error);
        finish(1);
      }
    });
    await window.loadURL('http://127.0.0.1:5187/test/settings-skills.html');
  })
  .catch((error) => {
    console.error(error);
    finish(1);
  });
