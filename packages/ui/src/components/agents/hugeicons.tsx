import {
  AiMagicIcon,
  Add01Icon,
  AlertCircleIcon,
  ArrowUp02Icon,
  ArrowLeft02Icon,
  ArrowRight01Icon,
  BanIcon,
  BracesIcon,
  Cancel01Icon,
  CancelCircleIcon,
  CheckmarkCircle02Icon,
  ChevronDownIcon,
  CircleIcon,
  ComputerTerminal01Icon,
  Copy01Icon,
  File01Icon,
  FileCodeIcon,
  Globe02Icon,
  HelpCircleIcon,
  Image01Icon,
  ListViewIcon,
  Loading03Icon,
  Message01Icon,
  PencilLineIcon,
  RefreshIcon,
  Search01Icon,
  Shield01Icon,
  SourceCodeIcon,
  SparklesIcon,
  StopIcon,
  Tick02Icon,
  UnavailableIcon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon, type HugeiconsProps, type IconSvgElement } from '@hugeicons/react';
import { forwardRef } from 'react';

/** Adapts the shared Hugeicons renderer to the component-shaped icon API used by agent primitives. */
function iconComponent(icon: IconSvgElement) {
  return forwardRef<SVGSVGElement, HugeiconsProps>(function AgentPrimitiveIcon(props, ref) {
    return <HugeiconsIcon ref={ref} icon={icon} {...props} />;
  });
}

export const ArrowLeft = iconComponent(ArrowLeft02Icon);
export const ArrowRight = iconComponent(ArrowRight01Icon);
export const ArrowUp = iconComponent(ArrowUp02Icon);
export const Ban = iconComponent(BanIcon);
export const Braces = iconComponent(BracesIcon);
export const Check = iconComponent(Tick02Icon);
export const ChevronDown = iconComponent(ChevronDownIcon);
export const Circle = iconComponent(CircleIcon);
export const CircleAlert = iconComponent(AlertCircleIcon);
export const CircleCheck = iconComponent(CheckmarkCircle02Icon);
export const CircleHelp = iconComponent(HelpCircleIcon);
export const CircleX = iconComponent(CancelCircleIcon);
export const Copy = iconComponent(Copy01Icon);
export const FileCode2 = iconComponent(FileCodeIcon);
export const FileText = iconComponent(File01Icon);
export const Globe2 = iconComponent(Globe02Icon);
export const ImageIcon = iconComponent(Image01Icon);
export const ListTodo = iconComponent(ListViewIcon);
export const Loader2 = iconComponent(Loading03Icon);
export const LoaderCircle = iconComponent(Loading03Icon);
export const MessageSquare = iconComponent(Message01Icon);
export const MessageSquareText = iconComponent(Message01Icon);
export const PencilLine = iconComponent(PencilLineIcon);
export const Plus = iconComponent(Add01Icon);
export const RotateCcw = iconComponent(RefreshIcon);
export const Search = iconComponent(Search01Icon);
export const ShieldCheck = iconComponent(Shield01Icon);
export const SourceCode = iconComponent(SourceCodeIcon);
export const Sparkles = iconComponent(SparklesIcon ?? AiMagicIcon);
export const Square = iconComponent(StopIcon);
export const SquareTerminal = iconComponent(ComputerTerminal01Icon);
export const Wrench = iconComponent(Wrench01Icon);
export const X = iconComponent(Cancel01Icon ?? UnavailableIcon);
