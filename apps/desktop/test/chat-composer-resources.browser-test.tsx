import '../src/renderer/index.css';
import { ThreadIdSchema, type ChatResource } from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';

const commands: ChatResource[] = Array.from({ length: 55 }, (_, index) => ({
  kind: 'command',
  name: `catalog-command-${index}`,
  description: 'Provider command',
}));
const skills: ChatResource[] = Array.from({ length: 3 }, (_, index) => ({
  kind: 'skill',
  name: `catalog-skill-${index}`,
  description: 'Shared skill',
  scope: 'personal',
  execution: 'file',
  invocation: `catalog-skill-${index}`,
}));

/** Exercises real Composer filtering with a catalog larger than the former shared result cap. */
async function mount() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  window.hearth.chat.action = async () => ({
    action: 'resources',
    resources: [...skills, ...commands],
  });
  useAppStore.getState().setChatDraft(ThreadIdSchema.parse('fixture-chat'), '');
  Object.assign(window, {
    composerResourcesFixture: {
      draft: () => useAppStore.getState().chatThreads[ThreadIdSchema.parse('fixture-chat')]?.draft,
      assertComplete() {
        const rows = Array.from(document.querySelectorAll<HTMLElement>('[cmdk-item]'));
        const ids = rows.map((row) => row.dataset.value);
        for (const command of commands)
          if (!ids.includes(`command:${command.name}`))
            throw new Error(`Missing Provider command: ${command.name}`);
        const lastCommand = Math.max(
          ...commands.map((command) => ids.indexOf(`command:${command.name}`)),
        );
        for (const skill of skills)
          if (ids.indexOf(`skill:${skill.name}`) <= lastCommand)
            throw new Error(`Skill is missing or precedes Provider commands: ${skill.name}`);
      },
    },
  });
  document.querySelector('#report')!.textContent = 'Composer resources fixture ready';
}
void mount();
