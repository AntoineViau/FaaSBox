import {
  ChangeDetectionStrategy,
  Component,
  computed,
  HostListener,
  input,
  type OnDestroy,
  output,
} from '@angular/core';

/**
 * The frames open right now, oldest first. Two can be open at once — a failed
 * save that lands while the account dialog is open — and one Escape must close
 * the newer one only, not both.
 */
const openModals: ModalComponent[] = [];

const WIDTHS = {
  sm: 'max-w-sm',
  md: 'max-w-md',
  '2xl': 'max-w-2xl',
} as const;

/**
 * The frame every dialog of the interface is drawn in: the overlay, the panel,
 * and Escape. What goes inside is projected; the caller keeps its own title,
 * text and buttons, and gives the frame the id its title carries.
 *
 * The overlay is fixed, so no `overflow: hidden` of a column clips it — as long
 * as no ancestor carries a `transform`, which none does. It scrolls, and the
 * panel is centred by its auto margins rather than by `items-center`: taller
 * than the screen, it starts at the top instead of losing both edges.
 *
 * Escape is listened to on the document, not on the host: a modal has to close
 * wherever the focus sits. `dismissible` set to false makes it a no-op — the
 * account dialog while a change is in flight, a prompt while its answer is out.
 */
@Component({
  selector: 'app-modal',
  standalone: true,
  template: `
    <div
      class="fixed inset-0 z-50 flex justify-center overflow-y-auto bg-black/50 p-4"
      [attr.role]="role()"
      aria-modal="true"
      [attr.aria-labelledby]="titleId()"
    >
      <div
        class="my-auto w-full rounded-lg border border-border bg-background p-4 shadow-lg"
        [class]="widthClass()"
      >
        <ng-content />
      </div>
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModalComponent implements OnDestroy {
  /** The id of the title the projected content carries. */
  readonly titleId = input.required<string>();
  /** `alertdialog` for a question that interrupts: a confirmation. */
  readonly role = input<'dialog' | 'alertdialog'>('dialog');
  readonly width = input<keyof typeof WIDTHS>('md');
  readonly dismissible = input(true);
  /** Escape was pressed on this frame, the newest one open, while it could close. */
  readonly dismiss = output<void>();

  protected readonly widthClass = computed(() => WIDTHS[this.width()]);

  constructor() {
    openModals.push(this);
  }

  ngOnDestroy(): void {
    const index = openModals.indexOf(this);
    if (index !== -1) openModals.splice(index, 1);
  }

  @HostListener('document:keydown.escape')
  protected onEscape(): void {
    if (openModals[openModals.length - 1] !== this || !this.dismissible()) return;
    this.dismiss.emit();
  }
}
