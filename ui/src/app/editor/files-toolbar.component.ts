import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  output,
  signal,
} from '@angular/core';
import type { HttpErrorResponse } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';

import { DialogService } from '@/dialog/dialog.service';
import { FilesService } from '@/editor/files.service';
import {
  acceptsFiles,
  isPublicLevel,
  joinPath,
  PUBLIC_DIR,
  writeRefusalMessage,
} from '@/editor/files-format';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import type { FunctionFileRefusal } from '@/models/function-file.model';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * The bar above the Files tab: where we are, the way back up, a refresh, and
 * the way in for a file of the user's own. It owns the upload — the one write
 * that does not start from a file already on screen — and says, wherever a file
 * can be dropped, that it lives on the instance's disk only.
 *
 * `public/` is the folder a route publishes. The root carries a button that
 * leads there even when it does not exist yet: the first upload creates it, and
 * there is no row to click before that. Inside, the bar says who can read it,
 * and that index.html takes the visits of a script when there is one.
 *
 * In a showcase every write is refused with a 403, which the interceptor reads
 * as a dead session: the button is disabled *and* the handler returns early, so
 * a visitor is never signed out by a click.
 *
 * Disabled through zDisabled, never [disabled]: z-button binds the attribute
 * itself, and clears a [disabled] that is already true at the first render —
 * which is what the demo mode is.
 */
@Component({
  selector: 'app-files-toolbar',
  standalone: true,
  imports: [ZardButtonComponent, ZardIconComponent],
  template: `
    <div class="flex items-center gap-2 border-b border-border px-3 py-1.5">
      <button
        z-button
        zType="ghost"
        zSize="sm"
        [zDisabled]="isRoot()"
        (click)="up.emit()"
        title="Parent directory"
      >
        <z-icon zType="arrow-up" class="h-3.5 w-3.5" />
      </button>
      <span class="flex-1 truncate font-mono text-xs text-muted-foreground">
        {{ functionName() }}/{{ path() }}
      </span>
      @if (isRoot()) {
        <button
          z-button
          zType="ghost"
          zSize="sm"
          (click)="enter.emit(PUBLIC_DIR)"
          title="The files a public route serves"
        >
          <z-icon zType="folder" class="h-3.5 w-3.5" /> {{ PUBLIC_DIR }}/
        </button>
      }
      <span [title]="uploadHint()">
        <button
          z-button
          zType="outline"
          zSize="sm"
          [zDisabled]="!canUpload() || demoMode() || busy()"
          (click)="picker.click()"
        >
          <z-icon zType="upload" class="h-3.5 w-3.5" /> Upload
        </button>
      </span>
      <input #picker type="file" class="hidden" (change)="onPicked(picker)" />
      <button z-button zType="ghost" zSize="sm" (click)="refresh.emit()" title="Refresh">
        <z-icon zType="refresh-cw" class="h-3.5 w-3.5" />
      </button>
    </div>
    @if (isPublic()) {
      <p
        class="border-b border-yellow-500/30 bg-yellow-500/10 px-3 py-1.5 text-xs text-yellow-600 dark:text-yellow-500"
      >
        Everything in public/ can be read by anyone as soon as this function has an active public
        route, unless its page is protected by accounts. Keep secrets and databases out of it.
      </p>
    }
    @if (pageReplacesScript()) {
      <p
        class="border-b border-yellow-500/30 bg-yellow-500/10 px-3 py-1.5 text-xs text-yellow-600 dark:text-yellow-500"
      >
        index.html answers visits (GET) to this function's public address. The script only answers
        POST, PUT, PATCH and DELETE.
      </p>
    }
    @if (canUpload()) {
      <p class="border-b border-border px-3 py-1.5 text-xs text-muted-foreground">
        Uploaded files live on this instance's disk only: they last as long as that disk does. They
        are not stored in the database and not backed up.
      </p>
    }
    @if (error()) {
      <p class="border-b border-border px-3 py-1.5 text-xs text-destructive">{{ error() }}</p>
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class FilesToolbarComponent {
  private readonly filesService = inject(FilesService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly dialog = inject(DialogService);

  readonly functionId = input.required<string>();
  readonly functionName = input.required<string>();
  /** Current directory, relative to the function root. Empty means the root. */
  readonly path = input.required<string>();
  /** index.html is on screen and takes the visits the script would answer. */
  readonly pageReplacesScript = input.required<boolean>();
  /** A showcase: writes are refused, and must not even be sent. */
  readonly demoMode = input(false);

  readonly up = output<void>();
  readonly refresh = output<void>();
  /** Walk into this level, from the function root. */
  readonly enter = output<string>();
  /** A file landed, at this path from the function root. */
  readonly uploaded = output<string>();

  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly PUBLIC_DIR = PUBLIC_DIR;
  protected readonly isRoot = computed(() => this.path() === '');
  protected readonly isPublic = computed(() => isPublicLevel(this.path()));
  protected readonly canUpload = computed(() => acceptsFiles(this.path()));
  protected readonly uploadHint = computed(() => {
    if (this.demoMode()) return DEMO_MODE_HINT;
    return this.canUpload()
      ? 'Upload a file into this folder'
      : 'Files are uploaded to the root of the function folder, or under public/';
  });

  constructor() {
    // A refusal belongs to the folder it was about.
    effect(() => {
      this.functionId();
      this.path();
      this.error.set('');
    });
  }

  /** The file picker closed on a choice: send it, then let the input pick again. */
  protected async onPicked(picker: HTMLInputElement): Promise<void> {
    const file = picker.files?.[0];
    picker.value = '';
    if (!file || this.demoMode() || !this.canUpload()) return;
    this.error.set('');
    this.busy.set(true);
    try {
      // The folder on screen now: one entered during the upload is not its target.
      await this.upload(this.functionId(), file, joinPath(this.path(), file.name), false);
    } finally {
      this.busy.set(false);
    }
  }

  /**
   * Sends a file to a path of a function. An existing one comes back `exists`:
   * the user is asked, and only a yes sends it again with overwrite — to the
   * same function, and only if it is still the one open: the bar is hidden, not
   * destroyed, when another opens during the question, and a yes would
   * overwrite the file of the same name over there.
   */
  private async upload(
    functionId: string,
    file: File,
    path: string,
    overwrite: boolean,
  ): Promise<void> {
    try {
      await firstValueFrom(this.filesService.upload(functionId, path, file, overwrite));
      if (this.functionId() === functionId) this.uploaded.emit(path);
    } catch (e) {
      if (this.functionId() !== functionId) return;
      const refusal = (e as HttpErrorResponse)?.error as FunctionFileRefusal | null;
      if (!overwrite && refusal?.error === 'exists') {
        const confirmed = await this.dialog.confirm({
          owner: this.destroyRef,
          title: `Replace "${path}"?`,
          message: 'A file with this name is already there. Replacing it cannot be undone.',
          confirmLabel: 'Replace',
          destructive: true,
        });
        if (confirmed && this.functionId() === functionId) {
          await this.upload(functionId, file, path, true);
        }
        return;
      }
      this.error.set(writeRefusalMessage(e, path, 'upload'));
    }
  }
}
