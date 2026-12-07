import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { firstValueFrom } from 'rxjs';

import type { FaasboxTrigger } from '@/models/faasbox-trigger.model';
import { TriggersService } from '@/editor/triggers.service';
import { DEFAULT_SCHEDULE } from '@/editor/cron-presets';
import { TriggerCardComponent, type TriggerRow } from '@/editor/trigger-card.component';
import { PageAccountsComponent } from '@/editor/page-accounts.component';
import { BROWSER_TIMEZONE } from '@/editor/timezone-select.component';
import { errorText } from '@/editor/error-text';
import type { SyncOutcome } from '@/editor/remote-change';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import { ZardAlertComponent } from '@shared/components/alert';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * The Triggers panel.
 *
 * Nothing here is written as it is typed: adding, editing and deleting all stay
 * on screen until Save, which reconciles the list with the database. Immediate
 * writes left a refused schedule displayed as if it had been accepted.
 *
 * The accounts of the public page, under the cards, are the exception, and a
 * component of their own (page-accounts.component.ts): they write at once, and
 * Save does not cover them. This panel only mounts it and says whether a route
 * is on screen.
 *
 * Past the 300-line guideline, deliberately: the overshoot is the comments
 * carrying the save/switch constraints, and the helpers at the bottom read
 * nothing but a row. The next cut, if one is wanted, separates those helpers
 * from the panel — they belong next to TriggerRow, which is declared in the card.
 */
@Component({
  selector: 'app-triggers-editor',
  standalone: true,
  imports: [
    TriggerCardComponent,
    PageAccountsComponent,
    ZardAlertComponent,
    ZardButtonComponent,
    ZardIconComponent,
  ],
  template: `
    <div class="flex h-full flex-col overflow-y-auto p-4">
      @if (errorMessage()) {
        <z-alert class="mb-4" zType="destructive" zTitle="Error" [zDescription]="errorMessage()" />
      }

      @if (isLoading()) {
        <p class="text-sm text-muted-foreground">Loading triggers...</p>
      } @else {
        @if (rows().length === 0) {
          <p class="mb-4 text-sm text-muted-foreground">No triggers configured for this function.</p>
        }

        @for (row of rows(); track row.key) {
          <app-trigger-card
            [row]="row"
            [functionName]="functionName()"
            [pagesUrl]="pagesUrl()"
            [demoMode]="demoMode()"
            (rowChange)="patch(row.key, $event)"
            (removeRow)="remove(row.key)"
          />
        }

        <div class="flex items-center gap-2">
          <!-- The hint goes on the wrapper: a disabled button gets no hover
               event, so a title placed on it would never show. -->
          <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
            <button z-button zType="outline" zSize="sm" [zDisabled]="demoMode()" (click)="add()">
              <z-icon zType="plus" class="mr-1.5 h-4 w-4" />
              Add trigger
            </button>
          </span>
          <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
            <button z-button zType="default" zSize="sm" [disabled]="!canSave()" (click)="save()">
              <z-icon zType="save" class="mr-1.5 h-4 w-4" />
              Save
            </button>
          </span>
          @if (saving()) {
            <span class="text-xs text-muted-foreground">Saving...</span>
          } @else if (isDirty()) {
            <span class="text-xs text-muted-foreground">(unsaved changes)</span>
          }
        </div>
      }

      <!-- Outside the loading branch, so reloading the triggers does not
           rebuild it. It decides alone whether it shows. -->
      <app-page-accounts
        [functionId]="functionId()"
        [hasRoute]="hasRoute()"
        [demoMode]="demoMode()"
      />
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TriggersEditorComponent {
  private readonly triggersService = inject(TriggersService);

  /** What a trigger points at, and what the panel loads and writes on. */
  readonly functionId = input.required<string>();
  /**
   * Seeds the default name of a new trigger, and is the name a route publishes
   * under; never written as a reference.
   */
  readonly functionName = input.required<string>();
  /** The origin of the public pages, or '' when the server serves none. */
  readonly pagesUrl = input('');
  /** A showcase shows the triggers and closes everything that would write one. */
  readonly demoMode = input(false);
  readonly triggerCountChange = output<void>();

  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;

  protected readonly rows = signal<TriggerRow[]>([]);
  protected readonly isLoading = signal(false);
  protected readonly saving = signal(false);
  protected readonly errorMessage = signal('');

  /**
   * What the database is known to hold, keyed by record id. Only rows that
   * exist there are listed: a row absent from it is a creation, and an entry
   * with no row left on screen is a deletion. Recomputing the work at save time
   * from these two lists is what keeps a delete-then-re-add from turning into a
   * removal followed by a different record.
   */
  private readonly saved = signal<Map<string, TriggerRow>>(new Map());

  private nextKey = 0;

  /**
   * Public because the editor asks before switching function: this panel keeps
   * its rows on screen until Save, so leaving it behind loses them silently.
   */
  readonly isDirty = computed(() => {
    const saved = this.saved();
    const rows = this.rows();
    if (rows.length !== saved.size) return true;
    return rows.some((row) => {
      const previous = saved.get(row.id);
      return !previous || !sameRow(previous, row);
    });
  });

  protected readonly canSave = computed(
    () => !this.saving() && this.isDirty() && !this.demoMode(),
  );

  /** A route on screen, saved or not: the accounts below protect its page. */
  protected readonly hasRoute = computed(() => this.rows().some((row) => row.kind === 'route'));
  private readonly pageAccounts = viewChild(PageAccountsComponent);

  constructor() {
    // Keyed on the id: renaming the open function moves no trigger, so the panel
    // has nothing to reload and no reason to drop what is on screen.
    effect(() => {
      const id = this.functionId();
      if (id) {
        this.load(id);
      }
    });
  }

  /**
   * Public because the editor reloads the open function on demand, and the id
   * the effect above keys on does not change then.
   */
  reload(): void {
    this.load(this.functionId());
    this.pageAccounts()?.reload();
  }

  /**
   * Re-reads the triggers after they were written elsewhere, and leaves alone
   * what was typed: the rows are replaced only over an untouched panel, and a
   * collision is reported rather than settled.
   *
   * Whatever the outcome, what was read becomes the reference the next Save
   * reconciles against. After a collision that Save therefore makes the
   * database match the screen — a trigger added elsewhere and not on screen is
   * removed — which is what keeping one's own version means.
   *
   * A panel that is saving or loading is left out: its own round trip is about
   * to settle what it holds. A read that fails says nothing either way.
   */
  async sync(): Promise<SyncOutcome> {
    const functionId = this.functionId();
    if (!functionId || this.saving() || this.isLoading()) return 'unchanged';
    let items: FaasboxTrigger[];
    try {
      items = (await firstValueFrom(this.triggersService.list(functionId))).items;
    } catch {
      return 'unchanged';
    }
    if (this.functionId() !== functionId || this.saving() || this.isLoading()) return 'unchanged';

    const fresh = new Map(items.map((item) => [item.id, this.toRow(item)]));
    if (sameTriggers([...this.saved().values()], fresh)) return 'unchanged';
    if (!this.isDirty()) {
      this.rows.set(byNameDescending([...fresh.values()]));
      this.snapshot();
      return 'applied';
    }
    if (sameTriggers(this.rows(), fresh)) {
      this.snapshot();
      return 'unchanged';
    }
    this.saved.set(fresh);
    return 'conflict';
  }

  private async load(functionId: string): Promise<void> {
    this.isLoading.set(true);
    this.errorMessage.set('');
    try {
      const res = await firstValueFrom(this.triggersService.list(functionId));
      // A slow answer must not land on the function the user switched to.
      if (this.functionId() !== functionId) return;
      this.rows.set(byNameDescending(res.items.map((item) => this.toRow(item))));
      this.snapshot();
    } catch (e) {
      this.errorMessage.set(`Failed to load the triggers: ${errorText(e)}`);
    } finally {
      this.isLoading.set(false);
    }
  }

  protected add(): void {
    if (this.demoMode()) return;
    const fnName = this.functionName();
    const existing = this.rows().length;
    // On screen only: nothing reaches the database until Save.
    this.rows.update((list) => [
      {
        key: this.nextKey++,
        id: '',
        name: existing === 0 ? fnName : `${fnName}-${existing + 1}`,
        schedule: DEFAULT_SCHEDULE,
        payload: '{}',
        active: true,
        maxQueue: 0,
        // The trigger you get without doing anything stays the scheduled one.
        kind: 'cron',
        startupDelayMinutes: 0,
        // The zone of whoever is typing: someone writing "0 3 * * *" means three
        // in the morning where they are, and UTC only by coincidence.
        timezone: BROWSER_TIMEZONE,
      },
      ...list,
    ]);
  }

  protected patch(key: number, changes: Partial<TriggerRow>): void {
    this.rows.update((list) => list.map((row) => (row.key === key ? { ...row, ...changes } : row)));
  }

  protected remove(key: number): void {
    if (this.demoMode()) return;
    this.rows.update((list) => list.filter((row) => row.key !== key));
  }

  protected async save(): Promise<void> {
    if (this.demoMode()) return;
    // Captured once. The writes below are interleaved with awaits, and nothing
    // stops the user from picking another function in the sidebar meanwhile:
    // re-reading the input would file the rest of the rows under it.
    const functionId = this.functionId();
    const rows = this.rows();

    // Every payload is parsed first: a malformed document stops the whole save
    // instead of writing half of it and reporting the rest.
    const payloads = new Map<number, unknown>();
    for (const row of rows) {
      const text = row.payload.trim();
      try {
        payloads.set(row.key, text ? JSON.parse(text) : {});
      } catch {
        this.errorMessage.set(
          `"${label(row)}": the payload is not valid JSON. Nothing was saved.`,
        );
        return;
      }
    }

    this.errorMessage.set('');
    this.saving.set(true);

    const saved = new Map(this.saved());
    const failures: string[] = [];
    let written = false;

    // Deletions first: an entry whose row left the screen has to go.
    for (const [id, previous] of this.saved()) {
      if (rows.some((row) => row.id === id)) continue;
      try {
        await firstValueFrom(this.triggersService.delete(id));
        saved.delete(id);
        written = true;
      } catch (e) {
        failures.push(`"${label(previous)}": ${errorText(e)}`);
      }
    }

    for (const row of rows) {
      const previous = row.id ? saved.get(row.id) : undefined;
      if (previous && sameRow(previous, row)) continue;
      const data: Partial<FaasboxTrigger> = {
        name: row.name,
        schedule: row.schedule,
        function: functionId,
        payload: payloads.get(row.key),
        active: row.active,
        maxQueue: row.maxQueue,
        kind: row.kind,
        startupDelayMinutes: row.startupDelayMinutes,
        timezone: row.timezone,
      };
      try {
        const record = row.id
          ? await firstValueFrom(this.triggersService.update(row.id, data))
          : await firstValueFrom(this.triggersService.create(data));
        // A creation only becomes an update on the next save once its row
        // carries the id the server just handed back.
        this.patch(row.key, { id: record.id });
        saved.set(record.id, { ...row, id: record.id });
        written = true;
      } catch (e) {
        // The other triggers stay written; this one keeps what was typed, so it
        // can be corrected and saved again.
        failures.push(`"${label(row)}": ${errorText(e)}`);
      }
    }

    this.saving.set(false);

    // Never before: the sidebar badge must not announce a schedule the database
    // refused. Not guarded either: the badges are recomputed for every function
    // at once, and the writes that just landed are real whichever function the
    // panel is showing by now.
    if (written) {
      this.triggerCountChange.emit();
    }

    // Past here everything describes the function this save started on. If the
    // panel has moved since, load() has already filled it with another one —
    // its snapshot is not ours to overwrite, and its errors are not ours to
    // report. The writes above stand; only their echo is dropped.
    if (this.functionId() !== functionId) return;

    this.saved.set(saved);

    if (failures.length) {
      this.errorMessage.set(`Failed to save — ${failures.join(' — ')}`);
    }
  }

  private toRow(trigger: FaasboxTrigger): TriggerRow {
    return {
      key: this.nextKey++,
      id: trigger.id,
      name: trigger.name,
      schedule: trigger.schedule,
      payload: formatPayload(trigger.payload),
      active: trigger.active,
      maxQueue: trigger.maxQueue ?? 0,
      // An empty column reads as 'cron', mirroring the server accessor: that is
      // the shape a record written from the PocketBase admin carries. The two
      // other kinds are kept as they are — a route rewritten as a schedule on
      // the next save would unpublish the function behind the user's back.
      kind: trigger.kind === 'startup' || trigger.kind === 'route' ? trigger.kind : 'cron',
      startupDelayMinutes: trigger.startupDelayMinutes ?? 0,
      // Same mirror of the server accessor: an absent or empty column reads
      // 'UTC', which is what it has always meant.
      timezone: trigger.timezone || 'UTC',
    };
  }

  /** Records what the database now holds, which is what isDirty compares against. */
  private snapshot(): void {
    this.saved.set(new Map(this.rows().filter((row) => row.id).map((row) => [row.id, { ...row }])));
  }
}

/**
 * Puts the triggers back in the order the server used to settle.
 *
 * It cannot settle it any more: the name is encrypted at rest, and sorting on a
 * ciphertext orders noise. The comparison is on code units rather than through
 * `localeCompare`, which is what SQLite's default collation did — the point is
 * the same order as before, not a better one.
 */
function byNameDescending(rows: TriggerRow[]): TriggerRow[] {
  return rows.sort((a, b) => (a.name < b.name ? 1 : a.name > b.name ? -1 : 0));
}

/** Compares what is stored; the on-screen key and the record id are not part of it. */
function sameRow(a: TriggerRow, b: TriggerRow): boolean {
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
function sameTriggers(rows: TriggerRow[], fresh: Map<string, TriggerRow>): boolean {
  if (rows.length !== fresh.size) return false;
  return rows.every((row) => {
    const stored = fresh.get(row.id);
    return !!stored && sameRow(asStored(row), stored);
  });
}

function asStored(row: TriggerRow): TriggerRow {
  const text = row.payload.trim();
  try {
    return { ...row, payload: formatPayload(text ? JSON.parse(text) : {}) };
  } catch {
    return row;
  }
}

/** What names a trigger in a message: its name, or its schedule for an unnamed one. */
function label(row: TriggerRow): string {
  return row.name.trim() || row.schedule.trim() || 'unnamed trigger';
}

function formatPayload(payload: unknown): string {
  if (payload == null) return '';
  if (typeof payload === 'string') return payload;
  return JSON.stringify(payload, null, 2);
}

