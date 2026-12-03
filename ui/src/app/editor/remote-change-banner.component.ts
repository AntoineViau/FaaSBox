import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import type { ConflictPart } from '@/editor/remote-change';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * Says that the open function was written elsewhere over input not yet saved
 * here, and offers the two ways out. Presentational: the editor decides when it
 * shows and what each button does.
 *
 * It is a banner and not a dialog on purpose. Nothing is lost while it stands —
 * what was typed is kept — so there is no question to force before the user
 * may go on; and a modal popping up while an agent writes would interrupt
 * exactly the person watching it work.
 */
@Component({
  selector: 'app-remote-change-banner',
  standalone: true,
  imports: [ZardButtonComponent, ZardIconComponent],
  template: `
    <div
      role="status"
      class="flex items-center gap-2 border-b border-yellow-500/30 bg-yellow-500/10 px-4 py-2 text-xs text-yellow-600 dark:text-yellow-500 max-md:flex-wrap"
    >
      <z-icon zType="triangle-alert" class="h-4 w-4 shrink-0" />
      <span class="flex-1">
        This function was changed elsewhere: {{ partList() }}. Your unsaved changes are kept.
      </span>
      <button z-button zType="default" zSize="sm" (click)="reload.emit()">
        <z-icon zType="refresh-cw" class="mr-1.5 h-4 w-4" />
        Reload
      </button>
      <button z-button zType="outline" zSize="sm" (click)="keep.emit()">Keep mine</button>
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RemoteChangeBannerComponent {
  readonly parts = input.required<ConflictPart[]>();
  /** Discard what was typed and show what the server holds. */
  readonly reload = output<void>();
  /** Keep what was typed; the next Save writes it over the remote change. */
  readonly keep = output<void>();

  protected readonly partList = computed(() => this.parts().join(', '));
}
