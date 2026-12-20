import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import { managedFileHint } from '@/editor/files-format';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * The reading half of the Files tab: the file open beside the listing, what can
 * be done with it, and why it cannot be deleted from here when it is the script.
 *
 * Presentational: the tab reads, downloads and deletes; this shows the outcome
 * and reports the clicks. Delete is disabled through zDisabled, never
 * [disabled], for the reason files-toolbar.component.ts gives.
 */
@Component({
  selector: 'app-file-pane',
  standalone: true,
  imports: [ZardButtonComponent, ZardIconComponent],
  template: `
    @if (!path()) {
      <p class="p-3 text-xs text-muted-foreground">Select a file to read it.</p>
    } @else {
      <div class="flex items-center gap-2 border-b border-border px-3 py-1.5">
        <span class="flex-1 truncate font-mono text-xs">{{ path() }}</span>
        <button z-button zType="outline" zSize="sm" (click)="download.emit()">Download</button>
        @if (writable()) {
          <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
            <button
              z-button
              zType="outline"
              zSize="sm"
              [zDisabled]="demoMode() || deleting()"
              (click)="remove.emit()"
            >
              Delete
            </button>
          </span>
        }
      </div>
      @if (hint()) {
        <p class="border-b border-border px-3 py-1.5 text-xs text-muted-foreground">{{ hint() }}</p>
      }
      @if (loading()) {
        <div class="flex items-center justify-center py-4">
          <z-icon zType="loader-circle" class="h-4 w-4 animate-spin text-muted-foreground" />
        </div>
      } @else if (notice()) {
        <p class="p-3 text-xs text-muted-foreground">{{ notice() }}</p>
      } @else {
        <pre class="min-h-0 flex-1 overflow-auto p-3 font-mono text-xs">{{ content() }}</pre>
      }
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class FilePaneComponent {
  /** The open file, from the function root. Empty when none is. */
  readonly path = input.required<string>();
  readonly content = input.required<string>();
  /** Why the file is not on screen, or why it could not be deleted. */
  readonly notice = input.required<string>();
  readonly loading = input.required<boolean>();
  /** The server lets this file be deleted. */
  readonly writable = input.required<boolean>();
  readonly deleting = input.required<boolean>();
  /** A showcase: writes are refused, and must not even be sent. */
  readonly demoMode = input(false);

  readonly download = output<void>();
  readonly remove = output<void>();

  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;
  protected readonly hint = computed(() => managedFileHint(this.path()));
}
