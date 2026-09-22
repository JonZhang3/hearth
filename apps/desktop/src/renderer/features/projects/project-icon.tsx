import {
  Airplane01Icon,
  Book02Icon,
  Brain01Icon,
  Briefcase01Icon,
  BulbIcon,
  Camera01Icon,
  ChampionIcon,
  ChartHistogramIcon,
  CloudIcon,
  Coffee01Icon,
  ComputerTerminal01Icon,
  Database01Icon,
  DollarCircleIcon,
  Dumbbell01Icon,
  FavouriteIcon,
  Flower01Icon,
  Folder01Icon,
  Folder02Icon,
  GameController03Icon,
  GlobalIcon,
  Home01Icon,
  Legal01Icon,
  Mortarboard01Icon,
  MusicNote01Icon,
  Notebook01Icon,
  PackageIcon,
  PaintBoardIcon,
  PaintBrush01Icon,
  PawPrintIcon,
  PencilEdit02Icon,
  PenTool03Icon,
  Plant01Icon,
  PopcornIcon,
  Rocket01Icon,
  Settings01Icon,
  Shield01Icon,
  ShoppingBag01Icon,
  SourceCodeIcon,
  StethoscopeIcon,
  TestTube01Icon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type {
  ProjectIconColor,
  ProjectIconImage,
  ProjectIconName,
  ProjectIconPreference,
} from '@hearth/contracts';
import { cn } from '@hearth/ui/lib/utils';
import type { ComponentProps } from 'react';

type HugeiconData = ComponentProps<typeof HugeiconsIcon>['icon'];

export const PROJECT_ICON_OPTIONS: ReadonlyArray<{ name: ProjectIconName; icon: HugeiconData }> = [
  { name: 'folder', icon: Folder01Icon },
  { name: 'money', icon: DollarCircleIcon },
  { name: 'book', icon: Book02Icon },
  { name: 'education', icon: Mortarboard01Icon },
  { name: 'edit', icon: PencilEdit02Icon },
  { name: 'design', icon: PenTool03Icon },
  { name: 'code', icon: SourceCodeIcon },
  { name: 'terminal', icon: ComputerTerminal01Icon },
  { name: 'music', icon: MusicNote01Icon },
  { name: 'entertainment', icon: PopcornIcon },
  { name: 'brush', icon: PaintBrush01Icon },
  { name: 'palette', icon: PaintBoardIcon },
  { name: 'health', icon: StethoscopeIcon },
  { name: 'settings', icon: Settings01Icon },
  { name: 'flower', icon: Flower01Icon },
  { name: 'briefcase', icon: Briefcase01Icon },
  { name: 'analytics', icon: ChartHistogramIcon },
  { name: 'award', icon: ChampionIcon },
  { name: 'fitness', icon: Dumbbell01Icon },
  { name: 'notebook', icon: Notebook01Icon },
  { name: 'legal', icon: Legal01Icon },
  { name: 'global', icon: GlobalIcon },
  { name: 'travel', icon: Airplane01Icon },
  { name: 'tools', icon: Wrench01Icon },
  { name: 'pet', icon: PawPrintIcon },
  { name: 'science', icon: TestTube01Icon },
  { name: 'brain', icon: Brain01Icon },
  { name: 'favorite', icon: FavouriteIcon },
  { name: 'plant', icon: Plant01Icon },
  { name: 'package', icon: PackageIcon },
  { name: 'rocket', icon: Rocket01Icon },
  { name: 'camera', icon: Camera01Icon },
  { name: 'coffee', icon: Coffee01Icon },
  { name: 'game', icon: GameController03Icon },
  { name: 'idea', icon: BulbIcon },
  { name: 'security', icon: Shield01Icon },
  { name: 'database', icon: Database01Icon },
  { name: 'cloud', icon: CloudIcon },
  { name: 'home', icon: Home01Icon },
  { name: 'shopping', icon: ShoppingBag01Icon },
];

export const PROJECT_ICON_COLORS: readonly ProjectIconColor[] = [
  'neutral',
  'red',
  'orange',
  'amber',
  'green',
  'blue',
  'violet',
  'pink',
];

const ICON_BY_NAME = new Map(PROJECT_ICON_OPTIONS.map((option) => [option.name, option.icon]));
const COLOR_CLASS: Record<ProjectIconColor, string> = {
  neutral: 'text-foreground',
  red: 'text-red-500 dark:text-red-400',
  orange: 'text-orange-500 dark:text-orange-400',
  amber: 'text-amber-500 dark:text-amber-400',
  green: 'text-emerald-600 dark:text-emerald-400',
  blue: 'text-blue-500 dark:text-blue-400',
  violet: 'text-violet-500 dark:text-violet-400',
  pink: 'text-pink-500 dark:text-pink-400',
};
const COLOR_SWATCH_CLASS: Record<ProjectIconColor, string> = {
  neutral: 'bg-foreground',
  red: 'bg-red-500',
  orange: 'bg-orange-500',
  amber: 'bg-amber-500',
  green: 'bg-emerald-500',
  blue: 'bg-blue-500',
  violet: 'bg-violet-500',
  pink: 'bg-pink-500',
};

export function projectIconColorClass(color: ProjectIconColor): string {
  return COLOR_CLASS[color];
}
export function projectIconSwatchClass(color: ProjectIconColor): string {
  return COLOR_SWATCH_CLASS[color];
}

/** Renders one Project identity inside the fixed navigation icon slot. */
export function ProjectIconView({
  preference,
  automatic,
  expanded = false,
  className,
}: {
  preference: ProjectIconPreference;
  automatic?: ProjectIconImage | null;
  expanded?: boolean;
  className?: string;
}) {
  if (preference.kind === 'emoji') {
    return (
      <span
        aria-hidden="true"
        className={cn(
          'inline-flex size-4 shrink-0 items-center justify-center text-base leading-none',
          className,
        )}
      >
        {preference.value}
      </span>
    );
  }
  if (preference.kind === 'icon') {
    return (
      <HugeiconsIcon
        icon={ICON_BY_NAME.get(preference.name) ?? Folder01Icon}
        aria-hidden="true"
        className={cn('size-4 shrink-0', COLOR_CLASS[preference.color], className)}
        strokeWidth={1.8}
      />
    );
  }
  if (automatic) {
    return (
      <img
        alt=""
        aria-hidden="true"
        src={`data:${automatic.mimeType};base64,${automatic.data}`}
        className={cn('size-4 shrink-0 object-contain', className)}
      />
    );
  }
  return (
    <HugeiconsIcon
      icon={expanded ? Folder02Icon : Folder01Icon}
      aria-hidden="true"
      className={cn('size-4 shrink-0', className)}
    />
  );
}
