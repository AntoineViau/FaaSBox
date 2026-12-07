import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
} from '@angular/core';
import type { HttpErrorResponse } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';

import { FilesService } from '@/editor/files.service';
import { writeRefusalMessage } from '@/editor/files-format';
import { DEMO_MODE_HINT } from '@/instance/instance.service';
import type { FunctionFileRefusal } from '@/models/function-file.model';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';

/**
 * The bar above the Files tab: where we are, the way back up, a refresh, and
 * the way in for a file of the user's own. It owns the upload — the one write
 * that does not start from a file already on screen — and says, at the root,
 * that what is uploaded lives on the instance's disk only.
 *
 * In a showcase every write is refused with a 403, which the interceptor reads
 * as a dead session: the button is disabled *and* the handler returns early, so
 * a visitor is never signed out by a click.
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
        [disabled]="isRoot()"
        (click)="up.emit()"
        title="Parent directory"
      >
        <z-icon zType="arrow-up" class="h-3.5 w-3.5" />
      </button>
      <span class="flex-1 truncate font-mono text-xs text-muted-foreground">
        {{ functionName() }}/{{ path() }}
      </span>
      <span [title]="uploadHint()">
        <button
          z-button
          zType="outline"
          zSize="sm"
          [disabled]="!isRoot() || demoMode() || busy()"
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
    @if (isRoot()) {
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

  readonly functionId = input.required<string>();
  readonly functionName = input.required<string>();
  /** Current directory, relative to the function root. Empty means the root. */
  readonly path = input.required<string>();
  /** A showcase: writes are refused, and must not even be sent. */
  readonly demoMode = input(false);

  readonly up = output<void>();
  readonly refresh = output<void>();
  /** A file landed at the root, under this name. */
  readonly uploaded = output<string>();

  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly isRoot = computed(() => this.path() === '');
  protected readonly uploadHint = computed(() => {
    if (this.demoMode()) return DEMO_MODE_HINT;
    return this.isRoot()
      ? 'Upload a file'
      : 'Files are uploaded to the root of the function folder';
  });

  constructor() {
    // A refusal belongs to the function it was about.
    effect(() => {
      this.functionId();
      this.error.set('');
    });
  }

  /** The file picker closed on a choice: send it, then let the input pick again. */
  protected async onPicked(picker: HTMLInputElement): Promise<void> {
    const file = picker.files?.[0];
    picker.value = '';
    if (!file || this.demoMode() || !this.isRoot()) return;
    this.error.set('');
    this.busy.set(true);
    try {
      await this.upload(file, false);
    } finally {
      this.busy.set(false);
    }
  }

  /**
   * Sends a file to the root. An existing name comes back `exists`: the user is
   * asked, and only a yes sends it again with overwrite.
   */
  private async upload(file: File, overwrite: boolean): Promise<void> {
    const functionId = this.functionId();
    try {
      await firstValueFrom(this.filesService.upload(functionId, file.name, file, overwrite));
      if (this.functionId() === functionId) this.uploaded.emit(file.name);
    } catch (e) {
      if (this.functionId() !== functionId) return;
      const refusal = (e as HttpErrorResponse)?.error as FunctionFileRefusal | null;
      if (!overwrite && refusal?.error === 'exists') {
        if (confirm(`Replace ${file.name}?`)) await this.upload(file, true);
        return;
      }
      this.error.set(writeRefusalMessage(e, file.name, 'upload'));
    }
  }
}
