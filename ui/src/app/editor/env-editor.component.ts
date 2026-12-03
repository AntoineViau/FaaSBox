import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  signal,
} from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { FunctionsService } from '@/editor/functions.service';
import { FunctionsStore } from '@/editor/functions.store';
import type { SyncOutcome } from '@/editor/remote-change';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';
import { ZardInputDirective } from '@shared/components/input';

type Pair = { key: string; value: string };

/** `KEY=value` is built by joining on the first `=`, so neither can appear in a key. */
const INVALID_KEY = /[\s=]/;

@Component({
  selector: 'app-env-editor',
  standalone: true,
  imports: [ZardButtonComponent, ZardIconComponent, ZardInputDirective],
  template: `
    <div class="p-4">
      <div class="mb-3 flex items-start gap-2">
        <p class="flex-1 text-xs text-muted-foreground">
          Secret environment variables, encrypted when saved. Saving replaces the whole set: a
          variable removed here is removed from the function.
        </p>
        <button z-button zType="outline" zSize="sm" (click)="revealed.set(!revealed())">
          <z-icon zType="eye" class="mr-1.5 h-4 w-4" />
          {{ revealed() ? 'Hide' : 'Reveal' }}
        </button>
      </div>

      @if (error()) {
        <p class="mb-3 text-xs text-destructive">{{ error() }}</p>
      }

      @for (pair of pairs(); track $index) {
        <div class="mb-2 flex items-center gap-2">
          <input
            z-input
            type="text"
            placeholder="KEY"
            class="h-8 flex-1 font-mono text-sm"
            [value]="pair.key"
            [disabled]="demoMode()"
            (input)="setKey($index, $any($event.target).value)"
          />
          <input
            z-input
            [type]="revealed() ? 'text' : 'password'"
            placeholder="value"
            class="h-8 flex-[2] font-mono text-sm"
            [value]="pair.value"
            [disabled]="demoMode()"
            (input)="setValue($index, $any($event.target).value)"
          />
          <!-- The hint goes on the wrapper: a disabled button gets no hover
               event, so a title placed on it would never show. -->
          <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
            <button
              z-button
              zType="ghost"
              zSize="icon"
              class="h-8 w-8"
              [disabled]="demoMode()"
              (click)="remove($index)"
            >
              <z-icon zType="trash" class="h-3.5 w-3.5 text-destructive" />
            </button>
          </span>
        </div>
      } @empty {
        <p class="mb-2 text-xs text-muted-foreground">No variable yet.</p>
      }

      <div class="mt-3 flex items-center gap-2">
        <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
          <button
            z-button
            zType="outline"
            zSize="sm"
            [disabled]="!loaded() || demoMode()"
            (click)="add()"
          >
            <z-icon zType="plus" class="mr-1.5 h-4 w-4" />
            Add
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
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EnvEditorComponent {
  private readonly functionsService = inject(FunctionsService);
  private readonly store = inject(FunctionsStore);

  readonly functionId = input.required<string>();
  /**
   * A showcase reveals the secrets — the tab is superuser-only either way — and
   * closes every field and button that would write them.
   */
  readonly demoMode = input(false);

  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;

  protected readonly pairs = signal<Pair[]>([]);
  protected readonly revealed = signal(false);
  protected readonly error = signal('');
  protected readonly saving = signal(false);

  private readonly savedSnapshot = signal('');
  /** False until the stored variables have been read once, successfully. */
  protected readonly loaded = signal(false);

  readonly isDirty = computed(
    () => this.loaded() && snapshot(this.pairs()) !== this.savedSnapshot(),
  );

  protected readonly canSave = computed(
    () => this.loaded() && this.isDirty() && !this.saving() && !this.demoMode(),
  );

  constructor() {
    // Keyed on the id: renaming the open function must not discard the pairs
    // being edited, and the route takes either spelling.
    effect(() => void this.load(this.functionId()));
  }

  /**
   * Public because the editor reloads the open function on demand, and the id
   * the effect above keys on does not change then. Masks the values again.
   */
  reload(): void {
    void this.load(this.functionId());
  }

  /**
   * Re-reads the variables after the function was written elsewhere, and
   * leaves alone what was typed: they are applied only over an untouched
   * panel, and a collision is reported rather than settled. The reveal state is
   * kept, unlike reload(): nobody asked to see the values masked again.
   *
   * Whatever the outcome, what was read becomes the reference isDirty compares
   * against — so a second signal carrying the same values says nothing new, and
   * a Save after a collision writes the screen over them knowingly.
   *
   * A panel that is saving is left out: its own save is about to settle what it
   * holds, and comparing in mid-flight would take that echo for someone else.
   * A read that fails says nothing either way.
   */
  async sync(): Promise<SyncOutcome> {
    const functionId = this.functionId();
    if (this.saving() || !this.loaded()) return 'unchanged';
    let env: Record<string, string>;
    try {
      env = await firstValueFrom(this.functionsService.getEnv(functionId));
    } catch {
      return 'unchanged';
    }
    if (this.functionId() !== functionId || this.saving() || !this.loaded()) return 'unchanged';

    const fresh = pairsOf(env);
    if (canonical(fresh) === canonical(this.savedPairs())) return 'unchanged';
    if (!this.isDirty()) {
      this.pairs.set(fresh);
      this.savedSnapshot.set(snapshot(fresh));
      return 'applied';
    }
    if (canonical(fresh) === canonical(this.pairs())) {
      this.savedSnapshot.set(snapshot(this.pairs()));
      return 'unchanged';
    }
    this.savedSnapshot.set(snapshot(fresh));
    return 'conflict';
  }

  /** What isDirty compares against, as pairs. */
  private savedPairs(): Pair[] {
    const saved = this.savedSnapshot();
    return saved ? (JSON.parse(saved) as Pair[]) : [];
  }

  private async load(functionId: string): Promise<void> {
    this.loaded.set(false);
    this.error.set('');
    this.revealed.set(false);
    try {
      const env = await firstValueFrom(this.functionsService.getEnv(functionId));
      // A slow answer must not land on the function the user switched to.
      if (this.functionId() !== functionId) return;
      const pairs = pairsOf(env);
      this.pairs.set(pairs);
      this.savedSnapshot.set(snapshot(pairs));
      this.loaded.set(true);
    } catch {
      if (this.functionId() !== functionId) return;
      this.pairs.set([]);
      // Saving stays disabled: replacing variables that could not be read would
      // drop the ones the user never saw.
      this.error.set('Could not read the current variables. They are left untouched.');
    }
  }

  protected add(): void {
    if (this.demoMode()) return;
    this.pairs.update((list) => [...list, { key: '', value: '' }]);
  }

  protected remove(index: number): void {
    if (this.demoMode()) return;
    this.pairs.update((list) => list.filter((_, i) => i !== index));
  }

  protected setKey(index: number, key: string): void {
    this.pairs.update((list) => list.map((p, i) => (i === index ? { ...p, key } : p)));
  }

  protected setValue(index: number, value: string): void {
    this.pairs.update((list) => list.map((p, i) => (i === index ? { ...p, value } : p)));
  }

  protected async save(): Promise<void> {
    if (this.demoMode()) return;
    const env: Record<string, string> = {};
    for (const pair of this.pairs()) {
      const key = pair.key.trim();
      // An untouched row added by mistake is dropped rather than refused.
      if (!key) continue;
      if (INVALID_KEY.test(key)) {
        this.error.set(`"${key}" is not a usable name: no spaces, no "=".`);
        return;
      }
      if (key in env) {
        this.error.set(`"${key}" appears twice. Keeping both would silently drop one.`);
        return;
      }
      env[key] = pair.value;
    }

    this.error.set('');
    this.saving.set(true);
    try {
      // An empty object is meaningful: the server reads it as "remove them all".
      await this.store.updateFunction(this.functionId(), { plainEnv: env });
      this.savedSnapshot.set(snapshot(this.pairs()));
    } catch (e) {
      this.error.set(`Failed to save: ${(e as Error).message}`);
    } finally {
      this.saving.set(false);
    }
  }
}

/** Order counts as content here: reordering rows reads as a change, which is harmless. */
function snapshot(pairs: Pair[]): string {
  return JSON.stringify(pairs);
}

function pairsOf(env: Record<string, string>): Pair[] {
  return Object.entries(env).map(([key, value]) => ({ key, value }));
}

/**
 * The set of variables as the server stores it once saved: keys trimmed, blank
 * rows dropped, order out of it. The server hands them back sorted whatever
 * order they were typed in, so comparing snapshots would take the echo of a
 * save for a change made elsewhere.
 */
function canonical(pairs: Pair[]): string {
  return JSON.stringify(
    pairs
      .map((p) => [p.key.trim(), p.value] as const)
      .filter(([key]) => key)
      .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
  );
}
