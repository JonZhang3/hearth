/** Fixed instruction sent through the normal message pipeline; the agent — not Hearth — reads the
 * codebase and creates/updates AGENTS.md. Keeps `/init` provider-agnostic without any Renderer or
 * Main file-write path. */
export const AGENTS_INIT_PROMPT =
  'Analyze this codebase and create or update an AGENTS.md file at its root. Document the commands to install dependencies, run the dev server, run tests, and typecheck; the project structure and where key modules live; and any architectural conventions a new contributor or coding agent should follow. Keep it concise and accurate to what the code actually does.';
