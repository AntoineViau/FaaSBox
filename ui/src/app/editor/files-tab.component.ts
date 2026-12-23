import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  signal,
  untracked,
} from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { DialogService } from '@/dialog/dialog.service';
import { FilePaneComponent } from '@/editor/file-pane.component';
import { FilesService } from '@/editor/files.service';
import { FilesListComponent } from '@/editor/files-list.component';
import { FilesToolbarComponent } from '@/editor/files-toolbar.component';
import {
  holdsIndexPage,
  joinPath,
  PUBLIC_DIR,
  readServerMessage,
  refusalMessage,
  writeRefusalMessage,
} from '@/editor/files-format';
import type { FunctionFileEntry } from '@/models/function-file.model';

/**
 * Shows what a function's directory holds on disk — the files the editor writes
 * there, `bun.lock`, `node_modules`, anything a run left behind, the files the
 * user uploaded through the bar above — and deletes what the server marks
 * writable. The managed files are edited in their own tabs. `node_modules` is a
 * directory row like any other, carrying its entry count; one click walks in.
 *
 * It holds the state and makes the requests; the listing
 * (files-list.component.ts) and the open file beside it (file-pane.component.ts)
 * show them.
 */
@Component({
  selector: 'app-files-tab',
  standalone: true,
  imports: [FilePaneComponent, FilesListComponent, FilesToolbarComponent],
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
        <app-files-list
          class="w-1/2 overflow-y-auto border-r border-border max-md:min-h-0 max-md:w-full max-md:flex-1 max-md:border-r-0 max-md:border-b"
          [path]="path()"
          [entries]="entries()"
          [selected]="selected()"
          [loading]="loading()"
          [error]="listError()"
          (pick)="onEntryClick($event)"
        />
        <app-file-pane
          class="flex w-1/2 flex-col overflow-hidden max-md:min-h-0 max-md:w-full max-md:flex-1"
          [path]="selected()"
          [content]="content()"
          [notice]="notice()"
          [loading]="fileLoading()"
          [writable]="selectedWritable()"
          [deleting]="deleting()"
          [demoMode]="demoMode()"
          (download)="download()"
          (remove)="remove()"
        />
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
  private readonly destroyRef = inject(DestroyRef);
  private readonly dialog = inject(DialogService);

  /** What every request is keyed on: the directory on disk is named by it. */
  readonly functionId = input.required<string>();
  /** Shown in the breadcrumb, never sent: the header must read like the sidebar. */
  readonly functionName = input.required<string>();
  /** The saved function runs its script: it is not disabled. */
  readonly runsScript = input.required<boolean>();
  /** The function answers at a public address right now. */
  readonly published = input.required<boolean>();
  /** The tab is on screen: the open one, with the tabs unfolded. */
  readonly shown = input.required<boolean>();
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

  /** Number the listings and the files asked for: only the last one may land. */
  private lastListing = 0;
  private lastRead = 0;
  /** The function on screen: what tells a switch from a return to the tab. */
  private openedId = '';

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
      this.runsScript() &&
      !this.loading() &&
      holdsIndexPage(this.path(), this.entries()),
  );

  constructor() {
    // Navigating writes the signals below and loads on its own, so tracking
    // them here would fight it. Keyed on the id, so renaming the open function
    // does not send the tab back to its root for a change that moved nothing.
    //
    // A function whose script is disabled opens on public/, the folder it
    // serves. Untracked: disabling the script and saving must not move what is
    // on screen.
    //
    // The disk emits no event and a hidden tab is never destroyed, so coming
    // back re-reads it. One effect for both: a function opened right on this
    // tab is read once.
    effect(() => {
      const id = this.functionId();
      const shown = this.shown();
      untracked(() => {
        if (id !== this.openedId) {
          this.openedId = id;
          this.enter(this.runsScript() ? '' : PUBLIC_DIR);
        } else if (shown) {
          void this.reload(true);
        }
      });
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
   * writes on disk is as likely to have changed as the listing. A file that left
   * the listing closes — index.ts, once the script is disabled. Public because
   * the editor calls it too: when it reloads the open function, and when that
   * function was saved, here or elsewhere.
   *
   * Quiet, for a reading nobody asked for: what is on screen stays until the
   * answer replaces it, so neither half blinks nor loses its scroll position.
   */
  async reload(quiet = false): Promise<void> {
    if (!(await this.loadLevel(this.functionId(), this.path(), quiet))) return;
    const open = this.selected();
    if (!open) return;
    if (this.entries().some((e) => !e.dir && this.join(e.name) === open)) {
      await this.openFile(open, quiet);
    } else {
      this.clearPane();
    }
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
    // Read before the question, and the answer only holds for it: the panel is
    // hidden, not destroyed, when another function opens meanwhile, and a yes
    // would delete the file of the same name over there.
    const functionId = this.functionId();
    const confirmed = await this.dialog.confirm({
      owner: this.destroyRef,
      title: `Delete "${name}"?`,
      message: 'This cannot be undone.',
      confirmLabel: 'Delete',
      destructive: true,
    });
    if (!confirmed || this.functionId() !== functionId) return;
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
    this.lastRead++;
    this.fileLoading.set(false);
    this.selected.set('');
    this.content.set('');
    this.notice.set('');
  }

  /**
   * Reads a level, and says whether it is now on screen. A slow answer must not
   * land on the function or the folder the user went to since, nor an older
   * listing of the same level over a newer one: every move asks for its own
   * listing, so being the last one asked for covers the three.
   */
  private async loadLevel(functionId: string, path: string, quiet = false): Promise<boolean> {
    const asked = ++this.lastListing;
    if (!quiet) {
      this.loading.set(true);
      this.listError.set('');
    }
    let entries: FunctionFileEntry[] = [];
    let error = '';
    try {
      entries = (await firstValueFrom(this.filesService.list(functionId, path))).entries;
    } catch (e) {
      error = readServerMessage(e, 'Could not read this directory.');
    }
    if (asked !== this.lastListing) return false;
    this.entries.set(entries);
    this.listError.set(error);
    this.loading.set(false);
    return !error;
  }

  private async openFile(path: string, quiet = false): Promise<void> {
    const asked = ++this.lastRead;
    this.selected.set(path);
    if (!quiet) {
      this.content.set('');
      this.notice.set('');
      this.fileLoading.set(true);
    }
    let content = '';
    let notice = '';
    try {
      content = (await firstValueFrom(this.filesService.read(this.functionId(), path))).content;
    } catch (e) {
      notice = refusalMessage(e);
    }
    if (asked !== this.lastRead) return;
    this.content.set(content);
    this.notice.set(notice);
    this.fileLoading.set(false);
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
