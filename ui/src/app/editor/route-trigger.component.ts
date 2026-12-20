import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

import { PAGES_OFF_HINT } from '@/instance/instance.service';

/**
 * Where /f/ serves a function: the saved name, encoded as one path segment, and
 * a trailing slash. The one spelling of a public address — the Triggers tab and
 * the invocation banner both read it, so they cannot drift apart.
 *
 * With the slash the address is right whether a site or the function answers:
 * the server serves public/index.html there, and runs the function when there
 * is none. The relative links of a site only resolve under it.
 */
export function publicPageUrl(pagesUrl: string, name: string): string {
  return `${pagesUrl}/f/${encodeURIComponent(name)}/`;
}

/**
 * The route branch of a trigger card: where the function is published, and what
 * that means.
 *
 * Presentational: it owns no state and writes nothing. A route carries no field
 * of its own — no schedule, no payload, no delay — so all there is to show is
 * the address it opens and the warning that goes with it.
 *
 * The address is built on the name the function is saved under, not on what is
 * being typed in the name field: /f/ resolves what the database holds. The id
 * would survive a rename, the name reads better in a link; both are served.
 *
 * `pagesUrl` empty means the server serves no page at all — an unset or
 * refused FAASBOX_PAGES_URL. A route already stored is then shown as what it
 * is: kept, and not served (PAGES_OFF_HINT). A showcase serves its pages, so
 * its routes show their address like anywhere else.
 */
@Component({
  selector: 'app-route-trigger',
  standalone: true,
  template: `
    @if (pagesUrl()) {
      <div>
        <label class="mb-1 block text-xs text-muted-foreground">Public URL</label>
        <a
          [href]="url()"
          target="_blank"
          rel="noopener noreferrer"
          class="break-all font-mono text-sm underline underline-offset-2 hover:text-primary"
          >{{ url() }}</a
        >
        @if (!active()) {
          <p class="mt-0.5 text-xs text-muted-foreground">
            Inactive: this address answers 404 until the trigger is switched on and saved.
          </p>
        }
      </div>
      <p
        class="rounded-md border border-yellow-500/30 bg-yellow-500/10 px-2 py-1.5 text-xs text-yellow-600 dark:text-yellow-500"
      >
        Anyone who has this address can run this function — no API key, no session — and read every
        file of its public/ folder. When public/index.html exists, visits (GET) get that page and
        the script only answers POST, PUT, PATCH and DELETE. The stdout of the script must be a
        response envelope (status, headers, body), and whatever it echoes from the request has to be
        escaped.
      </p>
    } @else {
      <p
        class="rounded-md border border-yellow-500/30 bg-yellow-500/10 px-2 py-1.5 text-xs text-yellow-600 dark:text-yellow-500"
      >
        {{ PAGES_OFF_HINT }}
      </p>
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RouteTriggerComponent {
  protected readonly PAGES_OFF_HINT = PAGES_OFF_HINT;

  /** The saved name of the function the route publishes. */
  readonly functionName = input.required<string>();
  /** The origin of the public pages, or '' when the server serves none. */
  readonly pagesUrl = input.required<string>();
  readonly active = input.required<boolean>();

  protected readonly url = computed(() => publicPageUrl(this.pagesUrl(), this.functionName()));
}
