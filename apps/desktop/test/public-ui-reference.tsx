// Manual reference only: render the original public components without product-side effects.
import { useState, useEffect } from 'react';
import { createRoot } from 'react-dom/client';
import '../src/renderer/index.css';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
import { Slider } from '@hearth/ui/components/slider';
import {
  Dialog,
  DialogTrigger,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
  DialogClose,
} from '@hearth/ui/components/dialog';
import {
  AlertDialog,
  AlertDialogTrigger,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogMedia,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
} from '@hearth/ui/components/alert-dialog';
import {
  Sheet,
  SheetTrigger,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from '@hearth/ui/components/sheet';
import { Input as PlainInput } from '@hearth/ui/components/input';
import { Button } from '@hearth/ui/components/button';
import { ActionSwapButton } from '@hearth/ui/components/motion/action-swap';
import { StatefulButton, type ButtonState } from '@hearth/ui/components/motion/button/stateful';
import { Checkbox } from '@hearth/ui/components/motion/checkbox';
import { Input } from '@hearth/ui/components/motion/input';
import { RadioGroup, RadioGroupItem } from '@hearth/ui/components/motion/radio';
import { MagneticButton } from '@hearth/ui/components/motion/button/magnetic';
import { NumberTicker } from '@hearth/ui/components/motion/number-ticker';
import { TextShimmer } from '@hearth/ui/components/motion/text-shimmer';
import { TodoList, type TodoItem } from '@hearth/ui/components/agents/todo-list';
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@hearth/ui/components/motion/select';
import { toast, Toaster } from '@hearth/ui/components/toast';

function Reference() {
  const [viewport, setViewport] = useState([window.innerWidth, window.innerHeight]);
  const [dialogDraft, setDialogDraft] = useState('Retained dialog draft');
  const [smallAlert, setSmallAlert] = useState(false);
  useEffect(() => {
    const resize = () => setViewport([window.innerWidth, window.innerHeight]);
    window.addEventListener('resize', resize);
    return () => window.removeEventListener('resize', resize);
  }, []);
  const [dark, setDark] = useState(true);
  const [size, setSize] = useState(14);
  const [state, setState] = useState<ButtonState>('idle');
  const [checked, setChecked] = useState(false);
  const [mixed, setMixed] = useState(false);
  const [draft, setDraft] = useState('Unsent input');
  const [error, setError] = useState(false);
  const [success, setSuccess] = useState(false);
  const [radio, setRadio] = useState('first');
  const [counter, setCounter] = useState(19);
  const [formats, setFormats] = useState(['bold']);
  const [filter, setFilter] = useState('first');
  const [selection, setSelection] = useState('alpha');
  const [selections, setSelections] = useState(['alpha']);
  const selectOptions = [
    { value: 'alpha', label: 'Alpha' },
    { value: 'blocked', label: 'Blocked', disabled: true },
    { value: 'beta', label: 'Beta' },
    { value: 'gamma', label: 'Gamma' },
    { value: 'chinese', label: '中文' },
  ];
  const [limits, setLimits] = useState([20, 30, 80]);
  const [verticalLimits, setVerticalLimits] = useState([25, 75]);
  const [items, setItems] = useState<TodoItem[]>([
    { id: 'first', title: 'Preserve the input draft', status: 'completed' },
    {
      id: 'second',
      title: 'Verify the active operation',
      status: 'in-progress',
      detail: 'Running',
    },
    { id: 'third', title: 'Review the final result', status: 'pending' },
  ]);
  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark);
  }, [dark]);
  useEffect(() => {
    document.documentElement.style.setProperty('--ui-font-size', `${size}px`);
  }, [size]);
  return (
    <main style={{ padding: 24, display: 'flex', flexDirection: 'column', gap: 20 }}>
      <p>Source component reference · not the application</p>
      <p>
        Viewport: {viewport[0]} × {viewport[1]}
      </p>
      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
        <Dialog>
          <DialogTrigger asChild>
            <Button variant="outline">Inspect dialog</Button>
          </DialogTrigger>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Retain the draft when the window changes</DialogTitle>
              <DialogDescription>
                Use the viewport menu while this dialog is open. Narrow footers stack the actions in
                reverse order.
              </DialogDescription>
            </DialogHeader>
            <PlainInput
              aria-label="Dialog draft"
              value={dialogDraft}
              onChange={(e) => setDialogDraft(e.target.value)}
            />
            <DialogFooter>
              <DialogClose asChild>
                <Button variant="outline">Cancel</Button>
              </DialogClose>
              <DialogClose asChild>
                <Button>Save</Button>
              </DialogClose>
            </DialogFooter>
          </DialogContent>
        </Dialog>
        <AlertDialog>
          <AlertDialogTrigger asChild>
            <Button variant="outline" onClick={() => setSmallAlert(false)}>
              Inspect alert
            </Button>
          </AlertDialogTrigger>
          <AlertDialogTrigger asChild>
            <Button variant="outline" onClick={() => setSmallAlert(true)}>
              Inspect small alert
            </Button>
          </AlertDialogTrigger>
          <AlertDialogContent size={smallAlert ? 'sm' : 'default'}>
            <AlertDialogHeader>
              <AlertDialogMedia>!</AlertDialogMedia>
              <AlertDialogTitle>Keep the current project?</AlertDialogTitle>
              <AlertDialogDescription>
                The operation stays owned by the current project while the window is resized.
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Cancel</AlertDialogCancel>
              <AlertDialogAction>Continue</AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
        <Sheet>
          <SheetTrigger asChild>
            <Button variant="outline">Inspect sheet</Button>
          </SheetTrigger>
          <SheetContent side="right">
            <SheetHeader>
              <SheetTitle>Responsive sheet</SheetTitle>
              <SheetDescription>
                The side sheet uses 75% below 640 and a 384 maximum above it.
              </SheetDescription>
            </SheetHeader>
          </SheetContent>
        </Sheet>
      </div>
      <div style={{ display: 'flex', gap: 16, flexWrap: 'wrap' }}>
        <Select value={selection} onValueChange={setSelection} className="w-60">
          <SelectTrigger aria-label="Operation">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {selectOptions.map((option) => (
              <SelectItem key={option.value} value={option.value} disabled={option.disabled}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select multiple value={selections} onValueChange={setSelections} className="w-60">
          <SelectTrigger aria-label="Operations">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {selectOptions.map((option) => (
              <SelectItem key={option.value} value={option.value} disabled={option.disabled}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
        <Button variant="outline" onClick={() => setDark(!dark)}>
          Light / dark
        </Button>
        <Button variant="outline" onClick={() => setSize(size === 14 ? 16 : 14)}>
          Font 14 / 16
        </Button>
        <Button
          variant="outline"
          onClick={() =>
            setState(
              (['idle', 'loading', 'success', 'error'] as const)[
                (['idle', 'loading', 'success', 'error'] as const).indexOf(state) + 1
              ] ?? 'idle',
            )
          }
        >
          Next state
        </Button>
        <Button variant="outline" onClick={() => setMixed(!mixed)}>
          Mixed
        </Button>
        <Button variant="outline" onClick={() => setError(!error)}>
          Validation
        </Button>
        <Button variant="outline" onClick={() => setSuccess(!success)}>
          Success
        </Button>
      </div>
      <div style={{ display: 'flex', gap: 12, alignItems: 'center', flexWrap: 'wrap' }}>
        {(['blur', 'roll', 'cascade'] as const).map((animation) => (
          <ActionSwapButton
            key={animation}
            animation={animation}
            items={[
              { id: 'first', label: 'First action' },
              { id: 'second', label: 'Second action' },
            ]}
          />
        ))}
        <StatefulButton state={state}>Execute</StatefulButton>
        <MagneticButton variant="secondary">Magnetic</MagneticButton>
      </div>
      <Checkbox
        checked={checked}
        onCheckedChange={setChecked}
        indeterminate={mixed}
        label="Preserve draft"
      />
      <RadioGroup value={radio} onValueChange={setRadio} orientation="horizontal">
        <RadioGroupItem value="first" label="First" />
        <RadioGroupItem value="second" label="Second" />
        <RadioGroupItem value="disabled" label="Disabled" disabled />
      </RadioGroup>
      <Input
        label="Draft"
        value={draft}
        onChange={setDraft}
        error={error ? 'The current value needs attention.' : false}
        success={success}
        reserveErrorLine
      />
      <div style={{ display: 'flex', gap: 16, alignItems: 'center' }}>
        <TextShimmer>Shimmering text</TextShimmer>
        <NumberTicker value={counter} pad={3} blur />
        <Button variant="outline" onClick={() => setCounter(counter + 13)}>
          Change number
        </Button>
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
        <ToggleGroup
          type="multiple"
          aria-label="Formatting"
          value={formats}
          onValueChange={setFormats}
        >
          <ToggleGroupItem value="bold">Bold</ToggleGroupItem>
          <ToggleGroupItem value="italic">Italic</ToggleGroupItem>
          <ToggleGroupItem value="disabled" disabled>
            Unavailable
          </ToggleGroupItem>
        </ToggleGroup>
        <ToggleGroup type="single" aria-label="Filter" value={filter} onValueChange={setFilter}>
          <ToggleGroupItem value="first">First filter</ToggleGroupItem>
          <ToggleGroupItem value="second">Second filter</ToggleGroupItem>
        </ToggleGroup>
        <p>Range: [{limits.join(' ')}]</p>
        <Slider
          aria-label="Limits"
          value={limits}
          onValueChange={setLimits}
          step={5}
          minStepsBetweenThumbs={2}
        />
        <div style={{ height: 176, width: 16 }}>
          <Slider
            aria-label="Vertical range"
            orientation="vertical"
            value={verticalLimits}
            onValueChange={setVerticalLimits}
            step={5}
          />
        </div>
      </div>
      <TodoList items={items} />
      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
        <Button
          variant="outline"
          onClick={() =>
            setItems(items.map((item) => ({ ...item, status: 'completed', detail: undefined })))
          }
        >
          Complete tasks
        </Button>
        <Button
          variant="outline"
          onClick={() =>
            setItems([
              ...items,
              { id: `task-${items.length}`, title: `New task ${items.length}`, status: 'pending' },
            ])
          }
        >
          Add task
        </Button>
        <Button
          variant="outline"
          onClick={() => {
            toast.success('Saved');
            toast.info('Queued information');
            toast.warning('Review changes');
            toast.error('Recovery required', {
              id: 'recovery',
              description: 'The draft is retained. Retry the action when ready.',
              duration: 0,
              action: { label: 'Retry', onClick: () => toast.success('Recovered') },
            });
          }}
        >
          Queue notifications
        </Button>
        <Button
          variant="outline"
          onClick={() =>
            toast.error('Updated recovery', {
              id: 'recovery',
              duration: 0,
              description: 'The current action replaced the previous one.',
              action: {
                label: 'Retry current',
                onClick: () => toast.success('Current recovery executed'),
              },
            })
          }
        >
          Replace notification
        </Button>
        <Button variant="outline" onClick={() => toast.dismiss()}>
          Dismiss all
        </Button>
      </div>
      <Toaster />
    </main>
  );
}
const root = createRoot(document.getElementById('root')!);
root.render(<Reference />);
import.meta.hot?.dispose(() => root.unmount());
