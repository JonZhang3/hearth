#!/usr/bin/env bash
# Guards the material token system: surfaces, edges, state layers, elevation, and focus rings must
# come from the Tailwind tokens in packages/ui/src/styles/globals.css instead of ad hoc values.
# Usage: bash scripts/check-ui-tokens.sh   (exits non-zero and lists offenders when a rule matches)
set -euo pipefail
cd "$(dirname "$0")/.."

# Everything is scanned; exceptions must be listed below with a reason.
SCOPE=(apps/desktop/src/renderer packages/ui/src)

# Path prefixes whose raw values are intentional. Keep the reason beside each entry.
ALLOW=(
  # Skeuomorphic archive-bin illustration, not product chrome.
  apps/desktop/src/renderer/features/shell/sidebar-archive-bin.tsx
  # Mirrors overlay classes to pre-compile GPU pipelines; follows the overlay pass.
  apps/desktop/src/renderer/gpu-effect-warmup.ts
  # Unused effect button kept for the motion catalog.
  packages/ui/src/components/motion/button/metallic.tsx
  # Defines the CSS easing strings mirrored for APIs that cannot read CSS variables.
  packages/ui/src/lib/ease.ts
)

# Not migrated yet. Remove an entry once its component uses the tokens.
PENDING=(
  # Overlay pass: menus, dialogs, popovers, and sheets.
  packages/ui/src/components/alert-dialog.tsx
  packages/ui/src/components/command.tsx
  packages/ui/src/components/context-menu.tsx
  packages/ui/src/components/dialog.tsx
  packages/ui/src/components/dropdown-menu.tsx
  packages/ui/src/components/hover-card.tsx
  packages/ui/src/components/popover.tsx
  packages/ui/src/components/motion/popover-morph.tsx
  packages/ui/src/components/sheet.tsx
  # Shared agent UI kit and the range slider.
  packages/ui/src/components/agents/
  packages/ui/src/components/slider.tsx
)

# A class token may not start mid-word, so `drop-shadow-*` and custom tokens stay legal; any chain
# of variants (`hover:`, `data-[x]:`, `group-hover/name:`) may precede it.
B='(^|[^A-Za-z0-9_/:[-])([a-z0-9-]+(\[[^]]*\])?(/[a-z0-9-]+)?:)*'
STATE_VARIANT='(hover|focus|focus-visible|focus-within|active|group-hover(/[a-z-]+)?|aria-expanded|aria-selected|aria-pressed|data-open|data-\[[a-z]+(=[a-z]+)?\])'

RULES=(
  "theme surface with opacity → bg-well / bg-sunken / bg-state-*|${B}bg-(muted|accent|secondary|card|popover|input)/[0-9]+"
  "interactive fill from a theme surface → bg-state-hover / -selected / -active|${B}${STATE_VARIANT}:bg-(muted|accent|secondary|sidebar-hover|sidebar-accent)(/[0-9]+)?([^A-Za-z0-9_/-]|$)"
  "foreground tint used as a state layer → bg-state-*|${B}bg-foreground/(\[0?\.[0-9]+\]|[1-9]|1[0-9]|20)([^0-9]|$)"
  "border or divider with ad hoc opacity → border-edge / divide-edge|${B}(border|divide)-(border|input)/[0-9]+"
  "ring color with ad hoc opacity → ring-edge / ring-edge-strong|${B}ring-(foreground|border|input)/[0-9]+"
  "Tailwind default elevation → shadow-whisper / -raised / -panel / -overlay|${B}shadow-(xs|sm|md|lg|xl|2xl)([^A-Za-z0-9_/-]|$)"
  "arbitrary box-shadow → add an elevation token|${B}shadow-\[[^]]+\]"
  "legacy thick focus ring → focus-ring utility or --focus-ring-width|focus-visible:ring-(2|3|\[3px\])([^A-Za-z0-9_-]|$)"
  "text color with ad hoc opacity → text-foreground / -muted-foreground / -faint-foreground|${B}text-(foreground|muted-foreground|sidebar-foreground)/[0-9]+"
  "arbitrary easing or duration → ease-standard / -emphasized / -exit / -spring, duration-100/150/200|${B}(ease|duration)-\[[^]]+\]"
  "duration off the motion scale → duration-100/150/200 or duration-(--motion-emphasis)|${B}duration-([1-9][0-9]?|1([0-9][1-9]|[1-46-9]0)|2([0-9][1-9]|[1-9]0)|[3-9][0-9]{2}|[0-9]{4,})([^A-Za-z0-9_/-]|$)"
  "literal cubic-bezier in script → EASE_STANDARD_CSS / EASE_OUT_CSS from @hearth/ui/lib/ease|cubic-bezier\("
)

# One literal-anchored pass collects candidate lines; the variant-heavy rules then run only on those.
exclude=()
for path in "${ALLOW[@]}" "${PENDING[@]}"; do
  [[ "$path" == */ ]] && exclude+=(-e "$path") || exclude+=(-e "$path:")
done
candidates=$(
  grep -rnE --include='*.ts' --include='*.tsx' --exclude='*.test.*' \
    '(bg|border|divide|ring|shadow|text|ease|duration)-|focus-visible:ring-|cubic-bezier' "${SCOPE[@]}" |
    grep -vF "${exclude[@]}" || true
)

status=0
# A renamed or deleted path would otherwise widen an exception or silently skip a scan root.
for path in "${SCOPE[@]}" "${ALLOW[@]}" "${PENDING[@]}"; do
  if [[ ! -e "${path%/}" ]]; then
    status=1
    printf '✗ listed path does not exist: %s\n' "$path"
  fi
done

for rule in "${RULES[@]}"; do
  hits=$(grep -E "${rule#*|}" <<<"$candidates" || true)
  if [[ -n "$hits" ]]; then
    status=1
    printf '\n✗ %s\n%s\n' "${rule%%|*}" "$(cut -c1-220 <<<"$hits")"
  fi
done

# Script-side motion constants must mirror the CSS tokens they stand in for.
css=packages/ui/src/styles/globals.css
ease=packages/ui/src/lib/ease.ts
css_value() { grep -m1 -E "^\s*--$1:" "$css" | sed -E 's/^[^:]+:\s*//; s/;.*$//; s/ //g'; }
ts_string() { grep -m1 -E "export const $1 = " "$ease" | sed -E "s/.*= '([^']*)'.*/\1/; s/ //g"; }
ts_ms() { grep -m1 -E 'export const MOTION_MS = ' "$ease" | grep -oE "\b$1: [0-9]+" | grep -oE '[0-9]+$'; }
for step in fast base slow emphasis spring; do
  if [[ "$(css_value "motion-$step")" != "$(ts_ms "$step")ms" ]]; then
    status=1
    printf '✗ MOTION_MS.%s in %s does not match --motion-%s in %s\n' "$step" "$ease" "$step" "$css"
  fi
done
for pair in EASE_STANDARD_CSS:easing-standard EASE_OUT_CSS:easing-emphasized; do
  if [[ "$(ts_string "${pair%%:*}")" != "$(css_value "${pair#*:}")" ]]; then
    status=1
    printf '✗ %s in %s does not match --%s in %s\n' "${pair%%:*}" "$ease" "${pair#*:}" "$css"
  fi
done

# Hugeicons stroke tiers. Matched per element so hand-drawn SVG strokes, which are part of their
# artwork, stay legal and quoted values cannot slip through.
icon_hits=$(
  find "${SCOPE[@]}" -name '*.tsx' -not -name '*.test.*' -print0 |
    xargs -0 perl -0777 -ne '
      while (/<HugeiconsIcon\b(?:[^<>{}]|\{(?:[^{}]|\{[^{}]*\})*\})*?\bstrokeWidth=\{?\s*["\x27]?([0-9.]+)/g) {
        next if $1 eq "2";
        my $line = 1 + (substr($_, 0, $-[0]) =~ tr/\n//);
        print "$ARGV:$line: strokeWidth $1\n";
      }' |
    grep -vF "${exclude[@]}" || true
)
if [[ -n "$icon_hits" ]]; then
  status=1
  printf '\n✗ icon stroke outside the two tiers → omit (1.5) or strokeWidth={2}\n%s\n' "$icon_hits"
fi

if ((status)); then
  printf '\nUI token check failed. Use the tokens in packages/ui/src/styles/globals.css, or add an\nALLOW entry with a reason in scripts/check-ui-tokens.sh when a raw value is intentional.\n'
else
  echo 'UI token check passed.'
fi
exit "$status"
