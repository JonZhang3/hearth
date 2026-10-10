import { ArtificialIntelligence08Icon, StopCircleIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { Spinner } from '@hearth/ui/components/spinner';
import { Textarea } from '@hearth/ui/components/textarea';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';

interface SourceControlCommitMessageInputProps {
  value: string;
  placeholder: string;
  disabled: boolean;
  generating: boolean;
  canGenerate: boolean;
  generateLabel: string;
  cancelGenerationLabel: string;
  generationUnavailableLabel: string;
  id?: string;
  onChange(value: string): void;
  onGenerate(): void;
  onCancelGeneration(): void;
}

/** Keeps commit-message editing and generation controls consistent across Source Control surfaces. */
export function SourceControlCommitMessageInput({
  value,
  placeholder,
  disabled,
  generating,
  canGenerate,
  generateLabel,
  cancelGenerationLabel,
  generationUnavailableLabel,
  id,
  onChange,
  onGenerate,
  onCancelGeneration,
}: SourceControlCommitMessageInputProps) {
  return (
    <div className="relative">
      <Textarea
        id={id}
        disabled={disabled}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        rows={2}
        className="min-h-[calc(2lh+1rem+2px)] max-h-[calc(6lh+1rem+2px)] resize-none overflow-y-auto pr-9"
      />
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="group absolute right-1.5 top-1.5"
            disabled={!generating && !canGenerate}
            aria-label={generating ? cancelGenerationLabel : generateLabel}
            onClick={generating ? onCancelGeneration : onGenerate}
          >
            {generating ? (
              <>
                <Spinner className="group-hover:hidden" />
                <HugeiconsIcon
                  icon={StopCircleIcon}
                  strokeWidth={1.8}
                  className="hidden text-destructive group-hover:block"
                />
              </>
            ) : (
              <HugeiconsIcon icon={ArtificialIntelligence08Icon} strokeWidth={1.8} />
            )}
          </Button>
        </TooltipTrigger>
        <TooltipContent side="left">
          {generating
            ? cancelGenerationLabel
            : canGenerate
              ? generateLabel
              : generationUnavailableLabel}
        </TooltipContent>
      </Tooltip>
    </div>
  );
}
