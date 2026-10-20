import { posix } from 'node:path';
import {
  array,
  at,
  object,
  quoteArgument,
  string,
  strings,
  type DiscoveryContext,
} from './script-discovery.ts';

const isLiteral = (value: string) => Boolean(value) && !/[$\x00-\x1f\x7f]/u.test(value);

/**
 * Inspect source specs, not git-ignored generated projects. Unsupported template
 * expansion is left to XcodeGen; discovery never runs generators or build hooks.
 */
export function detectXcodeGen(ctx: DiscoveryContext): Set<string> {
  const generatedProjects = new Set<string>();
  const q = (value: string) => quoteArgument(value, ctx.platform);
  for (const source of ctx.files.keys()) {
    if (!/(?:^|\/)project\.(?:ya?ml|json)$/u.test(source)) continue;
    const doc = ctx.document(source);
    const project = string(doc.name);
    const targets = object(doc.targets);
    const schemes = object(doc.schemes);
    if (!isLiteral(project) || /[\\/]/u.test(project) || !Object.keys(targets).length) continue;
    // Includes/templates may change the resolved names, targets and launch actions.
    if (doc.include || doc.targetTemplates || doc.schemeTemplates) continue;
    const cwd = posix.dirname(source);
    const generator = `xcodegen generate --spec ${q(posix.basename(source))}`;
    const platformNotes = ctx.platform === 'darwin' ? [] : (['platform'] as const);
    for (const [schemeName, value] of Object.entries(schemes)) {
      try {
        if (!isLiteral(schemeName)) continue;
        const scheme = object(value);
        if (scheme.template || scheme.templates) continue;
        const buildTargets = object(at(scheme, 'build', 'targets'));
        const names = Object.keys(buildTargets);
        if (!names.length || names.some((name) => !Object.hasOwn(targets, name))) continue;
        const ios = names.every((name) => at(targets, name, 'platform') === 'iOS');
        const base = `xcodebuild -project ${q(`${project}.xcodeproj`)} -scheme ${q(schemeName)}`;
        const destination = ios ? ` -destination 'generic/platform=iOS Simulator'` : '';
        const emit = (action: string, command: string, needsInput = ctx.platform !== 'darwin') =>
          ctx.add({
            sources: [source],
            ecosystem: ios ? 'iOS' : 'XcodeGen',
            name: `${schemeName}: ${action}`,
            command,
            kind: 'suggested',
            workingDirectory: cwd,
            notes: [
              ...platformNotes,
              ...(needsInput && ctx.platform === 'darwin' ? ['parameters' as const] : []),
            ],
            needsInput,
          });
        emit('build', `${generator} && ${base}${destination} build`);
        generatedProjects.add(posix.join(cwd, `${project}.xcodeproj`, schemeName));
        const tests = array(at(scheme, 'test', 'targets')).filter((test) =>
          typeof test === 'string' ? Boolean(test) : Boolean(string(object(test).name)),
        );
        const plans = array(at(scheme, 'test', 'testPlans')).filter((plan) =>
          Boolean(string(object(plan).path)),
        );
        if (tests.length || plans.length)
          emit('test', `${generator} && ${base} -destination <destination> test`, true);

        const run = object(scheme.run);
        // A simctl launch cannot reproduce arbitrary Xcode launch actions.
        if (Object.keys(run).some((key) => !['config', 'executable'].includes(key))) continue;
        const runnable = names.filter((name) => {
          const actions = strings(buildTargets[name]);
          return (
            at(targets, name, 'type') === 'application' &&
            at(targets, name, 'platform') === 'iOS' &&
            actions.some((action) => ['all', 'run', 'running'].includes(action))
          );
        });
        const target = string(run.executable) || (runnable.length === 1 ? runnable[0]! : '');
        if (!runnable.includes(target) || ctx.platform !== 'darwin') continue;
        const config =
          string(run.config) ||
          Object.entries(object(doc.configs)).find(([, type]) => type === 'debug')?.[0] ||
          'Debug';
        if (!isLiteral(config)) continue;
        emit('run (Simulator)', simulatorRunCommand(generator, base, target, config));
      } catch {
        ctx.diagnostic(source, 'unsupported');
      }
    }
  }
  return generatedProjects;
}

/** Resolve products at execution time so xcconfig overrides and spaces stay valid. */
function simulatorRunCommand(
  generator: string,
  base: string,
  target: string,
  config: string,
): string {
  const q = (value: string) => quoteArgument(value, 'darwin');
  const build = `${base} -configuration ${q(config)} -destination "platform=iOS Simulator,id=$device"`;
  const script = `set -eu
stage="Select iOS Simulator"
trap 'code=$?; if [ "$code" -ne 0 ]; then printf "%s failed (exit %s).\\n" "$stage" "$code" >&2; fi' 0
devices=$(xcrun simctl list devices available --json)
field() { printf '%s' "$devices" | plutil -extract "$1" raw -o - -; }
runtimes=$(field devices)
set --
booted=
count=0
menu=
for runtime in $runtimes; do
  case "$runtime" in com.apple.CoreSimulator.SimRuntime.iOS-*) ;; *) continue ;; esac
  key=$(printf '%s' "$runtime" | sed 's/\\./\\\\./g')
  size=$(field "devices.$key")
  i=0
  while [ "$i" -lt "$size" ]; do
    entry="devices.$key.$i"
    i=$((i + 1))
    [ "$(field "$entry.isAvailable")" = true ] || continue
    id=$(field "$entry.udid")
    state=$(field "$entry.state")
    name=$(field "$entry.name")
    set -- "$@" "$id"
    menu="$menu
$#) $name [$state]"
    if [ "$state" = Booted ]; then booted=$id; count=$((count + 1)); fi
  done
done
if [ "$count" -eq 1 ]; then
  device=$booted
elif [ "$#" -eq 1 ]; then
  device=$1
elif [ "$#" -eq 0 ]; then
  echo "No available iOS Simulator. Install an iOS runtime in Xcode." >&2
  exit 1
else
  printf '%s\\nSelect iOS Simulator [1-%s]: ' "$menu" "$#"
  read -r choice
  case "$choice" in ""|*[!0-9]*) echo "Invalid selection." >&2; exit 1 ;; esac
  if [ "$choice" -lt 1 ] || [ "$choice" -gt "$#" ]; then echo "Invalid selection." >&2; exit 1; fi
  shift "$((choice - 1))"
  device=$1
fi
stage="Boot iOS Simulator"
xcrun simctl bootstatus "$device" -b
stage="Generate Xcode project"
${generator}
stage="Build application"
${build} build
stage="Resolve application"
settings=$(${build} -showBuildSettings -json)
field() { printf '%s' "$settings" | plutil -extract "$1" raw -o - -; }
index=0
app=
while name=$(field "$index.target" 2>/dev/null); do
  if [ "$name" = ${q(target)} ]; then
    directory=$(field "$index.buildSettings.TARGET_BUILD_DIR")
    product=$(field "$index.buildSettings.FULL_PRODUCT_NAME")
    app="$directory/$product"
    break
  fi
  index=$((index + 1))
done
case "$app" in
  *.app) ;;
  *) echo "Unable to resolve the built application." >&2; exit 1 ;;
esac
bundle=$(plutil -extract CFBundleIdentifier raw -o - "$app/Info.plist")
stage="Install application"
xcrun simctl install "$device" "$app"
stage="Launch application"
exec xcrun simctl launch --console-pty --terminate-running-process "$device" "$bundle"`;
  // Run in a child shell so failures never exit the user's interactive terminal.
  return `sh -c '${script.replaceAll("'", "'\\''")}'`;
}
