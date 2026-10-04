import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogMedia,
  AlertDialogTitle,
} from '@hearth/ui/components/alert-dialog';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { Button } from '@hearth/ui/components/button';

const root = createRoot(document.getElementById('root')!);
const path = 'apps/ios/Packages/WorkspaceKit/Sources/SettingsFeature/SettingsScreen.swift';
const samples = [
  { title: '放弃更改?', description: `此操作无法撤销：${path}` },
  { title: '删除分支?', description: `此操作无法撤销：${'branch'.repeat(30)}` },
  { title: `删除 ${'filename'.repeat(20)}?`, description: '此操作无法撤销。' },
];
const wait = () => new Promise((resolve) => setTimeout(resolve, 180));

async function run() {
  let scenarios = 0;
  for (const fontSize of [11, 14, 16]) {
    document.documentElement.style.setProperty('--ui-font-size', `${fontSize}px`);
    for (const kind of ['alert', 'small-alert', 'media-alert', 'dialog'] as const) {
      for (const sample of samples) {
        flushSync(() =>
          root.render(
            kind === 'dialog' ? (
              <Dialog open>
                <DialogContent showCloseButton={false}>
                  <DialogHeader>
                    <DialogTitle>{sample.title}</DialogTitle>
                    <DialogDescription>{sample.description}</DialogDescription>
                  </DialogHeader>
                  <DialogFooter>
                    <Button variant="outline">取消</Button>
                    <Button>确认</Button>
                  </DialogFooter>
                </DialogContent>
              </Dialog>
            ) : (
              <AlertDialog open>
                <AlertDialogContent size={kind === 'small-alert' ? 'sm' : 'default'}>
                  <AlertDialogHeader>
                    {kind === 'media-alert' ? <AlertDialogMedia>!</AlertDialogMedia> : null}
                    <AlertDialogTitle>{sample.title}</AlertDialogTitle>
                    <AlertDialogDescription>{sample.description}</AlertDialogDescription>
                  </AlertDialogHeader>
                  <AlertDialogFooter>
                    <AlertDialogCancel>取消</AlertDialogCancel>
                    <AlertDialogAction variant="destructive">确认</AlertDialogAction>
                  </AlertDialogFooter>
                </AlertDialogContent>
              </AlertDialog>
            ),
          ),
        );
        await wait();
        const prefix = kind === 'dialog' ? 'dialog' : 'alert-dialog';
        const content = document.querySelector<HTMLElement>(`[data-slot="${prefix}-content"]`)!;
        const rect = content.getBoundingClientRect();
        const context = `${innerWidth}px / ${fontSize}px / ${kind} / ${sample.title}`;
        if (rect.left < 15 || rect.right > innerWidth - 15)
          throw new Error(`${context}: dialog lacks viewport gutters`);
        if (content.scrollWidth > content.clientWidth + 1)
          throw new Error(`${context}: content overflows horizontally`);
        for (const slot of ['header', 'title', 'description', 'footer']) {
          const element = content.querySelector<HTMLElement>(`[data-slot="${prefix}-${slot}"]`)!;
          const bounds = element.getBoundingClientRect();
          if (
            bounds.left < rect.left - 1 ||
            bounds.right > rect.right + 1 ||
            element.scrollWidth > element.clientWidth + 1
          )
            throw new Error(`${context}: ${slot} exceeds dialog bounds`);
        }
        scenarios++;
        flushSync(() => root.render(null));
      }
    }
  }
  console.log(`DIALOG_LAYOUT:PASS ${scenarios} scenarios at ${innerWidth}px`);
}
run().catch((error) => console.error(`DIALOG_LAYOUT:FAIL ${String(error)}`));
