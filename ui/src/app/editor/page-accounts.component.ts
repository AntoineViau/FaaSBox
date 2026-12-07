import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  signal,
} from '@angular/core';
import { firstValueFrom, type Observable } from 'rxjs';

import { formatDate, readServerMessage } from '@/editor/files-format';
import { PageAccountsService } from '@/editor/page-accounts.service';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import type { PageAccount } from '@/models/page-account.model';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardInputDirective } from '@shared/components/input';

/**
 * Who may open the public page of a function: its accounts, under the trigger
 * cards. A function carrying at least one asks every visitor of `/f/` for a
 * username and a password; one carrying none serves its page to anyone.
 *
 * Autonomous, like the Files tab: it loads and writes through its own service,
 * and the Triggers panel only mounts it and says whether a route is on screen.
 * Every gesture writes at once — the accounts are not triggers, and the Save of
 * the panel above does not cover them. A password goes out once and is never
 * shown again: the server keeps a hash and gives nothing back.
 */
@Component({
  selector: 'app-page-accounts',
  standalone: true,
  imports: [ZardButtonComponent, ZardInputDirective],
  template: `
    @if (visible()) {
      <section class="mt-6 rounded-md border border-border p-4">
        <h3 class="text-sm font-semibold">Page access</h3>
        @if (loaded()) {
          <p class="mt-1 text-xs">{{ status() }}</p>
        }
        <p class="mt-1 text-xs text-muted-foreground">
          Visitors sign in through their browser's login prompt. Accounts are saved at once,
          separately from the triggers.
        </p>

        @if (error()) {
          <p class="mt-3 text-xs text-destructive">{{ error() }}</p>
        }

        <ul class="mt-3">
          @for (account of accounts(); track account.username) {
            <li class="flex flex-wrap items-center gap-2 border-b border-border py-1.5 text-xs">
              <span class="flex-1 truncate font-mono">{{ account.username }}</span>
              <span class="text-muted-foreground">{{ formatDate(account.updated) }}</span>
              @if (editing() === account.username) {
                <input
                  z-input
                  type="password"
                  autocomplete="new-password"
                  placeholder="New password"
                  class="h-8 w-40 text-sm"
                  [value]="editPassword()"
                  (input)="editPassword.set($any($event.target).value)"
                />
                <button
                  z-button
                  zType="default"
                  zSize="sm"
                  [disabled]="busy() || !editPassword()"
                  (click)="changePassword(account.username)"
                >
                  Save password
                </button>
                <button z-button zType="ghost" zSize="sm" (click)="stopEditing()">Cancel</button>
              } @else {
                <!-- The hint goes on the wrapper: a disabled button gets no
                     hover event, so a title placed on it would never show. -->
                <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
                  <button
                    z-button
                    zType="outline"
                    zSize="sm"
                    [disabled]="demoMode() || busy()"
                    (click)="startEditing(account.username)"
                  >
                    Change password
                  </button>
                </span>
                <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
                  <button
                    z-button
                    zType="outline"
                    zSize="sm"
                    [disabled]="demoMode() || busy()"
                    (click)="remove(account.username)"
                  >
                    Delete
                  </button>
                </span>
              }
            </li>
          }
        </ul>

        <div
          class="mt-3 flex flex-wrap items-center gap-2"
          [title]="demoMode() ? DEMO_MODE_HINT : ''"
        >
          <!-- autocomplete keeps the browser from filling in the editor's own
               sign-in, which would protect the page with the superuser's
               password. -->
          <input
            z-input
            type="text"
            autocomplete="off"
            placeholder="Username"
            class="h-8 w-40 text-sm"
            [value]="newUsername()"
            [disabled]="demoMode()"
            (input)="newUsername.set($any($event.target).value)"
          />
          <input
            z-input
            type="password"
            autocomplete="new-password"
            placeholder="Password"
            class="h-8 w-40 text-sm"
            [value]="newPassword()"
            [disabled]="demoMode()"
            (input)="newPassword.set($any($event.target).value)"
          />
          <button
            z-button
            zType="outline"
            zSize="sm"
            [disabled]="demoMode() || busy() || !newUsername() || !newPassword()"
            (click)="add()"
          >
            Add
          </button>
        </div>
      </section>
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PageAccountsComponent {
  private readonly service = inject(PageAccountsService);

  readonly functionId = input.required<string>();
  /** A route trigger is on screen, saved or not: the page is, or is about to be, public. */
  readonly hasRoute = input(false);
  /** A showcase: writes are refused, and must not even be sent. */
  readonly demoMode = input(false);

  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;
  protected readonly formatDate = formatDate;

  protected readonly accounts = signal<PageAccount[]>([]);
  /** False until the list of the open function has been read: before, its status is unknown. */
  protected readonly loaded = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly newUsername = signal('');
  protected readonly newPassword = signal('');
  /** The account whose password is being changed, or '' for none. */
  protected readonly editing = signal('');
  protected readonly editPassword = signal('');

  /** Shown where a page is or will be published, and wherever accounts already exist. */
  protected readonly visible = computed(() => this.hasRoute() || this.accounts().length > 0);

  protected readonly status = computed(() => {
    const count = this.accounts().length;
    if (count === 0) return 'Open to anyone who has the address.';
    return `Protected: ${count} ${count === 1 ? 'account' : 'accounts'}.`;
  });

  constructor() {
    // Keyed on the id: a rename moves no account, and must not drop what is typed.
    effect(() => {
      const id = this.functionId();
      this.accounts.set([]);
      this.loaded.set(false);
      this.error.set('');
      this.newUsername.set('');
      this.newPassword.set('');
      this.stopEditing();
      void this.load(id);
    });
  }

  /** Public because the Triggers panel relays the editor's reload of the open function. */
  reload(): void {
    void this.load(this.functionId());
  }

  protected startEditing(username: string): void {
    if (this.demoMode()) return;
    this.editPassword.set('');
    this.editing.set(username);
  }

  protected stopEditing(): void {
    this.editing.set('');
    this.editPassword.set('');
  }

  protected async add(): Promise<void> {
    const username = this.newUsername();
    const password = this.newPassword();
    if (this.demoMode() || !username || !password) return;
    // Out of the field as soon as it is sent, whatever the answer: a password
    // is typed once and never shown back.
    this.newPassword.set('');
    const saved = await this.write((id) => this.service.set(id, username, password), SAVE_FAILED);
    if (saved) this.newUsername.set('');
  }

  protected async changePassword(username: string): Promise<void> {
    const password = this.editPassword();
    if (this.demoMode() || !password) return;
    this.editPassword.set('');
    const saved = await this.write((id) => this.service.set(id, username, password), SAVE_FAILED);
    if (saved) this.stopEditing();
  }

  protected async remove(username: string): Promise<void> {
    if (this.demoMode()) return;
    const question =
      this.accounts().length === 1
        ? `Delete ${username}? It is the last account: the page becomes open to anyone who has its address.`
        : `Delete ${username}? They will no longer be able to open the page.`;
    if (!confirm(question)) return;
    await this.write(
      (id) => this.service.remove(id, username),
      'The account could not be deleted.',
    );
  }

  private async load(functionId: string): Promise<void> {
    try {
      const list = await firstValueFrom(this.service.list(functionId));
      // A slow answer must not land on the function the user switched to.
      if (this.functionId() !== functionId) return;
      this.accounts.set(list.accounts);
      this.loaded.set(true);
    } catch (e) {
      if (this.functionId() !== functionId) return;
      this.error.set(refusalMessage(e, 'Could not read the accounts of this page.'));
    }
  }

  /**
   * Sends one write, then reads the list the server sorts and dates; true when it
   * went through. The function is captured once, against a switch in flight.
   */
  private async write(
    send: (functionId: string) => Observable<unknown>,
    fallback: string,
  ): Promise<boolean> {
    const functionId = this.functionId();
    this.busy.set(true);
    this.error.set('');
    try {
      await firstValueFrom(send(functionId));
      await this.load(functionId);
      return true;
    } catch (e) {
      if (this.functionId() === functionId) {
        // Read again whatever the refusal: an account deleted elsewhere is
        // the list on screen being stale, and the next one shows it gone.
        await this.load(functionId);
        this.error.set(refusalMessage(e, fallback));
      }
      return false;
    } finally {
      this.busy.set(false);
    }
  }
}

const SAVE_FAILED = 'The account could not be saved.';

/**
 * Why the server refused, as a sentence. It answers with a short code; the rule
 * behind it is spelled out here, where the user reads it.
 */
function refusalMessage(e: unknown, fallback: string): string {
  switch (readServerMessage(e, '')) {
    case 'invalid username':
      return 'A username cannot be empty, contain ":" or a control character, or be longer than 255 bytes.';
    case 'invalid password':
      return 'A password cannot be empty or longer than 72 bytes.';
    case 'account not found':
      return 'This account no longer exists. The list below is the current one.';
  }
  return readServerMessage(e, fallback);
}
