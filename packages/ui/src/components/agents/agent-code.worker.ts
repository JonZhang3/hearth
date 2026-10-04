import { createHighlighter } from 'shiki';
import type { AgentCodeLanguage, AgentCodeToken, AgentCodeTokenLines } from './agent-code';

const highlighter = createHighlighter({
  themes: ['github-light-high-contrast', 'github-dark-high-contrast'],
  langs: ['bash', 'diff', 'json', 'markdown', 'tsx', 'typescript'],
});

self.onmessage = async (
  event: MessageEvent<{ id: number; code: string; language: AgentCodeLanguage }>,
) => {
  const { id, code, language } = event.data;
  try {
    const engine = await highlighter;
    const lines: AgentCodeTokenLines = engine
      .codeToTokensWithThemes(code, {
        lang: language,
        themes: { light: 'github-light-high-contrast', dark: 'github-dark-high-contrast' },
      })
      .map((line) => {
        const result: AgentCodeToken[] = [];
        // Adjacent equal colors share one span without changing either theme or text offsets.
        for (const token of line) {
          const light = token.variants.light?.color;
          const dark = token.variants.dark?.color;
          const previous = result.at(-1);
          if (
            previous &&
            previous.light === light &&
            previous.dark === dark &&
            previous.offset + previous.content.length === token.offset
          )
            previous.content += token.content;
          else result.push({ content: token.content, offset: token.offset, light, dark });
        }
        return result;
      });
    self.postMessage({ id, lines });
  } catch {
    self.postMessage({ id, error: true });
  }
};
