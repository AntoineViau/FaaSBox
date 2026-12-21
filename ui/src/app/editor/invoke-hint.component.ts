import {
  ChangeDetectionStrategy,
  Component,
  computed,
  HostListener,
  input,
  signal,
  viewChild,
} from '@angular/core';
import { RouterLink } from '@angular/router';

import { PageAccountsComponent } from '@/editor/page-accounts.component';

import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * How to call the open function from outside the editor.
 *
 * The dialog carries the command **and** what the function makes of it: a curl
 * line alone shows what is sent and leaves the reader to guess what arrives,
 * which is exactly the step the envelope changed.
 *
 * The route was only written in docs/, so learning to invoke what one had just
 * written meant leaving the product. The banner names the route in place, and
 * the dialog carries the whole call, ready to paste.
 *
 * That first line only shows while the saved script is active: with the script
 * disabled, /invoke answers 404 and the example would be a command that cannot
 * work. A sentence takes its place when no public address answers either, so
 * that the banner is never empty.
 *
 * A public function gets its address on the pages host, as a link, with a
 * button that copies it, and under it the methods that address answers to and
 * the fact that it takes no API key. It has no curl example — a page is
 * visited, not called with a key — and it only names what answers right now: no
 * route active, or no page served, and neither line is there.
 *
 * Under it, who may open that page: the accounts that protect it
 * (page-accounts.component.ts, autonomous, writing at once). They sit here and
 * not among the triggers because they belong to the page, and the page is what
 * this banner names. They show where a route is active, or where accounts
 * already exist — pages served or not, since the accounts are kept either way.
 *
 * The dialog is written here rather than in shared/: there is no shared dialog
 * component to reuse — the editor still falls back on the native confirm() —
 * and vendoring one for a single caller would be the larger commitment.
 */
@Component({
  selector: 'app-invoke-hint',
  standalone: true,
  imports: [PageAccountsComponent, RouterLink, ZardButtonComponent, ZardIconComponent],
  template: `
    <div class="flex flex-col gap-0.5 border-b border-border px-4 py-1.5 text-xs">
      @if (runsScript()) {
        <div class="flex items-center gap-3">
          <code class="font-mono text-muted-foreground">POST /invoke/{{ name() }}</code>
          <button
            type="button"
            class="text-muted-foreground underline underline-offset-2 hover:text-foreground"
            (click)="open()"
          >
            Example with curl
          </button>
        </div>
      } @else if (!publicUrl()) {
        <p class="text-muted-foreground">
          The script is disabled and there is no public page: nothing answers for this function yet.
        </p>
      }
      @if (publicUrl()) {
        <div class="flex items-center gap-1">
          <span class="shrink-0 text-muted-foreground">Public page: </span>
          <a
            [href]="publicUrl()"
            target="_blank"
            rel="noopener noreferrer"
            class="break-all font-mono underline underline-offset-2 hover:text-primary"
            >{{ publicUrl() }}</a
          >
          <button
            z-button
            zType="ghost"
            zSize="icon-xs"
            [title]="copiedUrl() === publicUrl() ? 'Copied' : 'Copy link'"
            [attr.aria-label]="copiedUrl() === publicUrl() ? 'Copied' : 'Copy link'"
            (click)="copyPublicUrl()"
          >
            <z-icon
              [zType]="copiedUrl() === publicUrl() ? 'check' : 'copy'"
              class="h-3 w-3 text-muted-foreground"
            />
          </button>
        </div>
        <p class="text-muted-foreground">
          Answers {{ publicMethods() }}, without an API key.
        </p>
      }
      <app-page-accounts
        [functionId]="functionId()"
        [hasRoute]="hasRoute()"
        [demoMode]="demoMode()"
      />
    </div>

    @if (dialogOpen()) {
      <div
        class="fixed inset-0 z-50 flex justify-center overflow-y-auto bg-black/50 p-4"
        role="dialog"
        aria-modal="true"
        aria-labelledby="invoke-hint-title"
      >
        <!-- Centred by its auto margins, so that taller than the screen it
             starts at the top and the overlay scrolls. -->
        <div
          class="my-auto w-full max-w-2xl rounded-lg border border-border bg-background p-4 shadow-lg"
        >
          <div class="flex items-start justify-between gap-4">
            <h2 id="invoke-hint-title" class="text-sm font-semibold">Invoke {{ name() }}</h2>
            <button z-button zType="ghost" zSize="icon" class="h-7 w-7" (click)="close()">
              <z-icon zType="x" class="h-4 w-4" />
            </button>
          </div>
          <pre
            class="mt-3 overflow-x-auto rounded-md border border-border bg-muted/50 p-3 font-mono text-xs"
            >{{ curlExample() }}</pre
          >
          <p class="mt-3 text-xs text-muted-foreground">
            The function receives this call as an envelope on stdin:
            <code class="font-mono">req.body</code> carries the payload as a string, and
            <code class="font-mono">req.headers</code> the headers, lowercased —
            <code class="font-mono">X-API-Key</code> excepted, since what authenticates the caller
            is never forwarded.
          </p>
          <p class="mt-3 text-xs text-muted-foreground">
            <code class="font-mono">fbx_your_key_here</code> is a placeholder: the value of a key is
            only ever shown once, when it is created. Create one on the
            <a routerLink="/keys" class="underline underline-offset-2 hover:text-foreground">API keys</a>
            page.
          </p>
          <div class="mt-4 flex justify-end">
            <button z-button zType="secondary" zSize="sm" (click)="close()">Close</button>
          </div>
        </div>
      </div>
    }
  `,
  styles: `
    :host {
      display: block;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class InvokeHintComponent {
  /** The saved name of the open function — the one /invoke answers to today. */
  readonly name = input.required<string>();
  /** The saved function runs its script: it is not disabled. */
  readonly runsScript = input.required<boolean>();
  /** The public address of the function, or '' when nothing serves it. */
  readonly publicUrl = input('');
  /** What the accounts of the page are keyed on. */
  readonly functionId = input.required<string>();
  /** An active route publishes the function, served or not: its accounts show. */
  readonly hasRoute = input(false);
  /**
   * A showcase lists the accounts and closes every gesture that writes one. Its
   * public address refuses writes too, which publicMethods says.
   */
  readonly demoMode = input(false);

  private readonly pageAccounts = viewChild(PageAccountsComponent);

  protected readonly dialogOpen = signal(false);

  /**
   * The address copied last. Compared with the one on screen rather than held
   * as a flag, so that opening another function drops the check mark by itself.
   */
  protected readonly copiedUrl = signal('');

  /**
   * The origin is read from the browser, not hardcoded: the example has to work
   * as it stands on the instance it is shown from, not on a development host.
   */
  protected readonly curlExample = computed(
    () =>
      `curl -X POST ${window.location.origin}/invoke/${this.name()} \\
  -H "X-API-Key: fbx_your_key_here" \\
  -H "Content-Type: application/json" \\
  -d '{"hello":"world"}'`,
  );

  /**
   * What the public address answers to. With the script disabled there are only
   * files to read; a showcase refuses every write, whatever the function.
   */
  protected readonly publicMethods = computed(() =>
    this.runsScript() && !this.demoMode()
      ? 'GET, HEAD, POST, PUT, PATCH and DELETE'
      : 'GET and HEAD',
  );

  /** Public because the editor reloads the open function, and the accounts with it. */
  reload(): void {
    this.pageAccounts()?.reload();
  }

  protected async copyPublicUrl(): Promise<void> {
    const url = this.publicUrl();
    try {
      await navigator.clipboard.writeText(url);
      this.copiedUrl.set(url);
    } catch {
      // Refused permission, or an insecure origin. The address is on screen and
      // selectable either way, so there is nothing to report and nothing to fix.
      this.copiedUrl.set('');
    }
  }

  protected open(): void {
    this.dialogOpen.set(true);
  }

  protected close(): void {
    this.dialogOpen.set(false);
  }

  // On the document rather than the host: the dialog is a modal overlay, and
  // Escape has to reach it wherever the focus sits.
  @HostListener('document:keydown.escape')
  protected onEscape(): void {
    this.close();
  }
}
