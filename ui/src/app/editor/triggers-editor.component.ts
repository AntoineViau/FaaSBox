import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  output,
  signal,
} from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { DialogService } from '@/dialog/dialog.service';
import type { FaasboxTrigger } from '@/models/faasbox-trigger.model';
import { TriggersService } from '@/editor/triggers.service';
import { DEFAULT_SCHEDULE } from '@/editor/cron-presets';
import { TriggerCardComponent, type TriggerRow } from '@/editor/trigger-card.component';
import { BROWSER_TIMEZONE } from '@/editor/timezone-select.component';
import { errorText } from '@/editor/error-text';
import {
  missingFields,
  missingMessage,
  triggerWriteError,
  type TriggerField,
} from '@/editor/trigger-validation';
import type { SyncOutcome } from '@/editor/remote-change';
import {
  byNameDescending,
  formatPayload,
  label,
  sameRow,
  sameTriggers,
} from '@/editor/trigger-rows';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import { ZardAlertComponent } from '@shared/components/alert';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * The Triggers panel.
 *
 * **Each trigger is saved on its own.** Nothing is written as it is typed: an
 * added or edited trigger shows Save and Cancel on its own card, and only that
 * click writes it — immediate writes left a refused schedule displayed as if it
 * had been accepted. One Save for the whole panel sat below the list, and went
 * out of sight as soon as the triggers outgrew the height of the screen.
 * Deleting is immediate too, once confirmed: there is no panel Save left to
 * stage it for.
 *
 * Past the 300-line guideline, deliberately: the overshoot is the comments
 * carrying the save/switch/sync constraints, and the per-row write state each
 * card reads. What reads a row and nothing else is already out, in
 * trigger-rows.ts; the required fields and refusals in trigger-validation.ts.
 * The next cut, if one is wanted, moves the remote sync into a service.
 */
@Component({
  selector: 'app-triggers-editor',
  standalone: true,
  imports: [TriggerCardComponent, ZardAlertComponent, ZardButtonComponent, ZardIconComponent],
  template: `
    <!-- Little room on top: the first trigger starts right under the tab bar. -->
    <div class="flex h-full flex-col overflow-y-auto px-4 pt-2 pb-4">
      @if (errorMessage()) {
        <z-alert class="mb-4" zType="destructive" zTitle="Error" [zDescription]="errorMessage()" />
      }

      @if (isLoading()) {
        <p class="text-sm text-muted-foreground">Loading triggers...</p>
      } @else {
        <!-- On top, where it stays in sight however long the list grows; a new
             trigger appears right under it. The hint goes on the wrapper: a
             disabled button gets no hover event. -->
        <div class="mb-3">
          <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
            <button z-button zType="outline" zSize="sm" [zDisabled]="demoMode()" (click)="add()">
              <z-icon zType="plus" class="mr-1.5 h-4 w-4" />
              Add trigger
            </button>
          </span>
        </div>

        <!-- Not under a failed load: the alert above already says the list is unknown. -->
        @if (rows().length === 0 && !errorMessage()) {
          <p class="text-sm text-muted-foreground">No triggers configured for this function.</p>
        }

        <!-- One block of colour per trigger, with room between two, rather than
             a box around each or a rule between them. -->
        <div class="space-y-3">
          @for (row of rows(); track row.key) {
            <app-trigger-card
              class="block rounded-md bg-muted"
              [row]="row"
              [functionName]="functionName()"
              [pagesUrl]="pagesUrl()"
              [demoMode]="demoMode()"
              [routeTaken]="routeTaken(row.key)"
              [dirty]="rowDirty(row)"
              [saving]="savingKeys().has(row.key)"
              [error]="rowErrors().get(row.key) ?? ''"
              [invalid]="invalidFields().get(row.key) ?? NONE"
              (rowChange)="patch(row.key, $event)"
              (save)="saveRow(row.key)"
              (cancel)="cancel(row.key)"
              (removeRow)="remove(row.key)"
            />
          }
        </div>
      }
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TriggersEditorComponent {
  private readonly triggersService = inject(TriggersService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly dialog = inject(DialogService);

  /** What a trigger points at, and what the panel loads and writes on. */
  readonly functionId = input.required<string>();
  /** The name a route publishes under; never written as a reference. */
  readonly functionName = input.required<string>();
  /** The origin of the public pages, or '' when the server serves none. */
  readonly pagesUrl = input('');
  /** A showcase shows the triggers and closes everything that would write one. */
  readonly demoMode = input(false);
  readonly triggerCountChange = output<void>();

  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;

  protected readonly rows = signal<TriggerRow[]>([]);
  protected readonly isLoading = signal(false);
  /** The panel-wide failure: the list could not be read. A row's own is in rowErrors. */
  protected readonly errorMessage = signal('');
  /** The rows being written, by on-screen key. */
  protected readonly savingKeys = signal<ReadonlySet<number>>(new Set());
  /** Why a row's last write was refused, by on-screen key, shown on its card. */
  protected readonly rowErrors = signal<ReadonlyMap<number, string>>(new Map());
  /** The required fields a Save found empty, by on-screen key: the card marks them. */
  protected readonly invalidFields = signal<ReadonlyMap<number, ReadonlySet<TriggerField>>>(
    new Map(),
  );
  protected readonly NONE: ReadonlySet<TriggerField> = new Set();
  private readonly saving = computed(() => this.savingKeys().size > 0);

  /**
   * What the database is known to hold, keyed by record id. A row whose id is
   * not there is a creation; a row that differs from its entry is an edit —
   * which is what shows Save and Cancel on its card, and what Cancel goes back
   * to.
   */
  private readonly saved = signal<Map<string, TriggerRow>>(new Map());

  private nextKey = 0;

  /**
   * Public because the editor asks before switching function: a trigger added
   * or edited and not saved would be lost silently.
   */
  readonly isDirty = computed(() => this.rows().some((row) => this.rowDirty(row)));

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
  }

  /**
   * Re-reads the triggers after they were written elsewhere, and leaves alone
   * what was typed: the rows are replaced only over an untouched panel, and a
   * collision is reported rather than settled.
   *
   * Whatever the outcome, what was read becomes the reference each card compares
   * against: after a collision, a card whose stored version moved shows Save and
   * Cancel — Save writes what is on screen, Cancel takes what is stored. A
   * trigger added elsewhere shows at the next reload.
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
      this.rowErrors.set(new Map());
      this.invalidFields.set(new Map());
    } catch (e) {
      if (this.functionId() !== functionId) return;
      // The rows of the function before must not stay: a Save on one of them
      // would send its id under this function, and move the trigger over.
      this.rows.set([]);
      this.saved.set(new Map());
      this.errorMessage.set(`Failed to load the triggers: ${errorText(e)}`);
    } finally {
      this.isLoading.set(false);
    }
  }

  protected add(): void {
    if (this.demoMode()) return;
    // On screen only: nothing reaches the database until its Save. No name is
    // made up: the user names the trigger, and the server refuses a blank one.
    this.rows.update((list) => [
      {
        key: this.nextKey++,
        id: '',
        name: '',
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

  /**
   * Whether a row other than this one is the route, on screen or as stored: a
   * function has one at most, and the server refuses a second. Counting the
   * stored kind too keeps the option closed until the change that gives the
   * route up has been saved, rather than letting this card's Save answer 400.
   */
  protected routeTaken(key: number): boolean {
    const saved = this.saved();
    return this.rows().some(
      (row) => row.key !== key && (row.kind === 'route' || saved.get(row.id)?.kind === 'route'),
    );
  }

  /** A creation, or a row that differs from what is stored: it shows Save and Cancel. */
  protected rowDirty(row: TriggerRow): boolean {
    const stored = row.id ? this.saved().get(row.id) : undefined;
    return !stored || !sameRow(stored, row);
  }

  protected patch(key: number, changes: Partial<TriggerRow>): void {
    this.rows.update((list) => list.map((row) => (row.key === key ? { ...row, ...changes } : row)));
    // A field marked missing is unmarked as soon as it is filled, and the
    // message goes with the last of them.
    if (this.invalidFields().has(key)) {
      const row = this.rows().find((r) => r.key === key);
      this.flagMissing(key, row ? missingFields(row) : []);
    }
  }

  /** Back to what is stored; a trigger never saved leaves the screen. */
  protected cancel(key: number): void {
    const row = this.rows().find((r) => r.key === key);
    if (!row) return;
    const stored = row.id ? this.saved().get(row.id) : undefined;
    this.rows.update((list) =>
      stored
        ? list.map((r) => (r.key === key ? { ...stored, key } : r))
        : list.filter((r) => r.key !== key),
    );
    this.setRowError(key, '');
    this.flagMissing(key, []);
  }

  /**
   * Deletes a trigger. One never saved just leaves the screen; a stored one is
   * deleted at once, once confirmed — no Save stages it any more.
   */
  protected async remove(key: number): Promise<void> {
    if (this.demoMode()) return;
    const row = this.rows().find((r) => r.key === key);
    if (!row) return;
    if (!row.id) {
      this.cancel(key);
      return;
    }
    // Read before the question, and the answer only holds for it: the panel is
    // hidden, not destroyed, when another function opens meanwhile, and a yes
    // would delete, by its id, a trigger of the function left behind.
    const functionId = this.functionId();
    const confirmed = await this.dialog.confirm({
      owner: this.destroyRef,
      title: `Delete the trigger "${label(row)}"?`,
      message: 'This cannot be undone.',
      confirmLabel: 'Delete',
      destructive: true,
    });
    if (!confirmed || this.functionId() !== functionId) return;
    await this.write(key, async () => {
      await firstValueFrom(this.triggersService.delete(row.id));
      // By its id as well: a write made elsewhere during the question re-reads
      // the list, and the rows come back under new keys.
      this.rows.update((list) => list.filter((r) => r.key !== key && r.id !== row.id));
      this.saved.update((map) => {
        const next = new Map(map);
        next.delete(row.id);
        return next;
      });
    });
  }

  /** Writes one trigger, created or updated: the others are left as they are. */
  protected async saveRow(key: number): Promise<void> {
    if (this.demoMode()) return;
    const row = this.rows().find((r) => r.key === key);
    if (!row) return;
    // Captured now: the user may pick another function while the write is out.
    const functionId = this.functionId();

    // A required field left empty is said here, by name, rather than sent to
    // come back as a validation failure.
    const missing = missingFields(row);
    if (missing.length) {
      this.flagMissing(key, missing);
      return;
    }

    const text = row.payload.trim();
    let payload: unknown;
    try {
      payload = text ? JSON.parse(text) : {};
    } catch {
      this.setRowError(key, 'The payload is not valid JSON. Nothing was saved.');
      return;
    }
    const data: Partial<FaasboxTrigger> = {
      name: row.name,
      schedule: row.schedule,
      function: functionId,
      payload,
      active: row.active,
      maxQueue: row.maxQueue,
      kind: row.kind,
      startupDelayMinutes: row.startupDelayMinutes,
      timezone: row.timezone,
    };
    await this.write(key, async () => {
      const record = row.id
        ? await firstValueFrom(this.triggersService.update(row.id, data))
        : await firstValueFrom(this.triggersService.create(data));
      // Filed under the function it was written for, or not at all.
      if (this.functionId() !== functionId) return;
      // A creation becomes an update once its row carries the id the server
      // handed back. What was sent is what is now stored; anything typed during
      // the round trip stays on screen, as an edit.
      this.patch(key, { id: record.id });
      this.saved.update((map) => new Map(map).set(record.id, { ...row, id: record.id }));
    });
  }

  /**
   * Runs one write for a row: its busy state, its error on its card, and the
   * badges refreshed after it landed — never before, so the sidebar does not
   * announce what the database refused. The badges are recomputed for every
   * function, so they are refreshed whichever function the panel shows by then;
   * a refusal is only reported if it still shows the one it was made on.
   */
  private async write(key: number, run: () => Promise<void>): Promise<void> {
    const functionId = this.functionId();
    this.setRowError(key, '');
    this.savingKeys.update((keys) => new Set(keys).add(key));
    try {
      await run();
      this.triggerCountChange.emit();
    } catch (e) {
      if (this.functionId() === functionId) this.setRowError(key, triggerWriteError(e));
    } finally {
      this.savingKeys.update((keys) => {
        const next = new Set(keys);
        next.delete(key);
        return next;
      });
    }
  }

  /** Marks the missing fields of a row and says what they are; none clears both. */
  private flagMissing(key: number, missing: TriggerField[]): void {
    this.invalidFields.update((all) => {
      const next = new Map(all);
      if (missing.length) next.set(key, new Set(missing));
      else next.delete(key);
      return next;
    });
    this.setRowError(key, missingMessage(missing));
  }

  private setRowError(key: number, message: string): void {
    this.rowErrors.update((errors) => {
      const next = new Map(errors);
      if (message) next.set(key, message);
      else next.delete(key);
      return next;
    });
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
