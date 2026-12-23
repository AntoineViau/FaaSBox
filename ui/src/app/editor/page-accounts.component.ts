import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  signal,
} from '@angular/core';
import { firstValueFrom, type Observable } from 'rxjs';

import { DialogService } from '@/dialog/dialog.service';
import { formatDate } from '@/editor/files-format';
import { refusalMessage, SAVE_FAILED } from '@/editor/page-accounts-format';
import { PageAccountsService } from '@/editor/page-accounts.service';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import type { PageAccount } from '@/models/page-account.model';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardInputDirective } from '@shared/components/input';

/**
 * Who may open the public page of a function: its accounts, in the invoke banner
 * under the page's address. With one, `/f/` asks every visitor to sign in.
 * Autonomous, like the Files tab; every gesture writes at once; a password goes
 * out once and is never shown again — the server keeps a hash, nothing else.
 */
@Component({
  selector: 'app-page-accounts',
  standalone: true,
  imports: [ZardButtonComponent, ZardInputDirective],
  template: `
    @if (visible()) {
      <section class="mt-1 text-xs">
        <!-- The status always; the management on demand, so the banner stays short. -->
        <p class="flex flex-wrap items-center gap-x-3">
          <span>
            <span class="text-muted-foreground">Page access</span>
            @if (loaded()) {
              — {{ status() }}
            }
          </span>
          <button
            type="button"
            class="text-muted-foreground underline underline-offset-2 hover:text-foreground"
            [attr.aria-expanded]="expanded()"
            (click)="expanded.set(!expanded())"
          >
            {{ toggleLabel() }}
          </button>
        </p>

        @if (error()) {
          <p class="mt-1 text-destructive">{{ error() }}</p>
        }

        @if (expanded()) {
          <!-- Its own colour; half the banner from md, or a name drifts from its buttons. -->
          <div class="mt-1 rounded-md bg-muted p-2 md:w-1/2">
            <p class="text-muted-foreground">
              Visitors sign in through their browser's prompt. Changes are saved at once.
            </p>
            <ul class="mt-1">
              @for (account of accounts(); track account.username) {
                <li class="flex flex-wrap items-center gap-2 border-b border-border py-1">
                  <span class="flex-1 truncate font-mono">{{ account.username }}</span>
                  <span class="text-muted-foreground">{{ formatDate(account.updated) }}</span>
                  @if (editing() === account.username) {
                    <input
                      z-input
                      type="password"
                      autocomplete="new-password"
                      placeholder="New password"
                      class="h-7 w-40 text-xs"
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
                    <button z-button zType="ghost" zSize="sm" (click)="stopEditing()">
                      Cancel
                    </button>
                  } @else {
                    <!-- A disabled button gets no hover: the hint goes on the wrapper. -->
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
              <!-- autocomplete: never the editor's own sign-in, i.e. the superuser's password. -->
              <input
                z-input
                type="text"
                autocomplete="off"
                placeholder="Username"
                class="h-7 w-40 text-xs"
                [value]="newUsername()"
                [disabled]="demoMode()"
                (input)="newUsername.set($any($event.target).value)"
              />
              <input
                z-input
                type="password"
                autocomplete="new-password"
                placeholder="Password"
                class="h-7 w-40 text-xs"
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
          </div>
        }
      </section>
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PageAccountsComponent {
  private readonly service = inject(PageAccountsService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly dialog = inject(DialogService);

  readonly functionId = input.required<string>();
  /** An active route publishes the function: its page is, or will be, public. */
  readonly hasRoute = input(false);
  /** A showcase: writes are refused, and must not even be sent. */
  readonly demoMode = input(false);

  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;
  protected readonly formatDate = formatDate;

  protected readonly accounts = signal<PageAccount[]>([]);
  /** The list and the forms, shown on demand under the status line. */
  protected readonly expanded = signal(false);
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

  protected readonly toggleLabel = computed(() => {
    if (this.expanded()) return 'Hide accounts';
    // Before the list is read, the page is not known to be open.
    if (!this.loaded() || this.accounts().length) return 'Manage accounts';
    return 'Protect with accounts (Basic Auth)';
  });

  protected readonly status = computed(() => {
    const count = this.accounts().length;
    if (count === 0) return 'open to anyone who has the address.';
    return `protected: ${count} ${count === 1 ? 'account' : 'accounts'}.`;
  });

  constructor() {
    // Keyed on the id: a rename moves no account, and must not drop what is typed.
    effect(() => {
      const id = this.functionId();
      this.accounts.set([]);
      this.loaded.set(false);
      this.expanded.set(false);
      this.error.set('');
      this.newUsername.set('');
      this.newPassword.set('');
      this.stopEditing();
      void this.load(id);
    });
  }

  /** Public because the invoke banner relays the editor's reload of the open function. */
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
    // Out of the field once sent, whatever the answer: never shown back.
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
    // Read before the question, and the answer only holds for it: the section
    // stays when another function opens meanwhile, and a yes would delete the
    // account of the same name over there.
    const functionId = this.functionId();
    const confirmed = await this.dialog.confirm({
      owner: this.destroyRef,
      title: `Delete "${username}"?`,
      message:
        this.accounts().length === 1
          ? 'It is the last account: the page becomes open to anyone who has its address.'
          : 'They will no longer be able to open the page.',
      confirmLabel: 'Delete',
      destructive: true,
    });
    if (!confirmed || this.functionId() !== functionId) return;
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

  /** One write, then the list read again; true if it went through. Function captured once. */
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
        // Read again: a refusal may be a stale list, an account deleted elsewhere.
        await this.load(functionId);
        this.error.set(refusalMessage(e, fallback));
      }
      return false;
    } finally {
      this.busy.set(false);
    }
  }
}
