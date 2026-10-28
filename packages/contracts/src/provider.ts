import { PluginOwnerSchema } from './plugins.ts';
import { z } from 'zod';
import { ProviderImageInputSchema } from './chat-content.ts';

export const ProviderKindSchema = z.enum(['codex', 'claude', 'opencode', 'pi']);
export type ProviderKind = z.infer<typeof ProviderKindSchema>;
/** Provider-native permission mode selected for a Chat thread. */
export const RuntimeModeSchema = z.enum([
  'provider-default',
  'codex-default',
  'codex-auto-review',
  'codex-full-access',
  'claude-default',
  'claude-accept-edits',
  'claude-auto',
  'claude-bypass',
]);
export type RuntimeMode = z.infer<typeof RuntimeModeSchema>;

export const ThreadIdSchema = z.string().min(1).brand<'ThreadId'>();
export type ThreadId = z.infer<typeof ThreadIdSchema>;
export const TurnIdSchema = z.string().min(1).brand<'TurnId'>();
export type TurnId = z.infer<typeof TurnIdSchema>;
export const ProviderInstanceIdSchema = z.string().min(1).brand<'ProviderInstanceId'>();
export type ProviderInstanceId = z.infer<typeof ProviderInstanceIdSchema>;

/** Origin of a Provider-discovered Agent Skill. */
export const ProviderSkillScopeSchema = z.enum([
  'project',
  'personal',
  'plugin',
  'builtin',
  'managed',
]);
export type ProviderSkillScope = z.infer<typeof ProviderSkillScopeSchema>;

/** Per-Provider availability retained when a shared Skill path is deduplicated. */
export const ProviderSkillAvailabilitySchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  kind: ProviderKindSchema,
  displayName: z.string().min(1),
  enabled: z.boolean(),
});
export type ProviderSkillAvailability = z.infer<typeof ProviderSkillAvailabilitySchema>;

/** How a discovered Skill is selected and executed by the active Provider. */
export const ProviderSkillExecutionSchema = z.discriminatedUnion('kind', [
  z.object({
    kind: z.literal('file'),
    invocation: z.string().trim().min(1),
  }),
  z.object({
    kind: z.literal('native'),
    invocation: z.string().trim().min(1),
    aliases: z.array(z.string().trim().min(1)).default([]),
  }),
]);
export type ProviderSkillExecution = z.infer<typeof ProviderSkillExecutionSchema>;

/** Safe Renderer projection of one discovered Skill. Native paths remain Runtime-owned. */
export const ProviderSkillUpdateSchema = z.object({
  status: z.enum(['idle', 'checking', 'current', 'available', 'unsupported', 'error', 'updating']),
  reason: z.string().optional(),
  checkedAt: z.string().datetime().optional(),
  detail: z.string().max(10240).optional(),
});
export type ProviderSkillUpdate = z.infer<typeof ProviderSkillUpdateSchema>;

export const ProviderSkillSourceSchema = z.object({
  repository: z.string(),
  url: z.string().url().optional(),
  installedAt: z.string().datetime().optional(),
  updatedAt: z.string().datetime().optional(),
});

export const DiscoveredProviderSkillSchema = z.object({
  id: z.string().min(1),
  name: z.string().min(1),
  description: z.string(),
  scope: ProviderSkillScopeSchema,
  sourceName: z.string().min(1).optional(),
  pluginOwner: PluginOwnerSchema.optional(),
  source: ProviderSkillSourceSchema.optional(),
  update: ProviderSkillUpdateSchema.optional(),
  execution: ProviderSkillExecutionSchema,
  enabled: z.boolean(),
  manageable: z.boolean(),
  revealable: z.boolean(),
  providers: z.array(ProviderSkillAvailabilitySchema).min(1),
});
export type DiscoveredProviderSkill = z.infer<typeof DiscoveredProviderSkillSchema>;

export const ProviderSkillDiscoveryFailureSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  displayName: z.string().min(1),
  message: z.string().min(1),
});
export type ProviderSkillDiscoveryFailure = z.infer<typeof ProviderSkillDiscoveryFailureSchema>;

export const ProviderSkillInventorySchema = z.object({
  skills: z.array(DiscoveredProviderSkillSchema),
  failures: z.array(ProviderSkillDiscoveryFailureSchema),
});
export type ProviderSkillInventory = z.infer<typeof ProviderSkillInventorySchema>;

/** Main-only native target resolved from an opaque discovered Skill id. */
export const ProviderSkillNativeTargetSchema = z.object({
  absolutePath: z.string().min(1),
});
export type ProviderSkillNativeTarget = z.infer<typeof ProviderSkillNativeTargetSchema>;

/** Bounded Skill source returned to Renderer only after an opaque-id lookup. */
export const ProviderSkillContentSchema = z.object({
  markdown: z.string().max(1024 * 1024),
});
export type ProviderSkillContent = z.infer<typeof ProviderSkillContentSchema>;

export const ProviderSkillSetEnabledInputSchema = z
  .object({
    skillId: z.string().min(1),
    enabled: z.boolean(),
  })
  .strict();
export type ProviderSkillSetEnabledInput = z.infer<typeof ProviderSkillSetEnabledInputSchema>;

export const ProviderSkillCreatePersonalInputSchema = z
  .object({
    name: z.string().trim().min(1).max(64),
  })
  .strict();
export type ProviderSkillCreatePersonalInput = z.infer<
  typeof ProviderSkillCreatePersonalInputSchema
>;

export const ProviderAccountIdSchema = z.string().uuid().brand<'ProviderAccountId'>();
export type ProviderAccountId = z.infer<typeof ProviderAccountIdSchema>;

export const ProviderAccountAuthStatusSchema = z.enum([
  'authenticated',
  'reauthentication_required',
  'unavailable',
  'unknown',
]);
export type ProviderAccountAuthStatus = z.infer<typeof ProviderAccountAuthStatusSchema>;

/** Renderer-safe identity and authentication state for one Runtime-managed account. */
export const ProviderManagedAccountSummarySchema = z.object({
  accountId: ProviderAccountIdSchema,
  providerInstanceId: ProviderInstanceIdSchema,
  provider: z.enum(['codex', 'claude']),
  email: z.string().email().max(320),
  organizationId: z.string().trim().min(1).max(320).nullable().default(null),
  organizationName: z.string().trim().min(1).max(160).nullable().default(null),
  workspaceId: z.string().trim().min(1).max(320).nullable().default(null),
  workspaceName: z.string().trim().min(1).max(160).nullable().default(null),
  authStatus: ProviderAccountAuthStatusSchema,
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
  lastAuthenticatedAt: z.string().datetime(),
});
export type ProviderManagedAccountSummary = z.infer<typeof ProviderManagedAccountSummarySchema>;

export const ProviderSystemAccountSummarySchema = z.object({
  authStatus: ProviderAccountAuthStatusSchema,
  email: z.string().email().max(320).nullable().default(null),
  label: z.string().trim().min(1).max(160).nullable().default(null),
});
export type ProviderSystemAccountSummary = z.infer<typeof ProviderSystemAccountSummarySchema>;

export const ProviderAccountStateSchema = z.object({
  providerInstanceId: ProviderInstanceIdSchema,
  provider: z.enum(['codex', 'claude']),
  accounts: z.array(ProviderManagedAccountSummarySchema),
  activeAccountId: ProviderAccountIdSchema.nullable(),
  systemDefault: ProviderSystemAccountSummarySchema,
});
export type ProviderAccountState = z.infer<typeof ProviderAccountStateSchema>;

export const ProviderUsageWindowSchema = z.object({
  usedPercent: z.number().min(0).max(100),
  windowMinutes: z.number().int().positive(),
  resetsAt: z.string().datetime().nullable(),
});
export type ProviderUsageWindow = z.infer<typeof ProviderUsageWindowSchema>;

export const ProviderAccountUsageStatusSchema = z.enum(['fetching', 'ok', 'error', 'unavailable']);
export type ProviderAccountUsageStatus = z.infer<typeof ProviderAccountUsageStatusSchema>;

export const CodexResetCreditSchema = z.object({
  grantedAt: z.string().datetime().nullable(),
  expiresAt: z.string().datetime().nullable(),
});
export type CodexResetCredit = z.infer<typeof CodexResetCreditSchema>;

export const CodexResetCreditsSchema = z.object({
  availableCount: z.number().int().nonnegative(),
  nextExpiresAt: z.string().datetime().nullable(),
  availableCredits: z.array(CodexResetCreditSchema),
  /** Opaque compare token for the exact account and quota offer shown to the user. */
  offerRevision: z.string().min(1).max(128),
});
export type CodexResetCredits = z.infer<typeof CodexResetCreditsSchema>;

/** Renderer-safe quota snapshot for one system or Runtime-managed Provider account. */
export const ProviderAccountUsageSnapshotSchema = z.object({
  providerInstanceId: ProviderInstanceIdSchema,
  accountId: ProviderAccountIdSchema.nullable(),
  provider: z.enum(['codex', 'claude']),
  status: ProviderAccountUsageStatusSchema,
  session: ProviderUsageWindowSchema.nullable(),
  weekly: ProviderUsageWindowSchema.nullable(),
  planType: z.string().trim().min(1).max(80).nullable().default(null),
  resetCredits: CodexResetCreditsSchema.nullable().default(null),
  updatedAt: z.string().datetime(),
  error: z.string().trim().min(1).max(500).nullable(),
});
export type ProviderAccountUsageSnapshot = z.infer<typeof ProviderAccountUsageSnapshotSchema>;

export const ProviderAccountUsageRefreshInputSchema = z
  .object({
    providerInstanceId: ProviderInstanceIdSchema.optional(),
    accountId: ProviderAccountIdSchema.nullable().optional(),
    allAccounts: z.boolean().optional(),
  })
  .strict()
  .refine((input) => input.accountId === undefined || input.providerInstanceId !== undefined, {
    message: 'providerInstanceId is required when accountId is provided.',
  });
export type ProviderAccountUsageRefreshInput = z.infer<
  typeof ProviderAccountUsageRefreshInputSchema
>;

export const CodexResetCreditConsumeInputSchema = z
  .object({
    providerInstanceId: ProviderInstanceIdSchema,
    accountId: ProviderAccountIdSchema.nullable(),
    offerRevision: z.string().min(1).max(128),
  })
  .strict();
export type CodexResetCreditConsumeInput = z.infer<typeof CodexResetCreditConsumeInputSchema>;

export const CodexResetCreditOutcomeSchema = z.enum([
  'reset',
  'nothingToReset',
  'noCredit',
  'alreadyRedeemed',
]);
export type CodexResetCreditOutcome = z.infer<typeof CodexResetCreditOutcomeSchema>;

export const CodexResetCreditConsumeResultSchema = z.discriminatedUnion('status', [
  z.object({
    status: z.literal('completed'),
    outcome: CodexResetCreditOutcomeSchema,
    snapshot: ProviderAccountUsageSnapshotSchema,
  }),
  z.object({
    status: z.literal('rejected'),
    reason: z.enum(['accountChanged', 'accountMissing', 'offerChanged', 'offerUnavailable']),
    snapshot: ProviderAccountUsageSnapshotSchema.nullable(),
  }),
]);
export type CodexResetCreditConsumeResult = z.infer<typeof CodexResetCreditConsumeResultSchema>;

export const ProviderAccountMutationInputSchema = z
  .object({ providerInstanceId: ProviderInstanceIdSchema })
  .strict();
export const ProviderAccountTargetInputSchema = z
  .object({
    providerInstanceId: ProviderInstanceIdSchema,
    accountId: ProviderAccountIdSchema,
  })
  .strict();
export const ProviderAccountSelectionInputSchema = z
  .object({
    providerInstanceId: ProviderInstanceIdSchema,
    accountId: ProviderAccountIdSchema.nullable(),
  })
  .strict();
export const ProviderAccountCancelResultSchema = z.object({ cancelled: z.boolean() });
export const ProviderAccountLoginResultSchema = z.discriminatedUnion('status', [
  z.object({ status: z.literal('completed'), state: ProviderAccountStateSchema }),
  z.object({ status: z.literal('cancelled') }),
  z.object({ status: z.literal('timed_out') }),
]);
export type ProviderAccountMutationInput = z.infer<typeof ProviderAccountMutationInputSchema>;
export type ProviderAccountTargetInput = z.infer<typeof ProviderAccountTargetInputSchema>;
export type ProviderAccountSelectionInput = z.infer<typeof ProviderAccountSelectionInputSchema>;
export type ProviderAccountCancelResult = z.infer<typeof ProviderAccountCancelResultSchema>;
export type ProviderAccountLoginResult = z.infer<typeof ProviderAccountLoginResultSchema>;

export const ModelSelectionOptionsSchema = z.record(
  z.string(),
  z.union([z.string(), z.number(), z.boolean()]),
);
export type ModelSelectionOptions = z.infer<typeof ModelSelectionOptionsSchema>;

export const ModelSelectionSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  model: z.string().min(1),
  options: ModelSelectionOptionsSchema.optional(),
});
export type ModelSelection = z.infer<typeof ModelSelectionSchema>;

const CodexFeatureSchema = z.enum([
  'turn.steer',
  'session.compact',
  'thread.read',
  'thread.fork',
  'model.list',
  'skills.list',
  'mcp.status',
  'mcp.oauth',
  'account.usage',
  'account.rateLimits',
  'approval',
  'userInput',
]);
const ClaudeFeatureSchema = z.enum([
  'turn.steer',
  'session.compact',
  'session.fork',
  'files.rewind',
  'session.configure',
  'models.list',
  'commands.list',
  'agents.list',
  'skills.reload',
  'mcp.status',
  'usage.context',
  'permission',
  'userInput',
]);
const OpenCodeFeatureSchema = z.enum([
  'turn.steer',
  'session.compact',
  'session.messages',
  'session.fork',
  'session.diff',
  'commands.list',
  'commands.run',
  'agents.list',
  'mcp.status',
  'mcp.connect',
  'mcp.disconnect',
  'mcp.oauth',
  'permission',
  'question',
]);
const PiFeatureSchema = z.enum([
  'turn.steer',
  'turn.followUp',
  'turn.clearQueue',
  'session.fork',
  'session.compact',
  'session.stats',
  'session.setModel',
  'session.setThinkingLevel',
  'resources.skills',
  'resources.extensions',
  'resources.agents',
  'resources.commands',
  'resources.reload',
  'commands.run',
  'extensionUi',
]);

/** Provider-native capabilities. Features are not assumed to be interchangeable. */
export const ProviderCapabilitiesSchema = z.discriminatedUnion('provider', [
  z.object({
    provider: z.literal('codex'),
    resume: z.literal(true),
    features: z.array(CodexFeatureSchema),
  }),
  z.object({
    provider: z.literal('claude'),
    resume: z.literal(true),
    features: z.array(ClaudeFeatureSchema),
  }),
  z.object({
    provider: z.literal('opencode'),
    resume: z.literal(true),
    features: z.array(OpenCodeFeatureSchema),
  }),
  z.object({
    provider: z.literal('pi'),
    resume: z.literal(true),
    features: z.array(PiFeatureSchema),
  }),
]);
export type ProviderCapabilities = z.infer<typeof ProviderCapabilitiesSchema>;

export const ProviderModelSchema = z.object({
  id: z.string().min(1),
  name: z.string().min(1),
  description: z.string().optional(),
  provider: z.string().optional(),
  reasoning: z.boolean().optional(),
  isDefault: z.boolean().default(false),
  reasoningEfforts: z.array(z.string().min(1)).default([]),
  defaultReasoningEffort: z.string().min(1).optional(),
  supportsAutoReasoning: z.boolean().default(false),
  serviceTiers: z.array(z.string().min(1)).default([]),
  defaultServiceTier: z.string().min(1).optional(),
  variantOptions: z.array(z.string().min(1)).optional(),
  contextWindowTokens: z.number().positive().optional(),
  availability: z.enum(['available', 'unavailable', 'unknown']).default('available'),
});
export type ProviderModel = z.infer<typeof ProviderModelSchema>;

/** Durable model catalog owned by the Runtime and keyed by Provider instance. */
export const ProviderModelCatalogSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  kind: ProviderKindSchema,
  configFingerprint: z.string().min(1),
  models: z.array(ProviderModelSchema).min(1),
  discoveredAt: z.string().datetime(),
});
export type ProviderModelCatalog = z.infer<typeof ProviderModelCatalogSchema>;

/** Maps a Provider-facing environment name to a system environment variable name. */
export const ProviderEnvironmentBindingSchema = z.object({
  targetName: z
    .string()
    .trim()
    .regex(/^[A-Za-z_][A-Za-z0-9_]*$/),
  sourceName: z
    .string()
    .trim()
    .regex(/^[A-Za-z_][A-Za-z0-9_]*$/),
});
export type ProviderEnvironmentBinding = z.infer<typeof ProviderEnvironmentBindingSchema>;

/** Authentication metadata safe to expose to the Renderer. */
export const ProviderAuthSchema = z.object({
  status: z.enum(['authenticated', 'unauthenticated', 'not_required', 'unknown']),
  account: z.string().trim().min(1).max(320).optional(),
  label: z.string().trim().min(1).max(120).optional(),
  loginCommand: z.string().trim().min(1).max(200).optional(),
});
export type ProviderAuth = z.infer<typeof ProviderAuthSchema>;

export const ProviderSnapshotSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  kind: ProviderKindSchema,
  displayName: z.string().min(1),
  status: z.enum(['checking', 'ready', 'unavailable', 'unauthenticated', 'incompatible', 'error']),
  installed: z.boolean(),
  auth: ProviderAuthSchema,
  version: z.string().nullable(),
  message: z.string().optional(),
  models: z.array(ProviderModelSchema),
  /** True when models come from the last successful discovery rather than this probe. */
  modelsStale: z.boolean().optional(),
  capabilities: ProviderCapabilitiesSchema,
  /** Native conversation behavior available through Hearth's Plan entry point. */
  supportsPlan: z.boolean().optional(),
  /** Whether Hearth can accept this Provider's permission prompts for the current Chat. */
  supportsAutoAcceptPermissions: z.boolean().optional(),
  /** Native permission modes exposed by this Provider instance. */
  runtimeModes: z.array(RuntimeModeSchema).optional(),
  /** Preferred native permission mode for a newly bound Chat. */
  defaultRuntimeMode: RuntimeModeSchema.optional(),
  checkedAt: z.string().datetime(),
});
export type ProviderSnapshot = z.infer<typeof ProviderSnapshotSchema>;

/** Durable full Provider snapshot keyed by instance and runtime configuration. */
export const ProviderSnapshotCacheSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  kind: ProviderKindSchema,
  configFingerprint: z.string().min(1),
  snapshot: ProviderSnapshotSchema,
  checkedAt: z.string().datetime(),
});
export type ProviderSnapshotCache = z.infer<typeof ProviderSnapshotCacheSchema>;

export const ProviderBackgroundActivitySchema = z.object({
  visible: z.boolean(),
  focused: z.boolean(),
  recentlyInteracted: z.boolean(),
  scope: z.literal('provider-status'),
  ttlMs: z.number().int().min(1_000).max(120_000),
  observedAt: z.string().datetime(),
});
export type ProviderBackgroundActivity = z.infer<typeof ProviderBackgroundActivitySchema>;

export const ProviderHostPowerStateSchema = z.object({
  suspended: z.boolean(),
  locked: z.boolean(),
  lowPower: z.boolean(),
  thermalState: z.enum(['unknown', 'nominal', 'fair', 'serious', 'critical']),
});
export type ProviderHostPowerState = z.infer<typeof ProviderHostPowerStateSchema>;

export const ProviderResumeCursorSchema = z.discriminatedUnion('provider', [
  z.object({ provider: z.literal('codex'), threadId: z.string().min(1) }),
  z.object({
    provider: z.literal('claude'),
    sessionId: z.string().min(1),
    resumeSessionAt: z.string().min(1).optional(),
  }),
  z.object({ provider: z.literal('opencode'), sessionId: z.string().min(1) }),
  z.object({
    provider: z.literal('pi'),
    sessionId: z.string().min(1),
    sessionFile: z.string().min(1),
  }),
]);
export type ProviderResumeCursor = z.infer<typeof ProviderResumeCursorSchema>;

export const ProviderSessionStatusSchema = z.enum([
  'starting',
  'ready',
  'running',
  'interrupted',
  'recoveryFailed',
  'error',
  'stopped',
]);
export type ProviderSessionStatus = z.infer<typeof ProviderSessionStatusSchema>;

export const ProviderSessionSchema = z.object({
  threadId: ThreadIdSchema,
  providerInstanceId: ProviderInstanceIdSchema,
  providerAccountId: ProviderAccountIdSchema.nullable().optional(),
  provider: ProviderKindSchema,
  status: ProviderSessionStatusSchema,
  cwd: z.string().min(1),
  runtimeMode: RuntimeModeSchema,
  autoAcceptPermissions: z.boolean().optional(),
  modelSelection: ModelSelectionSchema.optional(),
  resumeCursor: ProviderResumeCursorSchema.optional(),
  activeTurnId: TurnIdSchema.optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
  lastError: z.string().optional(),
});
export type ProviderSession = z.infer<typeof ProviderSessionSchema>;

export const ApprovalDecisionSchema = z.union([
  z.enum(['accept', 'acceptForSession', 'acceptAlways', 'decline', 'cancel']),
  z.string().regex(/^option:\d+$/),
]);
export type ApprovalDecision = z.infer<typeof ApprovalDecisionSchema>;
export const StartSessionInputSchema = z.object({
  threadId: ThreadIdSchema.optional(),
  providerInstanceId: ProviderInstanceIdSchema,
  cwd: z.string().min(1),
  runtimeMode: RuntimeModeSchema,
  autoAcceptPermissions: z.boolean().optional(),
  modelSelection: ModelSelectionSchema.optional(),
});
export type StartSessionInput = z.infer<typeof StartSessionInputSchema>;
export const SendTurnInputSchema = z.object({
  threadId: ThreadIdSchema,
  input: z.string(),
  images: z.array(ProviderImageInputSchema).max(8).optional(),
  command: z.string().min(1).max(256).optional(),
  // Runtime resolves these stable component references to execution-host resources.
  /** Stable plugin references; native paths and invocation payloads are resolved by Runtime. */
  pluginCalls: z.array(z.object({ pluginId: z.string(), componentId: z.string() })).optional(),
  modelSelection: ModelSelectionSchema.optional(),
  runtimeMode: RuntimeModeSchema.optional(),
  interactionMode: z.enum(['default', 'plan']).optional(),
  autoAcceptPermissions: z.boolean().optional(),
});
export type SendTurnInput = z.infer<typeof SendTurnInputSchema>;
export const TurnStartResultSchema = z.object({
  threadId: ThreadIdSchema,
  turnId: TurnIdSchema,
  resumeCursor: ProviderResumeCursorSchema.optional(),
});
export type TurnStartResult = z.infer<typeof TurnStartResultSchema>;
export const ApprovalResponseInputSchema = z.object({
  threadId: ThreadIdSchema,
  requestId: z.string().min(1),
  decision: ApprovalDecisionSchema,
});
export type ApprovalResponseInput = z.infer<typeof ApprovalResponseInputSchema>;
/** Preserves whether each submitted answer came from choices or custom text. */
export const UserInputAnswerDetailsSchema = z.record(
  z.string(),
  z.object({ selected: z.array(z.string()), custom: z.string().optional() }),
);
export type UserInputAnswerDetails = z.infer<typeof UserInputAnswerDetailsSchema>;
export const UserInputResponseSchema = z.object({
  threadId: ThreadIdSchema,
  requestId: z.string().min(1),
  answers: z.record(z.string(), z.array(z.string())),
  answerDetails: UserInputAnswerDetailsSchema.optional(),
});
export type UserInputResponse = z.infer<typeof UserInputResponseSchema>;

export const ProviderInstanceConfigSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  kind: ProviderKindSchema,
  displayName: z.string().min(1),
  enabled: z.boolean(),
  binaryPath: z.string().min(1),
  homePath: z.string().min(1).optional(),
  shadowHomePath: z.string().min(1).optional(),
  launchArgs: z.array(z.string().min(1).max(1024)).max(32).default([]),
  // Missing legacy values inherit defaults; an explicit empty array stays empty.
  terminalLaunchArgs: z
    .array(
      z
        .string()
        .min(1)
        .max(1024)
        .refine((value) => !value.includes('\0')),
    )
    .max(64)
    .optional(),
  serverUrl: z.url().optional(),
  agentDir: z.string().min(1).optional(),
  environmentVariables: z.record(z.string().min(1), z.string().min(1)).default({}),
});
export type ProviderInstanceConfig = z.infer<typeof ProviderInstanceConfigSchema>;

/** Safe Provider configuration exposed to the sandboxed Renderer without resolved values. */
export const ProviderSettingsConfigSchema = ProviderInstanceConfigSchema.omit({
  environmentVariables: true,
})
  .extend({
    environmentBindings: z.array(ProviderEnvironmentBindingSchema).max(100),
  })
  .strict();
export type ProviderSettingsConfig = z.infer<typeof ProviderSettingsConfigSchema>;

export const ProviderMaintenanceActionSchema = z.enum(['install', 'update']);
export type ProviderMaintenanceAction = z.infer<typeof ProviderMaintenanceActionSchema>;
export const ProviderMaintenanceMethodSchema = z.object({
  id: z.string().min(1),
  label: z.string().min(1),
  packageManager: z.enum([
    'npm',
    'bun',
    'pnpm',
    'vite-plus',
    'yarn',
    'homebrew',
    'winget',
    'apt',
    'dnf',
    'apk',
    'scoop',
    'chocolatey',
    'standalone',
    'native',
    'documentation',
  ]),
  actions: z.array(ProviderMaintenanceActionSchema).min(1),
  direct: z.boolean(),
  commandPreview: z.string().min(1).optional(),
  unavailableReason: z.string().min(1).optional(),
});
export type ProviderMaintenanceMethod = z.infer<typeof ProviderMaintenanceMethodSchema>;
export const ProviderMaintenanceInfoSchema = z.object({
  methods: z.array(ProviderMaintenanceMethodSchema),
  latestVersion: z.string().nullable(),
  updateAvailable: z.boolean(),
  checking: z.boolean(),
});
export type ProviderMaintenanceInfo = z.infer<typeof ProviderMaintenanceInfoSchema>;

/** Combines persisted settings with the latest optional runtime probe. */
export const ProviderSettingsEntrySchema = z.object({
  config: ProviderSettingsConfigSchema,
  snapshot: ProviderSnapshotSchema.nullable(),
  terminalLaunchable: z.boolean(),
  isDefault: z.boolean(),
  maintenance: ProviderMaintenanceInfoSchema,
});
export type ProviderSettingsEntry = z.infer<typeof ProviderSettingsEntrySchema>;

/** Applies only fields that are editable from the Provider settings surface. */
export const ProviderSettingsPatchSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  enabled: z.boolean().optional(),
  displayName: z.string().trim().min(1).max(80).optional(),
  binaryPath: z.string().trim().min(1).optional(),
  homePath: z.string().trim().min(1).nullable().optional(),
  shadowHomePath: z.string().trim().min(1).nullable().optional(),
  launchArgs: z.array(z.string().trim().min(1).max(1024)).max(32).optional(),
  terminalLaunchArgs: ProviderInstanceConfigSchema.shape.terminalLaunchArgs,
  serverUrl: z.url().nullable().optional(),
  agentDir: z.string().trim().min(1).nullable().optional(),
  environmentBindings: z.array(ProviderEnvironmentBindingSchema).max(100).optional(),
});
export type ProviderSettingsPatch = z.infer<typeof ProviderSettingsPatchSchema>;

/** Optional user instructions appended after the fixed commit-message rules. */
export const DEFAULT_COMMIT_MESSAGE_PROMPT = '';
/** Bounds application-wide prompt persistence and Provider request size. */
export const MAX_COMMIT_MESSAGE_PROMPT_LENGTH = 4_000;

export const ProviderApplicationSettingsSchema = z.object({
  agentStatusHooksEnabled: z.boolean().default(true),
  checkForUpdates: z.boolean().default(true),
  defaultChatModel: ModelSelectionSchema.nullable().default(null),
  chatTitleModel: ModelSelectionSchema.nullable().default(null),
  commitMessageModel: ModelSelectionSchema.nullable().default(null),
  commitMessagePrompt: z
    .string()
    .max(MAX_COMMIT_MESSAGE_PROMPT_LENGTH)
    .default(DEFAULT_COMMIT_MESSAGE_PROMPT),
  disabledPluginIds: z.array(z.string()).optional(),
  disabledSkillIds: z.array(z.string().min(1)).max(1_000).default([]),
});
export type ProviderApplicationSettings = z.infer<typeof ProviderApplicationSettingsSchema>;
export const ProviderApplicationSettingsPatchSchema = z
  .object({
    agentStatusHooksEnabled: z.boolean().optional(),
    checkForUpdates: z.boolean().optional(),
    defaultChatModel: ModelSelectionSchema.nullable().optional(),
    chatTitleModel: ModelSelectionSchema.nullable().optional(),
    commitMessageModel: ModelSelectionSchema.nullable().optional(),
    commitMessagePrompt: z.string().max(MAX_COMMIT_MESSAGE_PROMPT_LENGTH).optional(),
    disabledSkillIds: z.array(z.string().min(1)).max(1_000).optional(),
  })
  .strict();
export type ProviderApplicationSettingsPatch = z.infer<
  typeof ProviderApplicationSettingsPatchSchema
>;

export const ProviderMaintenancePrepareInputSchema = z
  .object({
    instanceId: ProviderInstanceIdSchema,
    action: ProviderMaintenanceActionSchema,
    methodId: z.string().min(1),
  })
  .strict();
export type ProviderMaintenancePrepareInput = z.infer<typeof ProviderMaintenancePrepareInputSchema>;
export const ProviderMaintenanceResolutionIdSchema = z
  .string()
  .uuid()
  .brand<'ProviderMaintenanceResolutionId'>();
export type ProviderMaintenanceResolutionId = z.infer<typeof ProviderMaintenanceResolutionIdSchema>;
export const ProviderMaintenancePreviewSchema = z.object({
  resolutionId: ProviderMaintenanceResolutionIdSchema,
  instanceId: ProviderInstanceIdSchema,
  action: ProviderMaintenanceActionSchema,
  methodLabel: z.string().min(1),
  commandPreview: z.string().min(1),
  expiresAt: z.string().datetime(),
});
export type ProviderMaintenancePreview = z.infer<typeof ProviderMaintenancePreviewSchema>;
export const ProviderMaintenanceResultSchema = z.object({
  instanceId: ProviderInstanceIdSchema,
  action: ProviderMaintenanceActionSchema,
  stdout: z.string(),
  stderr: z.string(),
});
export type ProviderMaintenanceResult = z.infer<typeof ProviderMaintenanceResultSchema>;

export const GenerateCommitMessageInputSchema = z
  .object({
    workspaceId: z.string().min(1).brand<'WorkspaceId'>(),
    scope: z.enum(['auto', 'staged', 'working-tree']).default('auto'),
  })
  .strict();
export type GenerateCommitMessageInput = z.infer<typeof GenerateCommitMessageInputSchema>;
export const CancelCommitMessageGenerationInputSchema = z
  .object({ workspaceId: z.string().min(1).brand<'WorkspaceId'>() })
  .strict();
export type CancelCommitMessageGenerationInput = z.infer<
  typeof CancelCommitMessageGenerationInputSchema
>;
export const CancelCommitMessageGenerationResultSchema = z.object({
  cancelled: z.boolean(),
});
export type CancelCommitMessageGenerationResult = z.infer<
  typeof CancelCommitMessageGenerationResultSchema
>;
export const GenerateCommitMessageResultSchema = z.discriminatedUnion('status', [
  z.object({
    status: z.literal('completed'),
    message: z
      .string()
      .min(1)
      .max(4 * 1024 * 1024),
  }),
  z.object({
    status: z.literal('cancelled'),
  }),
]);
export type GenerateCommitMessageResult = z.infer<typeof GenerateCommitMessageResultSchema>;
