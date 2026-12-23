import { computed, type DestroyRef, Injectable, signal } from '@angular/core';

export interface ConfirmDialog {
  readonly kind: 'confirm';
  readonly title: string;
  readonly message: string;
  readonly confirmLabel: string;
  readonly destructive: boolean;
}

export interface AlertDialog {
  readonly kind: 'alert';
  readonly title: string;
  readonly message: string;
}

export interface PromptDialog {
  readonly kind: 'prompt';
  readonly title: string;
  readonly label: string;
  readonly hint: string;
  readonly confirmLabel: string;
  /** The message to show under the field, or null when the value is accepted. */
  readonly submit: (value: string) => Promise<string | null>;
}

export type DialogContent = ConfirmDialog | AlertDialog | PromptDialog;

/** Every request settles to this; each method reads what it promised out of it. */
interface DialogAnswer {
  readonly accepted: boolean;
  readonly value: string;
}

const CANCELLED: DialogAnswer = { accepted: false, value: '' };

/** One question, from its asking to its answer. The host shows it and answers it. */
export class DialogRequest {
  private settled = false;

  constructor(
    readonly content: DialogContent,
    private readonly done: (answer: DialogAnswer) => void,
  ) {}

  /** The main button: yes to a confirmation, read for an alert, this value for a prompt. */
  accept(value = ''): void {
    this.settle({ accepted: true, value });
  }

  /** Cancel, Escape — or the component that asked is gone. */
  cancel(): void {
    this.settle(CANCELLED);
  }

  /** Answered once: whatever comes after the first answer is dropped. */
  private settle(answer: DialogAnswer): void {
    if (this.settled) return;
    this.settled = true;
    this.done(answer);
  }
}

type Owned<T> = { readonly owner: DestroyRef } & T;

/**
 * The questions the interface asks, in place of the browser's confirm(),
 * alert() and prompt(): those can be silenced for the whole site, ignore the
 * theme, and block the page — an agent driving the browser freezes on them.
 *
 * One question at a time. One asked while another is open waits its turn: the
 * host (dialog-host.component.ts) shows the head of the queue.
 *
 * **A request belongs to the component that made it.** `owner` is its
 * DestroyRef, and is required: the host lives in the shell and outlives every
 * page, so without it a confirmation to delete a file would stay up above
 * `/keys` after a Back, and accepting it would send the deletion. When the
 * owner is destroyed, its requests — the open one and the queued ones — are
 * cancelled. A request made by an owner already destroyed is cancelled at once,
 * and shows nothing: three callers ask after an `await`, and a Back during the
 * round trip destroys them first. Registering on a destroyed DestroyRef would
 * throw, so the flag is checked before.
 */
@Injectable({ providedIn: 'root' })
export class DialogService {
  private readonly queue = signal<readonly DialogRequest[]>([]);

  /** The question on screen, or null. */
  readonly current = computed(() => this.queue()[0] ?? null);

  async confirm(
    o: Owned<{ title: string; message: string; confirmLabel: string; destructive?: boolean }>,
  ): Promise<boolean> {
    const answer = await this.ask(o.owner, {
      kind: 'confirm',
      title: o.title,
      message: o.message,
      confirmLabel: o.confirmLabel,
      destructive: o.destructive ?? false,
    });
    return answer.accepted;
  }

  async alert(o: Owned<{ title: string; message: string }>): Promise<void> {
    await this.ask(o.owner, { kind: 'alert', title: o.title, message: o.message });
  }

  /**
   * Stays open on a refusal: `submit` returns a message, shown under the field,
   * and what was typed stays. It closes on null — accepted — or on a cancel,
   * which is not offered while `submit` is out.
   */
  async prompt(
    o: Owned<{
      title: string;
      label: string;
      hint?: string;
      confirmLabel: string;
      submit: (value: string) => Promise<string | null>;
    }>,
  ): Promise<string | null> {
    const answer = await this.ask(o.owner, {
      kind: 'prompt',
      title: o.title,
      label: o.label,
      hint: o.hint ?? '',
      confirmLabel: o.confirmLabel,
      submit: o.submit,
    });
    return answer.accepted ? answer.value : null;
  }

  private ask(owner: DestroyRef, content: DialogContent): Promise<DialogAnswer> {
    if (owner.destroyed) return Promise.resolve(CANCELLED);
    return new Promise((resolve) => {
      let forget = (): void => {};
      const request = new DialogRequest(content, (answer) => {
        forget();
        this.queue.update((queue) => queue.filter((r) => r !== request));
        resolve(answer);
      });
      forget = owner.onDestroy(() => request.cancel());
      this.queue.update((queue) => [...queue, request]);
    });
  }
}
