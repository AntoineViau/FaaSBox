import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { RouterOutlet } from '@angular/router';

import { DialogHostComponent } from '@/dialog/dialog-host.component';
import { DemoBannerComponent } from '@/instance/demo-banner.component';
import { InstanceService } from '@/instance/instance.service';

/**
 * The shell, and the only place common to every page: there is no shared page
 * layout, so the demo banner has to live here to show on the sign-in page as
 * well as in the editor.
 *
 * The routed pages fill the box below the banner rather than the viewport,
 * which is what keeps the banner from pushing them off the bottom of the
 * screen. It is also why they measure themselves in percent and not in `vh`.
 *
 * The shell itself is `h-dvh`, not `h-screen`: on a phone `100vh` is the height
 * with the address bar retracted, so the bottom of every page would sit under
 * the bar. On a desktop the two are the same.
 *
 * The questions of DialogService are drawn here too, once, after the outlet:
 * the host outlives every page, and at an equal z-index it lands above the
 * dialogs a page draws itself.
 */
@Component({
  selector: 'app-root',
  imports: [DemoBannerComponent, DialogHostComponent, RouterOutlet],
  template: `
    <div class="flex h-dvh flex-col">
      <app-demo-banner [demoMode]="demoMode()" />
      <div class="min-h-0 flex-1">
        <router-outlet />
        <app-dialog-host />
      </div>
    </div>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class App {
  private readonly instance = inject(InstanceService);

  protected readonly demoMode = this.instance.demoMode;
}
