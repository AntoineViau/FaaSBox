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

import { FilesService } from '@/editor/files.service';
import { FilesToolbarComponent } from '@/editor/files-toolbar.component';
import {
  entryCount,
  formatDate,
  formatSize,
  holdsIndexPage,
  joinPath,
  readServerMessage,
  refusalMessage,
  writeRefusalMessage,
} from '@/editor/files-format';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import type { FunctionFileEntry } from '@/models/function-file.model';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * Shows what a function's directory holds on disk — the files the editor writes
 * there, `bun.lock`, `node_modules`, anything a run left behind, the files the
 * user uploaded through the bar above — and deletes what the server marks
 * writable. The managed files are edited in their own tabs. `node_modules` is a
 * directory row like any other, carrying its entry count; one click walks in.
 */
@Component({
  selector: 'app-files-tab',
  standalone: true,
  imports: [FilesToolbarComponent, ZardButtonComponent, ZardIconComponent],
  template: `
    <div class="flex h-full flex-col">
      <app-files-toolbar
        [functionId]="functionId()"
        [functionName]="functionName()"
        [path]="path()"
        [pageReplacesScript]="pageReplacesScript()"
        [demoMode]="demoMode()"
        (up)="goUp()"
        (refresh)="reload()"
        (enter)="enter($event)"
        (uploaded)="onUploaded($event)"
      />

      <!-- Side by side, or below md the listing above the reading pane. -->
      <div class="flex min-h-0 flex-1 max-md:flex-col">
        <!-- Level listing: directories first, then files, each group by name. -->
        <div
          class="w-1/2 overflow-y-auto border-r border-border max-md:min-h-0 max-md:w-full max-md:flex-1 max-md:border-r-0 max-md:border-b"
        >
          @if (listError()) {
            <p class="p-3 text-xs text-destructive">{{ listError() }}</p>
          } @else if (loading()) {
            <div class="flex items-center justify-center py-4">
              <z-icon zType="loader-circle" class="h-4 w-4 animate-spin text-muted-foreground" />
            </div>
          } @else {
            @for (entry of entries(); track entry.name) {
              <button
                class="flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left text-xs transition-colors hover:bg-accent/30"
                [class.bg-accent]="!entry.dir && selected() === join(entry.name)"
                (click)="onEntryClick(entry)"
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
        </div>

        <!-- Reading pane. -->
        <div class="flex w-1/2 flex-col overflow-hidden max-md:min-h-0 max-md:w-full max-md:flex-1">
          @if (!selected()) {
            <p class="p-3 text-xs text-muted-foreground">Select a file to read it.</p>
          } @else {
            <div class="flex items-center gap-2 border-b border-border px-3 py-1.5">
              <span class="flex-1 truncate font-mono text-xs">{{ selected() }}</span>
              <button z-button zType="outline" zSize="sm" (click)="download()">Download</button>
              @if (selectedWritable()) {
                <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
                  <button
                    z-button
                    zType="outline"
                    zSize="sm"
                    [zDisabled]="demoMode() || deleting()"
                    (click)="remove()"
                  >
                    Delete
                  </button>
                </span>
              }
            </div>
            @if (fileLoading()) {
              <div class="flex items-center justify-center py-4">
                <z-icon zType="loader-circle" class="h-4 w-4 animate-spin text-muted-foreground" />
              </div>
            } @else if (notice()) {
              <p class="p-3 text-xs text-muted-foreground">{{ notice() }}</p>
            } @else {
              <pre class="min-h-0 flex-1 overflow-auto p-3 font-mono text-xs">{{ content() }}</pre>
            }
          }
        </div>
      </div>
    </div>
  `,
  styles: `
    :host {
      display: block;
      height: 100%;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class FilesTabComponent {
  private readonly filesService = inject(FilesService);

  /** What every request is keyed on: the directory on disk is named by it. */
  readonly functionId = input.required<string>();
  /** Shown in the breadcrumb, never sent: the header must read like the sidebar. */
  readonly functionName = input.required<string>();
  /** The saved script holds something to run. */
  readonly hasScript = input.required<boolean>();
  /** The function answers at a public address right now. */
  readonly published = input.required<boolean>();
  /** A showcase: writes are refused, and must not even be sent. */
  readonly demoMode = input(false);

  /** Current directory, relative to the function root. Empty means the root. */
  protected readonly path = signal('');
  protected readonly entries = signal<FunctionFileEntry[]>([]);
  protected readonly loading = signal(false);
  protected readonly listError = signal('');

  /** Path of the file being read, relative to the function root. */
  protected readonly selected = signal('');
  protected readonly content = signal('');
  protected readonly fileLoading = signal(false);
  /** Why the file is not on screen, or why it could not be deleted. */
  protected readonly notice = signal('');
  protected readonly deleting = signal(false);

  /** The server marks what may be deleted; the tab only reads the flag. */
  protected readonly selectedWritable = computed(() =>
    this.entries().some((e) => e.writable && this.join(e.name) === this.selected()),
  );

  /**
   * Visits get public/index.html instead of the script. Not while loading: the
   * entries are then still those of the level just left.
   */
  protected readonly pageReplacesScript = computed(
    () =>
      this.published() &&
      this.hasScript() &&
      !this.loading() &&
      holdsIndexPage(this.path(), this.entries()),
  );

  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;
  protected readonly entryCount = entryCount;
  protected readonly formatSize = formatSize;
  protected readonly formatDate = formatDate;

  constructor() {
    // Only depends on the function: navigating writes the signals below and
    // loads on its own, so re-running here would fight the navigation. Keyed on
    // the id, so renaming the open function does not send the tab back to its
    // root for a change that moved nothing.
    effect(() => {
      const id = this.functionId();
      this.path.set('');
      this.clearPane();
      this.loadLevel(id, '');
    });
  }

  protected onEntryClick(entry: FunctionFileEntry): void {
    if (entry.dir) {
      this.enter(this.join(entry.name));
    } else {
      this.openFile(this.join(entry.name));
    }
  }

  protected goUp(): void {
    const parts = this.path().split('/');
    parts.pop();
    this.enter(parts.join('/'));
  }

  /**
   * Re-reads the current directory, and the file open beside it: what a run
   * writes on disk is as likely to have changed as the listing. Public because
   * the editor reloads the open function through it too.
   */
  reload(): void {
    this.loadLevel(this.functionId(), this.path());
    if (this.selected()) void this.openFile(this.selected());
  }

  protected join(name: string): string {
    return joinPath(this.path(), name);
  }

  /** A file landed at this path: refresh the current level, and open it. */
  protected async onUploaded(path: string): Promise<void> {
    await this.loadLevel(this.functionId(), this.path());
    void this.openFile(path);
  }

  protected async remove(): Promise<void> {
    const name = this.selected();
    if (!name || this.demoMode() || !this.selectedWritable()) return;
    if (!confirm(`Delete ${name}? This cannot be undone.`)) return;
    const functionId = this.functionId();
    this.deleting.set(true);
    try {
      await firstValueFrom(this.filesService.remove(functionId, name));
      if (this.functionId() !== functionId) return;
      this.clearPane();
      await this.loadLevel(functionId, this.path());
    } catch (e) {
      if (this.selected() === name) {
        this.notice.set(writeRefusalMessage(e, name, 'delete'));
      }
    } finally {
      this.deleting.set(false);
    }
  }

  protected enter(path: string): void {
    this.path.set(path);
    this.clearPane();
    this.loadLevel(this.functionId(), path);
  }

  private clearPane(): void {
    this.selected.set('');
    this.content.set('');
    this.notice.set('');
  }

  private async loadLevel(functionId: string, path: string): Promise<void> {
    this.loading.set(true);
    this.listError.set('');
    try {
      const listing = await firstValueFrom(this.filesService.list(functionId, path));
      // A slow answer must not land on the function the user switched to.
      if (this.functionId() !== functionId || this.path() !== path) return;
      this.entries.set(listing.entries);
    } catch (e) {
      if (this.functionId() !== functionId || this.path() !== path) return;
      this.entries.set([]);
      this.listError.set(readServerMessage(e, 'Could not read this directory.'));
    } finally {
      this.loading.set(false);
    }
  }

  private async openFile(path: string): Promise<void> {
    this.selected.set(path);
    this.content.set('');
    this.notice.set('');
    this.fileLoading.set(true);
    try {
      const file = await firstValueFrom(this.filesService.read(this.functionId(), path));
      if (this.selected() !== path) return;
      this.content.set(file.content);
    } catch (e) {
      if (this.selected() !== path) return;
      this.notice.set(refusalMessage(e));
    } finally {
      this.fileLoading.set(false);
    }
  }

  protected async download(): Promise<void> {
    const path = this.selected();
    if (!path) return;
    try {
      const blob = await firstValueFrom(this.filesService.download(this.functionId(), path));
      // The route needs the session, so the file is fetched with the session
      // token and handed to the browser from memory; a plain link would go out
      // unauthenticated and come back a 401.
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = url;
      anchor.download = path.split('/').pop() ?? path;
      anchor.click();
      // Revoking in the same tick can cancel the save in some browsers.
      setTimeout(() => URL.revokeObjectURL(url), 0);
    } catch (e) {
      this.notice.set(readServerMessage(e, 'Download failed.'));
    }
  }
}
