import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import { CronHelpComponent } from '@/editor/cron-help.component';
import { DEFAULT_SCHEDULE, describeSchedule } from '@/editor/cron-presets';
import { RouteTriggerComponent } from '@/editor/route-trigger.component';
import { TimezoneSelectComponent } from '@/editor/timezone-select.component';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';
import { ZardInputDirective } from '@shared/components/input';

/**
 * A trigger as the panel holds it on screen.
 *
 * `id` is empty until the row has been written, which is what tells a creation
 * from an update at save time; `key` identifies the row from the moment it is
 * added, so a never-saved trigger still has something stable to track.
 *
 * The payload stays the raw text that was typed: parsing it at save time is
 * what allows an invalid document to be reported instead of dropped.
 */
export interface TriggerRow {
  key: number;
  id: string;
  name: string;
  schedule: string;
  payload: string;
  active: boolean;
  maxQueue: number;
  /**
   * What this row is: a schedule, a run at startup, or a public route that
   * publishes the function. Held as the named discriminant the database stores;
   * the three-way choice on screen is a rendering of it.
   */
  kind: 'cron' | 'startup' | 'route';
  /** On a startup row, how long after boot it fires. 0 to 1439. */
  startupDelayMinutes: number;
  /**
   * The zone the schedule is read in. Always filled on screen — a row loaded
   * from an empty column reads 'UTC', a new one starts on the browser's zone.
   */
  timezone: string;
}

/**
 * 23:59, all the hours:minutes entry below can express — the bound is the shape
 * of the input. The server refuses anything past it.
 */
export const MAX_STARTUP_DELAY_MINUTES = 1439;

/** The three kinds, in the order the choice shows them. */
const KINDS: readonly { kind: TriggerRow['kind']; label: string }[] = [
  { kind: 'cron', label: 'Schedule' },
  { kind: 'startup', label: 'At startup' },
  { kind: 'route', label: 'Public route' },
];

/**
 * Presentational: it owns no state and writes nothing.
 *
 * Past the 300-line guideline, deliberately: the file renders the three kinds of
 * trigger in one card, and the overshoot is the startup branch plus the comments
 * carrying the switch constraints. The concerns that could be lifted out already
 * have been — the cron help, the timezone picker and the route branch are
 * components of their own, and the preset table is a plain module. The next cut,
 * if one is wanted, moves the startup branch beside them; splitting anything
 * else would separate a field from the row it edits.
 */
@Component({
  selector: 'app-trigger-card',
  standalone: true,
  imports: [
    CronHelpComponent,
    RouteTriggerComponent,
    TimezoneSelectComponent,
    ZardButtonComponent,
    ZardIconComponent,
    ZardInputDirective,
  ],
  template: `
      <!-- No box: the panel gives each trigger a block of colour. -->
      <div class="p-3">
        <!-- A block, not a flex row: it shrinks with the card on a phone, so the
             cron help diagram scrolls inside its own box instead of widening it. -->
        <div class="space-y-2">
          <!-- One line: the name — its placeholder stands for a label —, what
               the trigger is, whether it is active, and its deletion. -->
          <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
            <input
              z-input
              type="text"
              class="h-8 w-56 text-sm max-md:w-full"
              placeholder="Name this trigger"
              aria-label="Name"
              [zStatus]="invalid().has('name') ? 'error' : undefined"
              [attr.aria-invalid]="invalid().has('name') || null"
              [value]="row().name"
              [disabled]="demoMode()"
              (input)="rowChange.emit({ name: $any($event.target).value })"
            />

            <!-- What this trigger is. The route option says on its face why it is
                 off — no pages served, or another trigger already the route: a
                 title alone would not show on a touch screen. -->
            <div class="flex flex-wrap gap-x-4 gap-y-1" role="radiogroup" aria-label="Kind">
              @for (option of KINDS; track option.kind) {
                <label class="flex w-fit cursor-pointer items-center gap-1.5">
                  <input
                    type="radio"
                    [name]="'kind-' + row().key"
                    [checked]="row().kind === option.kind"
                    [disabled]="demoMode() || (option.kind === 'route' && routeOff())"
                    (change)="onKind(option.kind)"
                    class="h-4 w-4 accent-primary"
                  />
                  <span class="text-xs text-muted-foreground">
                    {{ option.label }}
                    @if (option.kind === 'route' && !pagesUrl()) {
                      (off: no public pages on this server)
                    } @else if (option.kind === 'route' && routeOff()) {
                      (another trigger is the route)
                    }
                  </span>
                </label>
              }
            </div>

            <label class="flex cursor-pointer items-center gap-1.5">
              <input
                type="checkbox"
                [checked]="row().active"
                [disabled]="demoMode()"
                (change)="rowChange.emit({ active: $any($event.target).checked })"
                class="h-4 w-4 accent-primary"
              />
              <span class="text-xs text-muted-foreground">Active</span>
            </label>
            <!-- Save and Cancel belong to this trigger and show only while it
                 differs from what is stored — added, or edited. -->
            <div class="ml-auto flex items-center gap-2">
              @if (dirty()) {
                <button
                  z-button
                  zType="default"
                  zSize="sm"
                  [disabled]="saving() || demoMode()"
                  (click)="save.emit()"
                >
                  {{ saving() ? 'Saving...' : 'Save' }}
                </button>
                <button
                  z-button
                  zType="outline"
                  zSize="sm"
                  [disabled]="saving()"
                  (click)="cancel.emit()"
                >
                  Cancel
                </button>
              }
              <!-- The hint goes on the wrapper: a disabled button gets no hover
                   event, so a title placed on it would never show. -->
              <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
                <button
                  z-button
                  zType="ghost"
                  zSize="icon"
                  class="h-7 w-7"
                  aria-label="Delete this trigger"
                  [disabled]="demoMode() || saving()"
                  (click)="removeRow.emit()"
                >
                  <z-icon zType="trash" class="h-3.5 w-3.5 text-destructive" />
                </button>
              </span>
            </div>
          </div>

          @if (error()) {
            <p class="text-xs text-destructive">{{ error() }}</p>
          }

          @if (row().kind === 'route') {
            <app-route-trigger
              [functionName]="functionName()"
              [pagesUrl]="pagesUrl()"
              [active]="row().active"
            />
          } @else if (row().kind === 'startup') {
            <!-- Delay -->
            <div>
              <label class="mb-1 block text-xs text-muted-foreground">Run this long after startup</label>
              <div class="flex items-center gap-1.5">
                <input
                  z-input
                  type="number"
                  min="0"
                  max="23"
                  step="1"
                  class="h-8 w-20 text-sm"
                  value="{{ delayHours() }}"
                  [disabled]="demoMode()"
                  (change)="onDelay('hours', $any($event.target))"
                />
                <span class="text-xs text-muted-foreground">h</span>
                <input
                  z-input
                  type="number"
                  min="0"
                  max="59"
                  step="1"
                  class="h-8 w-20 text-sm"
                  value="{{ delayMinutes() }}"
                  [disabled]="demoMode()"
                  (change)="onDelay('minutes', $any($event.target))"
                />
                <span class="text-xs text-muted-foreground">min</span>
              </div>
              <p class="mt-0.5 text-xs text-muted-foreground">
                Fires once, that long after the server comes up, and again at every
                restart. Changing it here does not fire it, and unticking it does not
                stop one already counting down: a restart settles both. 23h59 at most.
              </p>
            </div>
          } @else {
            <!-- Schedule -->
            <div>
              <label class="mb-1 block text-xs text-muted-foreground">Schedule (cron expression)</label>
              <input
                z-input
                type="text"
                class="h-8 font-mono text-sm"
                placeholder="*/5 * * * *"
                [zStatus]="invalid().has('schedule') ? 'error' : undefined"
                [attr.aria-invalid]="invalid().has('schedule') || null"
                [value]="row().schedule"
                [disabled]="demoMode()"
                (input)="rowChange.emit({ schedule: $any($event.target).value })"
              />
              <p class="mt-0.5 text-xs text-muted-foreground">
                {{ describe(row().schedule) }} — {{ row().timezone }}
              </p>
              <div class="mt-1.5">
                <app-cron-help (pick)="onPick($event)" />
              </div>
            </div>

            <!-- Which clock those five columns are read in -->
            <div>
              <label class="mb-1 block text-xs text-muted-foreground">Timezone</label>
              <app-timezone-select
                [value]="row().timezone"
                [disabled]="demoMode()"
                (valueChange)="rowChange.emit({ timezone: $event })"
              />
            </div>
          }

          <!-- A route hands the function the request: payload and queue are
               inert on it, and a field that does nothing is not shown. -->
          @if (row().kind !== 'route') {
          <!-- Payload -->
          <div>
            <label class="mb-1 block text-xs text-muted-foreground">Payload (JSON)</label>
            <textarea
              z-input
              rows="2"
              class="font-mono text-sm"
              placeholder="{}"
              [value]="row().payload"
              [disabled]="demoMode()"
              (input)="rowChange.emit({ payload: $any($event.target).value })"
            ></textarea>
          </div>

          <!-- Advanced (collapsed by default) -->
          <details>
            <summary
              class="cursor-pointer select-none text-xs text-muted-foreground hover:text-foreground"
            >
              Advanced
            </summary>
            <div class="mt-2">
              <label class="mb-1 block text-xs text-muted-foreground">Max queue</label>
              <input
                z-input
                type="number"
                min="0"
                step="1"
                class="h-8 w-28 text-sm"
                value="{{ row().maxQueue }}"
                [disabled]="demoMode()"
                (change)="onMaxQueue($any($event.target))"
              />
              <p class="mt-0.5 text-xs text-muted-foreground">
                Maximum simultaneous executions (waiting + running) for this trigger. Extra
                triggers are skipped with a warning in the server log. 0 means no limit.
              </p>
            </div>
          </details>
          }
        </div>
      </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TriggerCardComponent {
  readonly row = input.required<TriggerRow>();
  /** The saved name of the function, which a route publishes under. */
  readonly functionName = input.required<string>();
  /** The origin of the public pages, or '' when the server serves none. */
  readonly pagesUrl = input('');
  /** A showcase shows a trigger and closes every field and button that writes it. */
  readonly demoMode = input(false);
  /**
   * Another row of the panel is the route, saved or not. A function has one
   * route at most — the server refuses a second — so the option closes here
   * rather than letting Save answer 400.
   */
  readonly routeTaken = input(false);
  /** Added or edited, and not saved: Save and Cancel show. */
  readonly dirty = input(false);
  /** Its write is out. */
  readonly saving = input(false);
  /** Why its last write was refused, or what it still needs before one. */
  readonly error = input('');
  /**
   * The required fields a Save found empty, outlined in red — through the
   * input's own error status: a border class set beside it loses to the
   * border-input the directive already carries.
   */
  readonly invalid = input<ReadonlySet<string>>(new Set());

  /** The fields the user just touched; the panel owns the list. */
  readonly rowChange = output<Partial<TriggerRow>>();
  readonly removeRow = output<void>();
  readonly save = output<void>();
  readonly cancel = output<void>();

  protected readonly describe = describeSchedule;
  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;
  protected readonly KINDS = KINDS;
  /** The route option is closed: no page served, or another trigger already is the route. */
  protected readonly routeOff = computed(
    () => !this.pagesUrl() || (this.routeTaken() && this.row().kind !== 'route'),
  );
  protected readonly delayHours = computed(() =>
    Math.floor(this.row().startupDelayMinutes / 60),
  );
  protected readonly delayMinutes = computed(() => this.row().startupDelayMinutes % 60);

  /**
   * Emptying the schedule belongs to the switch, not to the save. A row whose
   * expression was typed before the switch would otherwise travel as a startup
   * trigger or a route carrying one, which the server refuses — and the user
   * would read a 400 about a field no longer on screen. Back to a schedule, the
   * row gets the default expression rather than an empty one, which the server
   * refuses as well.
   *
   * The timezone, the payload and the queue are deliberately left alone: they
   * are ignored where they do not apply, not refused, so nothing has to be
   * emptied for the save to go through.
   */
  protected onKind(kind: TriggerRow['kind']): void {
    if (this.demoMode() || kind === this.row().kind) return;
    this.rowChange.emit(
      kind === 'cron' ? { kind, schedule: DEFAULT_SCHEDULE } : { kind, schedule: '' },
    );
  }

  /**
   * Two fields rather than an `<input type="time">`: that widget draws a clock
   * and follows the browser locale, so it asks "at what time" when the question
   * is "how long after". The pair converts to the minutes the row holds, which
   * is what the column stores and what the bound is expressed in.
   */
  protected onDelay(field: 'hours' | 'minutes', input: HTMLInputElement): void {
    const parsed = Number.parseInt(input.value, 10);
    const value = Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
    const hours = field === 'hours' ? value : this.delayHours();
    const minutes = field === 'minutes' ? value : this.delayMinutes();
    const total = Math.min(hours * 60 + minutes, MAX_STARTUP_DELAY_MINUTES);

    // Re-sync the field when the typed text was normalized: rebinding alone
    // would not repaint it if the stored value did not change (0 -> "-5" -> 0).
    const shown = field === 'hours' ? Math.floor(total / 60) : total % 60;
    if (input.value !== String(shown)) {
      input.value = String(shown);
    }
    this.rowChange.emit({ startupDelayMinutes: total });
  }

  /** The preset list is a shortcut into the schedule field, so it closes with it. */
  protected onPick(schedule: string): void {
    if (this.demoMode()) return;
    this.rowChange.emit({ schedule });
  }

  protected onMaxQueue(input: HTMLInputElement): void {
    // The DOM yields a string; maxQueue is a PocketBase NumberField. Empty,
    // invalid and negative inputs all collapse to 0, which means "no limit"
    // server-side.
    const parsed = Number.parseInt(input.value, 10);
    const value = Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
    // Re-sync the field when the typed text was normalized: rebinding alone
    // would not repaint it if the stored value did not change (0 -> "-5" -> 0).
    if (input.value !== String(value)) {
      input.value = String(value);
    }
    this.rowChange.emit({ maxQueue: value });
  }
}
