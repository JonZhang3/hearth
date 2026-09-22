import {
  ResourceOwnershipRecordSchema,
  type ResourceOwnershipRecord,
  type TerminalSessionId,
} from '@hearth/contracts';

/** Records stable session-to-process ownership without starting a resource sampler. */
export class ResourceOwnershipRegistry {
  private readonly records = new Map<TerminalSessionId, ResourceOwnershipRecord>();

  register(record: ResourceOwnershipRecord): ResourceOwnershipRecord {
    const value = ResourceOwnershipRecordSchema.parse(record);
    if (this.records.has(value.sessionId))
      throw new Error(`Resource ownership already exists for ${value.sessionId}.`);
    this.records.set(value.sessionId, value);
    return value;
  }

  update(
    sessionId: TerminalSessionId,
    patch: Partial<Pick<ResourceOwnershipRecord, 'state' | 'rootProcess' | 'ownershipScope'>>,
  ): ResourceOwnershipRecord {
    const current = this.records.get(sessionId);
    if (!current) throw new Error(`Resource ownership does not exist for ${sessionId}.`);
    const value = ResourceOwnershipRecordSchema.parse({ ...current, ...patch });
    this.records.set(sessionId, value);
    return value;
  }

  get(sessionId: TerminalSessionId): ResourceOwnershipRecord | undefined {
    return this.records.get(sessionId);
  }

  remove(sessionId: TerminalSessionId): void {
    this.records.delete(sessionId);
  }

  list(): ResourceOwnershipRecord[] {
    return [...this.records.values()];
  }
}
