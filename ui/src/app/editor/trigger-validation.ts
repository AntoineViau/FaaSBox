import type { HttpErrorResponse } from '@angular/common/http';

import { errorText } from '@/editor/error-text';
import type { TriggerRow } from '@/editor/trigger-card.component';

/**
 * What a trigger needs before it is sent, and what a refusal means once it is.
 * Pure functions, beside the panel that calls them.
 *
 * The server stays the judge — it refuses a blank name, a missing or invalid
 * cron expression, a second route — but a required field left empty is known
 * here already, and sending it only to read PocketBase's "Failed to create
 * record." back is the least helpful way to say so. What the server alone can
 * weigh (a cron expression that does not parse, a second route) comes back in
 * its own words, which are written for the user.
 */

/** The fields a trigger can be missing, which the card marks. */
export type TriggerField = 'name' | 'schedule';

/** What this trigger still needs before Save can send it. */
export function missingFields(row: TriggerRow): TriggerField[] {
  const missing: TriggerField[] = [];
  if (!row.name.trim()) missing.push('name');
  if (row.kind === 'cron' && !row.schedule.trim()) missing.push('schedule');
  return missing;
}

/** The sentence a card shows for what is missing. */
export function missingMessage(missing: readonly TriggerField[]): string {
  const sentences: string[] = [];
  if (missing.includes('name')) sentences.push('Give this trigger a name.');
  if (missing.includes('schedule')) {
    sentences.push(
      'A schedule needs a cron expression: five fields, minute hour day-of-month month day-of-week.',
    );
  }
  return sentences.join(' ');
}

/** The labels the card shows, for the columns a refusal may name. */
const FIELD_LABELS: Record<string, string> = {
  name: 'Name',
  schedule: 'Schedule',
  payload: 'Payload',
  maxQueue: 'Max queue',
  startupDelayMinutes: 'Delay',
  timezone: 'Timezone',
  kind: 'Kind',
};

/**
 * Why the server refused a trigger, as a sentence. A field refused by
 * PocketBase's own validation comes back as "Failed to create record." with
 * the detail under `data`: the detail is what the user can act on, so it is
 * what is shown, under the label the card uses. Anything else is read as
 * everywhere in the editor (errorText).
 */
export function triggerWriteError(e: unknown): string {
  const data = ((e as HttpErrorResponse)?.error as { data?: unknown } | null)?.data;
  if (data && typeof data === 'object') {
    const parts = Object.entries(data as Record<string, { message?: unknown }>)
      .filter(([, detail]) => typeof detail?.message === 'string')
      .map(([field, detail]) => `${FIELD_LABELS[field] ?? field}: ${String(detail.message)}`);
    if (parts.length) return parts.join(' ');
  }
  return errorText(e);
}
