import type { TriggerRow } from '@/editor/trigger-card.component';

/**
 * What the Triggers panel needs to know about a row and nothing else: the order
 * the list is shown in, whether two rows hold the same thing, how a payload
 * reads once stored, and what names a trigger in a message. Pure functions,
 * read off a row; the panel holds the state.
 */

/**
 * Puts the triggers back in the order the server used to settle.
 *
 * It cannot settle it any more: the name is encrypted at rest, and sorting on a
 * ciphertext orders noise. The comparison is on code units rather than through
 * `localeCompare`, which is what SQLite's default collation did — the point is
 * the same order as before, not a better one.
 */
export function byNameDescending(rows: TriggerRow[]): TriggerRow[] {
  return rows.sort((a, b) => (a.name < b.name ? 1 : a.name > b.name ? -1 : 0));
}

/** Compares what is stored; the on-screen key and the record id are not part of it. */
export function sameRow(a: TriggerRow, b: TriggerRow): boolean {
  return (
    a.name === b.name &&
    a.schedule === b.schedule &&
    a.payload === b.payload &&
    a.active === b.active &&
    a.maxQueue === b.maxQueue &&
    a.kind === b.kind &&
    a.startupDelayMinutes === b.startupDelayMinutes &&
    a.timezone === b.timezone
  );
}

/**
 * The rows hold what the database holds, as load() would show it. The payload is
 * compared once stored — parsed by Save, formatted by load() — so that a payload
 * typed on one line does not read as a change once it comes back indented.
 */
export function sameTriggers(rows: TriggerRow[], fresh: Map<string, TriggerRow>): boolean {
  if (rows.length !== fresh.size) return false;
  return rows.every((row) => {
    const stored = fresh.get(row.id);
    return !!stored && sameRow(asStored(row), stored);
  });
}

export function asStored(row: TriggerRow): TriggerRow {
  const text = row.payload.trim();
  try {
    return { ...row, payload: formatPayload(text ? JSON.parse(text) : {}) };
  } catch {
    return row;
  }
}

/** What names a trigger in a message: its name, or its schedule for an unnamed one. */
export function label(row: TriggerRow): string {
  return row.name.trim() || row.schedule.trim() || 'unnamed trigger';
}

export function formatPayload(payload: unknown): string {
  if (payload == null) return '';
  if (typeof payload === 'string') return payload;
  return JSON.stringify(payload, null, 2);
}
