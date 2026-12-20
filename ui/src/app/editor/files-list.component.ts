import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { entryCount, formatDate, formatSize, joinPath } from '@/editor/files-format';
import type { FunctionFileEntry } from '@/models/function-file.model';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * The listing half of the Files tab: one level of the function's folder, in the
 * order the server gave — directories first, then files, each group by name.
 *
 * Presentational: the tab reads the level; this shows it and reports the row
 * clicked.
 */
@Component({
  selector: 'app-files-list',
  standalone: true,
  imports: [ZardIconComponent],
  template: `
    @if (error()) {
      <p class="p-3 text-xs text-destructive">{{ error() }}</p>
    } @else if (loading()) {
      <div class="flex items-center justify-center py-4">
        <z-icon zType="loader-circle" class="h-4 w-4 animate-spin text-muted-foreground" />
      </div>
    } @else {
      @for (entry of entries(); track entry.name) {
        <button
          class="flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left text-xs transition-colors hover:bg-accent/30"
          [class.bg-accent]="!entry.dir && selected() === joinPath(path(), entry.name)"
          (click)="pick.emit(entry)"
        >
          <z-icon
            [zType]="entry.dir ? 'folder' : 'file'"
            class="h-3.5 w-3.5 shrink-0 text-muted-foreground"
          />
          <span
            class="flex-1 truncate font-mono underline-offset-2"
            [class.underline]="entry.dir"
            >{{ entry.name }}</span
          >
          <span class="shrink-0 text-muted-foreground">
            {{ entry.dir ? entryCount(entry) : formatSize(entry.size) }}
          </span>
          <span class="shrink-0 text-muted-foreground">{{ formatDate(entry.modified) }}</span>
        </button>
      } @empty {
        <p class="p-3 text-xs text-muted-foreground">Nothing here yet.</p>
      }
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class FilesListComponent {
  /** The level on screen, from the function root. Empty means the root. */
  readonly path = input.required<string>();
  readonly entries = input.required<FunctionFileEntry[]>();
  /** The file open in the reading pane, from the function root. */
  readonly selected = input.required<string>();
  readonly loading = input.required<boolean>();
  readonly error = input.required<string>();

  readonly pick = output<FunctionFileEntry>();

  protected readonly entryCount = entryCount;
  protected readonly formatSize = formatSize;
  protected readonly formatDate = formatDate;
  protected readonly joinPath = joinPath;
}
