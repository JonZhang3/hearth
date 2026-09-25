import { z } from 'zod';

/** Minimal app-server protocol schemas used by Hearth. Raw SDK payloads stop here. */
export const CodexJsonRpcMessageSchema = z.looseObject({
  id: z.union([z.string(), z.number()]).optional(),
  method: z.string().optional(),
  params: z.unknown().optional(),
  result: z.unknown().optional(),
  error: z.unknown().optional(),
});

export const CodexAccountReadResultSchema = z.looseObject({
  account: z
    .looseObject({
      type: z.string().optional(),
      email: z.string().optional(),
      planType: z.string().optional(),
    })
    .nullable()
    .optional(),
  requiresOpenaiAuth: z.boolean().optional(),
});

export const CodexModelListResultSchema = z.looseObject({
  data: z
    .array(
      z.looseObject({
        id: z.string().optional(),
        model: z.string().optional(),
        displayName: z.string().optional(),
        description: z.string().optional(),
        isDefault: z.boolean().optional(),
        defaultReasoningEffort: z.string().optional(),
        supportedReasoningEfforts: z.array(z.unknown()).optional(),
        serviceTiers: z.array(z.unknown()).optional(),
        additionalSpeedTiers: z.array(z.string()).optional(),
        supportedServiceTiers: z.array(z.unknown()).optional(),
        defaultServiceTier: z.string().nullable().optional(),
      }),
    )
    .optional(),
  models: z
    .array(
      z.looseObject({
        id: z.string().optional(),
        model: z.string().optional(),
        displayName: z.string().optional(),
        description: z.string().optional(),
        isDefault: z.boolean().optional(),
        defaultReasoningEffort: z.string().optional(),
        supportedReasoningEfforts: z.array(z.unknown()).optional(),
        serviceTiers: z.array(z.unknown()).optional(),
        additionalSpeedTiers: z.array(z.string()).optional(),
        supportedServiceTiers: z.array(z.unknown()).optional(),
        defaultServiceTier: z.string().nullable().optional(),
      }),
    )
    .optional(),
  nextCursor: z.string().nullable().optional(),
});

export const CodexThreadResultSchema = z.looseObject({
  thread: z.looseObject({ id: z.string().min(1) }),
});

export const CodexThreadWithTurnsResultSchema = z.looseObject({
  thread: z.looseObject({
    id: z.string().min(1),
    turns: z.array(z.looseObject({ id: z.string().min(1) })),
  }),
});

export const CodexTurnResultSchema = z.looseObject({
  turn: z.looseObject({ id: z.string().min(1) }),
});

export const CodexObjectResultSchema = z.looseObject({});
