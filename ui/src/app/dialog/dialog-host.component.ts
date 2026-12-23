import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  ElementRef,
  inject,
  Injector,
  signal,
  untracked,
  viewChild,
} from '@angular/core';

import {
  type DialogContent,
  type DialogRequest,
  DialogService,
  type PromptDialog,
} from '@/dialog/dialog.service';
import { ModalComponent } from '@/dialog/modal.component';
import { errorText } from '@/editor/error-text';
import { ZardButtonComponent } from '@shared/components/button';
import {
  ZardFormControlComponent,
  ZardFormFieldComponent,
  ZardFormLabelComponent,
} from '@shared/components/form';
import { ZardInputDirective } from '@shared/components/input';

/**
 * Where DialogService's questions are drawn: once, in the shell, after the
 * router outlet — at an equal z-index, it lands above the dialogs of the pages.
 *
 * Each request gets a view of its own (the `@for` tracks it by identity), so
 * nothing of one question survives into the next, and its frame joins the
 * stack that decides who answers Escape.
 *
 * Enter is the browser's own activation: the main button has the focus, and
 * the prompt is a form whose submission validates. No Enter listener on the
 * document — it would accept a deletion from the Cancel button. A held Enter is
 * the one exception: its repeats would reach the button the dialog just
 * focused, and confirm a deletion the key that opened it never meant to.
 */
@Component({
  selector: 'app-dialog-host',
  standalone: true,
  imports: [
    ModalComponent,
    ZardButtonComponent,
    ZardFormControlComponent,
    ZardFormFieldComponent,
    ZardFormLabelComponent,
    ZardInputDirective,
  ],
  template: `
    @for (request of shown(); track request) {
      <app-modal
        titleId="dialog-host-title"
        [role]="request.content.kind === 'confirm' ? 'alertdialog' : 'dialog'"
        [dismissible]="!busy()"
        (dismiss)="cancel(request)"
      >
        <div (keydown.enter)="onEnter($event)">
          <h2 id="dialog-host-title" class="text-sm font-semibold break-words">
            {{ request.content.title }}
          </h2>
          @if (ofKind(request.content, 'prompt'); as content) {
            <form
              class="mt-3 flex flex-col gap-4"
              novalidate
              (submit)="submit($event, request, content)"
            >
              <z-form-field>
                <label z-form-label for="dialog-host-field">{{ content.label }}</label>
                <z-form-control [helpText]="content.hint" [errorMessage]="refusal()">
                  <input
                    #primary
                    z-input
                    id="dialog-host-field"
                    type="text"
                    autocomplete="off"
                    [value]="value()"
                    [readOnly]="busy()"
                    [attr.aria-invalid]="refusal() ? 'true' : null"
                    (input)="value.set($any($event.target).value)"
                  />
                </z-form-control>
              </z-form-field>
              <div class="flex justify-end gap-2">
                <button
                  z-button
                  zType="outline"
                  zSize="sm"
                  type="button"
                  [zDisabled]="busy()"
                  (click)="cancel(request)"
                >
                  Cancel
                </button>
                <button
                  z-button
                  zSize="sm"
                  type="submit"
                  [zLoading]="busy()"
                  [zDisabled]="!value().trim() || busy()"
                >
                  {{ content.confirmLabel }}
                </button>
              </div>
            </form>
          } @else {
            <p class="mt-3 text-sm break-words text-muted-foreground">
              {{ messageOf(request.content) }}
            </p>
            <div class="mt-4 flex justify-end gap-2">
              @if (ofKind(request.content, 'confirm'); as content) {
                <button z-button zType="outline" zSize="sm" type="button" (click)="cancel(request)">
                  Cancel
                </button>
                <button
                  #primary
                  z-button
                  zSize="sm"
                  type="button"
                  [zType]="content.destructive ? 'destructive' : 'default'"
                  (click)="request.accept()"
                >
                  {{ content.confirmLabel }}
                </button>
              } @else {
                <button #primary z-button zSize="sm" type="button" (click)="request.accept()">
                  OK
                </button>
              }
            </div>
          }
        </div>
      </app-modal>
    }
  `,
  // No box of its own: it sits in the shell's column, and only its fixed overlay shows.
  styles: `
    :host {
      display: contents;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DialogHostComponent {
  private readonly dialog = inject(DialogService);
  private readonly injector = inject(Injector);

  private readonly primary = viewChild<string, ElementRef<HTMLElement>>('primary', {
    read: ElementRef,
  });

  /** The question on screen, as a list of one: a new request is a new view. */
  protected readonly shown = computed(() => {
    const request = this.dialog.current();
    return request ? [request] : [];
  });

  // The prompt's state, emptied for each request.
  protected readonly value = signal('');
  protected readonly refusal = signal('');
  /** A prompt's submit is out: nothing cancels it, not Escape, not Cancel. */
  protected readonly busy = signal(false);

  /** The request on screen, and the element that had the focus before it. */
  private open: DialogRequest | null = null;
  private opener: HTMLElement | null = null;

  constructor() {
    effect(() => {
      const request = this.dialog.current();
      untracked(() => this.show(request));
    });
  }

  /** The content as the kind the template branch is about, or null: what narrows it there. */
  protected ofKind<K extends DialogContent['kind']>(
    content: DialogContent,
    kind: K,
  ): Extract<DialogContent, { kind: K }> | null {
    return content.kind === kind ? (content as Extract<DialogContent, { kind: K }>) : null;
  }

  protected messageOf(content: DialogContent): string {
    return content.kind === 'prompt' ? '' : content.message;
  }

  protected cancel(request: DialogRequest): void {
    if (this.busy()) return;
    request.cancel();
  }

  /** Only the repeats of a held key: a single press activates as the browser means it to. */
  protected onEnter(event: Event): void {
    if ((event as KeyboardEvent).repeat) event.preventDefault();
  }

  protected async submit(
    event: Event,
    request: DialogRequest,
    content: PromptDialog,
  ): Promise<void> {
    event.preventDefault();
    const value = this.value().trim();
    if (!value || this.busy()) return;
    this.busy.set(true);
    this.refusal.set('');
    let refusal: string | null;
    try {
      refusal = await content.submit(value);
    } catch (e) {
      refusal = errorText(e);
    }
    // Cancelled meanwhile — its owner is gone: the answer has nowhere to land.
    if (this.dialog.current() !== request) return;
    this.busy.set(false);
    if (refusal === null) {
      request.accept(value);
      return;
    }
    this.refusal.set(refusal);
    // The button that sent it was disabled under the pointer: back to the field.
    this.primary()?.nativeElement.focus();
  }

  /**
   * A new question on screen, or none. The focus goes back to whoever had it
   * before the last one — if it is still in the document: after a confirmed
   * deletion, the row and its button are gone. The next one then remembers
   * that element as its own opener, and its main control takes the focus.
   */
  private show(request: DialogRequest | null): void {
    if (request === this.open) return;
    const hadOne = this.open !== null;
    const opener = this.opener;
    this.open = request;
    this.opener = null;
    const restored = opener?.isConnected ? opener : null;
    restored?.focus();
    // Emptied either way: a submit still out for a cancelled prompt finds
    // nothing of its own to write to when it comes back.
    this.value.set('');
    this.refusal.set('');
    this.busy.set(false);
    if (!request) return;

    this.opener = hadOne ? restored : activeElement();
    afterNextRender(() => this.primary()?.nativeElement.focus(), { injector: this.injector });
  }
}

function activeElement(): HTMLElement | null {
  const active = document.activeElement;
  return active instanceof HTMLElement && active !== document.body ? active : null;
}
