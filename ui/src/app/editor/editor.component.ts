/**
 * Orchestrator of the editor: the open function, the local buffers, and the
 * six tabs. The URL is the source of truth for what is open — applyRoute below
 * is the only writer of the selection and of the active tab.
 *
 * This file is knowingly past the 300-line readability soft limit, and two
 * things put it there. The tab bar is written here rather than borrowed: the
 * vendored tab group kept its active index to itself, so the URL could neither
 * drive it nor read it. And the six panels belong to the orchestrator, since
 * they must all be rendered at once and merely hidden — destroying them would
 * drop unsaved input and break the isDirty() the switch confirmation
 * aggregates. The lever, the day it is worth pulling, is to extract the <nav>
 * into a presentational tab-bar component; the panels stay here.
 *
 * Following writes made elsewhere adds to it for the same reason: the change
 * has to reach the buffers and the panels, which only the orchestrator holds.
 * What could leave did — the merge rules (remote-change.ts) and the banner
 * (remote-change-banner.component.ts).
 */
import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  type ElementRef,
  HostListener,
  inject,
  type OnInit,
  signal,
  untracked,
  viewChild,
  viewChildren,
} from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { AccountComponent } from '@/auth/account.component';
import { AuthService } from '@/auth/auth.service';
import { DialogService } from '@/dialog/dialog.service';
import { TriggersService } from '@/editor/triggers.service';
import { FunctionsStore } from '@/editor/functions.store';
import { CodeEditorComponent } from '@/editor/code-editor.component';
import { TriggersEditorComponent } from '@/editor/triggers-editor.component';
import { DepsStatusComponent } from '@/editor/deps-status.component';
import { type HeaderRow, readSampleHeaders, serializeHeaders } from '@/editor/request-headers';
import {
  DEFAULT_EDITOR_TAB,
  EDITOR_TABS,
  EDITOR_TAB_SLUGS,
  type EditorTabSlug,
  isEditorTabSlug,
} from '@/editor/editor-tabs';
import { EnvEditorComponent } from '@/editor/env-editor.component';
import { errorText } from '@/editor/error-text';
import { FilesTabComponent } from '@/editor/files-tab.component';
import { InvokeHintComponent } from '@/editor/invoke-hint.component';
import { publicPageUrl } from '@/editor/route-trigger.component';
import { DEMO_MODE_HINT, InstanceService } from '@/instance/instance.service';
import { LogViewerComponent } from '@/editor/log-viewer.component';
import type { FaasboxFunction } from '@/models/faasbox-function.model';
import {
  type BufferFields,
  bufferFieldsOf,
  CONFLICT_PARTS,
  type ConflictPart,
  mergeBuffers,
  type RemoteChange,
} from '@/editor/remote-change';
import { RemoteChangeBannerComponent } from '@/editor/remote-change-banner.component';
import { RunnerComponent } from '@/editor/runner.component';
import { badgesOf, SidebarComponent, type FunctionBadges } from '@/editor/sidebar.component';
import { ThemeToggleComponent } from '@/theme/theme-toggle.component';
import { ZardButtonComponent } from '@shared/components/button';
import { ZardIconComponent } from '@shared/components/icon';
import { ZardInputDirective } from '@shared/components/input';

@Component({
  selector: 'app-editor',
  standalone: true,
  imports: [
    ZardButtonComponent,
    ZardIconComponent,
    ZardInputDirective,
    CodeEditorComponent,
    TriggersEditorComponent,
    DepsStatusComponent,
    EnvEditorComponent,
    FilesTabComponent,
    InvokeHintComponent,
    LogViewerComponent,
    RemoteChangeBannerComponent,
    RunnerComponent,
    SidebarComponent,
    AccountComponent,
    ThemeToggleComponent,
  ],
  template: `
    <div class="mx-auto flex h-full w-full max-w-app flex-col">
      <!-- Header. The title takes all the width the three session commands
           leave it, so a long instance name reads whole; it is only cut when
           there is truly no room, on a phone mostly. Below md the labels of
           the buttons go to screen readers only. The Runner and the Logs are
           shown and hidden from their own bars, not from here. -->
      <header class="flex items-center border-b border-border py-2">
        <button
          z-button
          zType="ghost"
          zSize="icon"
          class="ml-2 md:hidden"
          aria-label="Functions"
          [attr.aria-expanded]="sidebarOpen()"
          (click)="sidebarOpen.set(!sidebarOpen())"
        >
          <z-icon zType="panel-left" class="h-4 w-4" />
        </button>
        <div class="min-w-0 flex-1 px-4 max-md:px-2">
          <!-- The name of the instance sits beside the wordmark rather than
               inside it: the product is still FaaSBox, this box is one of
               several, and whoever runs two of them reads the tab by the
               second half. Absent, the header is exactly what it always was.
               The build version follows the wordmark it belongs to, small, and
               only once read: it needs a signed-in session. -->
          <h1 class="truncate text-lg font-semibold">
            FaaSBox
            @if (version()) {
              <!-- &ngsp; keeps the space before the instance name: Angular drops
                   the whitespace between two blocks, which glued them. -->
              <span class="text-xs font-normal text-muted-foreground">{{ version() }}</span
              >&ngsp;
            }
            @if (instanceName()) {
              <span class="font-normal text-muted-foreground">{{ instanceName() }}</span>
            }
          </h1>
        </div>
        <div class="flex shrink-0 items-center gap-2 px-4 max-md:px-2">
          <app-account [demoMode]="demoMode()" />
          <app-theme-toggle />
          <button z-button zType="outline" zSize="sm" (click)="logout()">
            <z-icon zType="log-out" class="h-4 w-4 md:mr-1.5" />
            <span class="max-md:sr-only">Sign out</span>
          </button>
        </div>
      </header>

      <!-- Main -->
      <div class="flex flex-1 overflow-hidden max-md:relative">
        <!-- Sidebar. Below md it leaves the flow and becomes a drawer over the
             editor area, under the header that carries its button. Closed, it
             is display: none, so it is out of the tab order as well. -->
        @if (sidebarOpen()) {
          <div
            class="absolute inset-0 z-30 bg-black/50 md:hidden"
            (click)="sidebarOpen.set(false)"
          ></div>
        }
        <div
          class="w-56 shrink-0 border-r border-border max-md:absolute max-md:inset-y-0 max-md:left-0 max-md:z-40 max-md:bg-background"
          [class.max-md:hidden]="!sidebarOpen()"
        >
          <app-sidebar
            [functions]="store.sortedFunctions()"
            [selectedId]="store.selectedId()"
            [badges]="functionBadges()"
            [pagesServed]="pagesUrl() !== ''"
            [loading]="store.isLoading()"
            [demoMode]="demoMode()"
            (select)="onSelectFunction($event)"
            (create)="onCreateFunction()"
            (deleteItem)="onDeleteFunction($event)"
            (refresh)="onRefresh()"
          />
        </div>

        <!-- Editor area. Below md it scrolls: the tabs keep a floor height, so
             with the Runner and the Logs open the column grows past the screen
             instead of crushing the code to nothing. -->
        <div class="flex flex-1 flex-col overflow-hidden max-md:overflow-y-auto">
          @if (store.selectedFunction(); as fn) {
            <!-- Name field. The hint goes on the wrapper of every control the
                 demo mode closes: a disabled element receives no hover event,
                 so a title on it would never show. -->
            <div class="flex items-center border-b border-border px-4 py-2">
              <span class="flex-1" [title]="demoMode() ? DEMO_MODE_HINT : ''">
                <input
                  z-input
                  type="text"
                  placeholder="Function name"
                  [value]="localName()"
                  [disabled]="demoMode()"
                  (input)="localName.set($any($event.target).value)"
                  class="h-8 w-full text-sm"
                />
              </span>
            </div>

            <!-- How to call this function from outside. It names the saved
                 name, which is the one /invoke and /f/ answer to right now. -->
            <app-invoke-hint
              [name]="fn.name"
              [runsScript]="!fn.scriptDisabled"
              [publicUrl]="publicUrl()"
              [functionId]="fn.id"
              [hasRoute]="hasActiveRoute()"
              [demoMode]="demoMode()"
            />

            <!-- Written elsewhere over what is unsaved here. Above the other
                 banners: it is the one that asks for a decision. Outside the
                 tab panels, like them, so it shows whichever tab is open. -->
            @if (shownConflicts().length) {
              <app-remote-change-banner
                [parts]="shownConflicts()"
                (reload)="onBannerReload()"
                (keep)="remoteConflicts.set(NO_CONFLICT)"
              />
            }

            <!-- Renaming is allowed and this does not stand in its way: it says
                 what it costs, and clears itself as soon as the field is back
                 on the saved name. A creation never sees it — the record
                 already exists by the time the editor opens on it. -->
            @if (nameDirty()) {
              <div
                class="flex items-center gap-2 border-b border-yellow-500/30 bg-yellow-500/10 px-4 py-2 text-xs text-yellow-600 dark:text-yellow-500"
              >
                <z-icon zType="triangle-alert" class="h-4 w-4 shrink-0" />
                <span class="flex-1">
                  Renaming changes the invocation URL. Callers that use this function's name will
                  break — those that use its id keep working.
                </span>
              </div>
            }

            <!-- Unsaved package.json banner: outside the tab panels on purpose,
                 so it stays visible after leaving the package.json tab. -->
            @if (packageJsonDirty()) {
              <div
                class="flex items-center gap-2 border-b border-yellow-500/30 bg-yellow-500/10 px-4 py-2 text-xs text-yellow-600 dark:text-yellow-500"
              >
                <z-icon zType="triangle-alert" class="h-4 w-4 shrink-0" />
                <span class="flex-1">
                  package.json has unsaved changes. Dependencies are only installed when you save, and
                  runs execute the last saved version.
                </span>
                <button z-button zType="default" zSize="sm" (click)="save()">
                  <z-icon zType="save" class="mr-1.5 h-4 w-4" />
                  Save
                </button>
              </div>
            }

            <!-- Tabs, written here rather than taken from shared/: the vendored
                 tab group keeps its active index to itself, so the URL could
                 neither drive it nor read it. The floor height is a utility
                 here, on the wrapper: .tab-content sets its own min-height in
                 the styles block, and component styles beat any utility. -->
            <!-- Folded onto its tab bar like the Runner onto its own: the panels
                 are hidden, never destroyed, and the Runner takes the height. -->
            <div
              class="flex flex-col overflow-hidden"
              [class]="editorOpen() ? 'flex-1 max-md:min-h-[70dvh]' : 'shrink-0'"
            >
              <div class="tab-bar flex items-center border-b" [class.mb-4]="editorOpen()">
                <nav
                  role="tablist"
                  aria-label="Function"
                  class="flex min-w-0 flex-1 flex-row justify-start gap-4 overflow-auto"
                  (keydown)="onTabKeydown($event)"
                >
                  @for (t of TABS; track t.slug) {
                    <button
                      #tabButton
                      type="button"
                      role="tab"
                      [id]="'tab-' + t.slug"
                      [attr.aria-controls]="'panel-' + t.slug"
                      [attr.aria-selected]="activeTab() === t.slug"
                      [attr.tabindex]="activeTab() === t.slug ? 0 : -1"
                      class="inline-flex h-8 shrink-0 cursor-pointer select-none items-center justify-center gap-1.5 whitespace-nowrap rounded-none border border-transparent bg-clip-padding px-2.5 text-sm font-medium outline-none transition-all hover:text-foreground dark:hover:bg-muted/50 focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
                      [class.border-b-2]="activeTab() === t.slug"
                      [class.border-b-primary]="activeTab() === t.slug"
                      (click)="goToTab(t.slug)"
                    >
                      {{ t.label }}
                    </button>
                  }
                </nav>
                <!-- The two commands of the open function, on the tab bar and
                     not in a tab: they are reached from the six of them, and
                     with the tabs folded. Save, while it shows, is what says
                     that Run is about to execute something else than the
                     screen. A showcase never has anything to save and shows it
                     all the same: the button is part of what is on display. -->
                <div class="flex shrink-0 items-center gap-2 px-2">
                  <span [title]="runHint()">
                    <button
                      z-button
                      [zType]="isDirty() ? 'outline' : 'default'"
                      zSize="sm"
                      [zDisabled]="running() || saving() || fn.scriptDisabled || demoMode()"
                      (click)="run()"
                    >
                      <z-icon zType="zap" class="h-4 w-4 md:mr-1.5" />
                      <span class="max-md:sr-only">Run</span>
                    </button>
                  </span>
                  @if (isDirty() || demoMode()) {
                    <span [title]="demoMode() ? DEMO_MODE_HINT : ''">
                      <button
                        z-button
                        zType="default"
                        zSize="sm"
                        [zDisabled]="demoMode()"
                        (click)="save()"
                      >
                        <z-icon zType="save" class="h-4 w-4 md:mr-1.5" />
                        <span class="max-md:sr-only">Save</span>
                      </button>
                    </span>
                  }
                </div>
                <button
                  z-button
                  zType="ghost"
                  zSize="sm"
                  class="mr-1"
                  [attr.aria-expanded]="editorOpen()"
                  [attr.aria-label]="editorOpen() ? 'Hide editor' : 'Show editor'"
                  [title]="editorOpen() ? 'Hide editor' : 'Show editor'"
                  (click)="toggleEditor()"
                >
                  <z-icon
                    [zType]="editorOpen() ? 'chevron-up' : 'chevron-down'"
                    class="h-3.5 w-3.5"
                  />
                </button>
              </div>

              <!-- Every panel is rendered and merely hidden. Destroying them
                   would drop what was typed in the Environment tab and break
                   the isDirty() the switch confirmation aggregates by
                   viewChild. The switch below is keyed on a constant, so each
                   panel renders its own branch once and keeps it. -->
              <div class="tab-content flex-1" [hidden]="!editorOpen()">
                @for (t of TABS; track t.slug) {
                  <div
                    role="tabpanel"
                    [id]="'panel-' + t.slug"
                    [attr.aria-labelledby]="'tab-' + t.slug"
                    tabindex="0"
                    [hidden]="activeTab() !== t.slug"
                    class="outline-none focus-visible:ring-2 focus-visible:ring-primary/50"
                  >
                    @switch (t.slug) {
                      @case ('script') {
                        <div class="flex h-full flex-col">
                          <!-- Saved with Save, like the name and the script. A
                               native box: no Zard checkbox is vendored. -->
                          <div class="border-b border-border px-4 py-2">
                            <label
                              class="flex w-fit cursor-pointer items-center gap-1.5"
                              [title]="demoMode() ? DEMO_MODE_HINT : ''"
                            >
                              <input
                                type="checkbox"
                                class="h-3.5 w-3.5 accent-primary"
                                [checked]="localScriptDisabled()"
                                [disabled]="demoMode()"
                                (change)="localScriptDisabled.set($any($event.target).checked)"
                              />
                              <span class="text-xs">Disable script</span>
                            </label>
                            @if (localScriptDisabled()) {
                              <p class="mt-1 text-xs text-muted-foreground">
                                This function runs no code: it only serves the files of its public/
                                folder, through a public route. Add them in the Files tab.
                              </p>
                            }
                          </div>
                          <!-- Kept on screen, read-only: the script stays stored,
                               and turning the box off runs it again. -->
                          <div class="min-h-0 flex-1" [class.opacity-50]="localScriptDisabled()">
                            <app-code-editor
                              [content]="localScript()"
                              language="typescript"
                              [readOnly]="demoMode() || localScriptDisabled()"
                              (contentChange)="localScript.set($event)"
                            />
                          </div>
                        </div>
                      }
                      @case ('package-json') {
                        <div class="flex h-full flex-col">
                          <!-- Install state, pushed by the server as it changes. -->
                          <app-deps-status [status]="fn.depsStatus" [error]="fn.depsError" />
                          <div class="min-h-0 flex-1">
                            <app-code-editor
                              [content]="localPackageJson()"
                              language="json"
                              [readOnly]="demoMode()"
                              (contentChange)="localPackageJson.set($event)"
                            />
                          </div>
                        </div>
                      }
                      @case ('triggers') {
                        <app-triggers-editor
                          [functionId]="fn.id"
                          [functionName]="fn.name"
                          [pagesUrl]="pagesUrl()"
                          [demoMode]="demoMode()"
                          (triggerCountChange)="loadTriggerFunctions()"
                        />
                      }
                      @case ('environment') {
                        <app-env-editor [functionId]="fn.id" [demoMode]="demoMode()" />
                      }
                      @case ('files') {
                        <app-files-tab
                          [functionId]="fn.id"
                          [functionName]="fn.name"
                          [runsScript]="!fn.scriptDisabled"
                          [published]="publicUrl() !== ''"
                          [shown]="activeTab() === 'files' && editorOpen()"
                          [demoMode]="demoMode()"
                        />
                      }
                      @case ('logs') {
                        <app-log-viewer [functionId]="fn.id" />
                      }
                    }
                  </div>
                }
              </div>
            </div>

            <!-- Runner panel. 24rem: it stacks the request over the result, and
                 less would leave each of the two rows a couple of lines. Taller
                 still below md, where the request stacks into two rows of its
                 own and the column scrolls. It folds onto its own bar rather
                 than leave the page: the bar is what opens it again, and a
                 folded Runner keeps the result of its last run. Folded, the
                 panel takes the height of its bar and the tabs get the rest;
                 with the tabs folded, it is the Runner that gets the rest.
                 The logs, once a second panel here, are a tab of their own. -->
            <div class="shrink-0 border-t border-border" [class]="runnerHeight()">
              <app-runner
                [functionId]="fn.id"
                [functionName]="fn.name"
                [(body)]="localSampleBody"
                [(headers)]="localSampleHeaders"
                [open]="showRunner()"
                (openChange)="onRunnerOpenChange($event)"
                [busy]="running()"
                [demoMode]="demoMode()"
              />
            </div>
          } @else {
            <!-- Below md the list is in the closed drawer, so the invitation
                 comes with the way to it. -->
            <div class="flex flex-1 flex-col items-center justify-center gap-3 max-md:p-4">
              @if (deletedNotice()) {
                <p class="text-sm font-medium max-md:text-center">
                  The function you had open has been deleted.
                </p>
              }
              <p class="text-muted-foreground max-md:text-center">
                Select or create a function to start editing.
              </p>
              <button
                z-button
                zType="outline"
                zSize="sm"
                class="md:hidden"
                (click)="sidebarOpen.set(true)"
              >
                <z-icon zType="panel-left" class="mr-1.5 h-4 w-4" />
                Show functions
              </button>
            </div>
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
    /* These three hold the tab group up, and they live here now that the markup
       is the editor's own — they had to be global while it was built by the
       vendored tab group and carried its scope attribute. Without them the
       panel is sized by its content: a long script grows the column, and the
       tab bar, a scroll container so shrinkable to nothing, simply vanishes. */
    .tab-content {
      min-height: 0;
    }
    [role='tabpanel'] {
      height: 100%;
      overflow: auto;
    }
    .tab-bar {
      flex-shrink: 0;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EditorComponent implements OnInit {
  private readonly authService = inject(AuthService);
  private readonly triggersService = inject(TriggersService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly dialog = inject(DialogService);
  private readonly instance = inject(InstanceService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  protected readonly store = inject(FunctionsStore);

  protected readonly TABS = EDITOR_TABS;

  /**
   * A showcase: everything is on screen, nothing can be written. The page
   * reads it from the service and hands it down — the panels below stay
   * presentational.
   */
  protected readonly demoMode = this.instance.demoMode;
  protected readonly DEMO_MODE_HINT = DEMO_MODE_HINT;

  /**
   * What this box is called, empty on an instance that sets no name. Read from
   * the same service and for the same reason: the answer is in before the first
   * render, so the header never paints one wording and then another.
   */
  protected readonly instanceName = this.instance.name;

  /** The build that answers, read once signed in (cf. ngOnInit). */
  protected readonly version = this.instance.version;

  /** Where a public route publishes a function, '' when the server serves no page. */
  protected readonly pagesUrl = this.instance.pagesUrl;

  /**
   * The address bar is the source of truth: these two are the only inputs of
   * the selection and of the active tab, and applyRoute is the only writer of
   * either. One direction, so no state here can drift away from the URL.
   */
  private readonly params = toSignal(this.route.paramMap, { requireSync: true });
  private readonly routeId = computed(() => this.params().get('id'));
  private readonly routeTab = computed(() => this.params().get('tab'));

  protected readonly activeTab = signal<EditorTabSlug>(DEFAULT_EDITOR_TAB);

  /**
   * What applyRoute last acted on: what a change of id is measured against, and
   * what tells a refused switch from an accepted one. A signal rather than a
   * field because the unknown-id effect below reads it - and would otherwise
   * depend on the order the two effects happen to run in.
   */
  private readonly appliedId = signal<string | null>(null);

  /**
   * Until the list is in, an id that matches nothing means nothing: on a cold
   * load the route lands long before the functions do.
   */
  private readonly listLoaded = signal(false);

  protected readonly localName = signal('');
  protected readonly localScript = signal('');
  /** The Disable script box: a field of the record, written by Save with the script. */
  protected readonly localScriptDisabled = signal(false);
  protected readonly localPackageJson = signal('');
  /**
   * The sample call, held here like the script and for the same reason: it is a
   * field of the function, and switching function is a load. The Runner edits
   * it through a two-way binding and owns none of it — which is what makes the
   * panel follow the selection instead of trailing a function behind.
   */
  protected readonly localSampleBody = signal('');
  protected readonly localSampleHeaders = signal<HeaderRow[]>([]);
  protected readonly showRunner = signal(true);
  /**
   * The tabs unfolded, or folded onto their bar. Never both panels folded at
   * once: two bars over an empty column would leave nothing to look at, so
   * folding one unfolds the other.
   */
  protected readonly editorOpen = signal(true);
  /** Fixed with the tabs open; with them folded, the whole column. */
  protected readonly runnerHeight = computed(() => {
    if (!this.showRunner()) return '';
    return this.editorOpen() ? 'h-96 max-md:h-[36rem]' : 'min-h-96 flex-1 max-md:min-h-[36rem]';
  });
  /**
   * The sidebar as a drawer, below md only: above, the classes keep it in the
   * flow whatever this says, so no breakpoint has to be known here.
   */
  protected readonly sidebarOpen = signal(false);
  protected readonly running = signal(false);
  /** What the active triggers of each function make of it, for the sidebar. */
  protected readonly functionBadges = signal<Map<string, FunctionBadges>>(new Map());

  /**
   * The public address of the open function, or '' when nothing serves it: no
   * function open, no page served, or no active route. Read off the badges,
   * which reload after every write of the Triggers tab, so the banner follows a
   * route switched on or off without a reload.
   */
  protected readonly publicUrl = computed(() => {
    const fn = this.store.selectedFunction();
    const pages = this.pagesUrl();
    if (!fn || !pages || !this.hasActiveRoute()) return '';
    return publicPageUrl(pages, fn.name);
  });

  /** An active route on the open function, read off the same badges. */
  protected readonly hasActiveRoute = computed(() => {
    const fn = this.store.selectedFunction();
    return !!fn && !!this.functionBadges().get(fn.id)?.public;
  });

  private readonly runner = viewChild(RunnerComponent);
  // The banner relays a reload to the accounts of the page it carries.
  private readonly invokeHint = viewChild(InvokeHintComponent);
  private readonly envEditor = viewChild(EnvEditorComponent);
  // Both resolve from any tab: the tab bar hides panels, it does not destroy
  // them, so what was typed in one is still there while another is on screen.
  private readonly triggersEditor = viewChild(TriggersEditorComponent);
  // The two panels that hold no input, reached only to be reloaded.
  private readonly filesTab = viewChild(FilesTabComponent);
  private readonly logViewer = viewChild(LogViewerComponent);
  private readonly tabButtons = viewChildren<ElementRef<HTMLButtonElement>>('tabButton');

  /** Guards the sync effect below: see why it keys on the id and not the record. */
  private lastSyncedId: string | null = null;

  /**
   * What the buffers were last filled from, or last saved as: the base of the
   * three-way merge a remote change goes through. Kept apart from the store
   * record because that record also moves under the Environment tab's own save,
   * whose response carries whatever the server holds — a base moved without the
   * buffers would take a remote change for something typed here.
   */
  private bufferBase: BufferFields | null = null;

  /**
   * What a save of the editor has sent and not yet heard back about, with the
   * function it was sent for. It never becomes the base by itself: it only
   * lets the merge recognise that save's echo (cf. mergeBuffers).
   */
  private readonly inFlight = signal<{ id: string; fields: BufferFields } | null>(null);

  /**
   * The open function has a save under way, read off the one above rather than
   * kept beside it. Run waits for it: until the answer is in, the file on disk
   * may still be the previous version.
   */
  protected readonly saving = computed(() => {
    const fn = this.store.selectedFunction();
    return !!fn && this.inFlight()?.id === fn.id;
  });

  /** Why Run is closed, when it is for longer than a round trip. */
  protected readonly runHint = computed(() => {
    if (this.demoMode()) return DEMO_MODE_HINT;
    return this.store.selectedFunction()?.scriptDisabled
      ? 'The script is disabled: there is nothing to run.'
      : '';
  });

  protected readonly NO_CONFLICT: ReadonlySet<ConflictPart> = new Set();
  /** The parts a remote change collided with, until the banner is answered. */
  protected readonly remoteConflicts = signal<ReadonlySet<ConflictPart>>(this.NO_CONFLICT);
  /**
   * The parts the banner names: those still holding unsaved input. Saving a
   * part, or typing it back, settles its collision.
   */
  protected readonly shownConflicts = computed(() => {
    const raised = this.remoteConflicts();
    return CONFLICT_PARTS.filter((part) => raised.has(part) && this.partDirty(part));
  });

  /** The open function vanished from a re-read: the empty state says why it is there. */
  protected readonly deletedNotice = signal(false);

  /**
   * Isolated from isDirty because this one has no visible effect: dependencies
   * are only installed when the function is saved, so an edited package.json
   * that was never saved installs nothing at all.
   */
  protected readonly packageJsonDirty = computed(() => {
    const fn = this.store.selectedFunction();
    return !!fn && this.localPackageJson() !== fn.packageJson;
  });

  /**
   * The name field left the name the record carries. It is what the renaming
   * warning is pinned on, and it is only ever true for an existing function:
   * the editor has no unsaved-creation state, a function is written server-side
   * before it is opened, so its buffer starts on the saved name.
   */
  protected readonly nameDirty = computed(() => {
    const fn = this.store.selectedFunction();
    return !!fn && this.localName() !== fn.name;
  });

  /**
   * The sample call left what the record holds.
   *
   * A plain comparison, both sides read the same way, because the column says
   * exactly what the panel shows — no starting value is substituted for an
   * empty one. That is what makes an emptied body saveable: it differs from
   * what is stored, so Save appears, and once written it matches again.
   */
  protected readonly sampleDirty = computed(() => {
    const fn = this.store.selectedFunction();
    if (!fn) return false;
    return (
      this.localSampleBody() !== fn.sampleBody ||
      serializeHeaders(this.localSampleHeaders()) !==
        serializeHeaders(readSampleHeaders(fn.sampleHeaders))
    );
  });

  /** The script, or its Disable box, left what the record holds: the Script part. */
  private readonly scriptDirty = computed(() => {
    const fn = this.store.selectedFunction();
    return (
      !!fn &&
      (this.localScript() !== fn.script || this.localScriptDisabled() !== fn.scriptDisabled)
    );
  });

  /**
   * The screen left what the server holds, on any field Save writes: what shows
   * Save, and turns Run into an outline. The package.json is in here although
   * its banner carries a Save too: a Run with nothing beside it has to mean that
   * what runs is what is on screen, and one exception would undo that.
   *
   * The sample is in here as well, a trade taken knowingly: typing a test body
   * is enough to show Save. That is honest — something is unsaved — and it is
   * the price of the sample surviving a change of function.
   *
   * Environment lives in its own tab, with its own Save: it is not part of this.
   */
  protected readonly isDirty = computed(
    () =>
      this.nameDirty() || this.scriptDirty() || this.sampleDirty() || this.packageJsonDirty(),
  );

  constructor() {
    // A settled collision is forgotten, not merely hidden: typing in that part
    // again must not bring back a banner about a change already dealt with.
    effect(() => {
      const shown = this.shownConflicts();
      if (shown.length < untracked(this.remoteConflicts).size) {
        this.remoteConflicts.set(new Set(shown));
      }
    });

    effect(() => {
      const fn = this.store.selectedFunction();
      // Only on a change of selection. The store record is also patched by every
      // save - including the Environment tab's own - and re-filling the buffers
      // then would discard whatever was typed during the round trip.
      // They are refilled otherwise by an explicit reload (reloadOpenFunction),
      // and merged field by field by a remote change (onRemoteChange).
      if (fn?.id === this.lastSyncedId) return;
      this.lastSyncedId = fn?.id ?? null;
      this.fillBuffers(fn);
    });

    // URL -> state. Reading the parameters is all this effect tracks; what it
    // then decides depends on the buffers, and re-running on those would ask
    // for confirmation at every keystroke.
    effect(() => {
      const id = this.routeId();
      const tab = this.routeTab();
      untracked(() => this.applyRoute(id, tab));
    });

    // An id nothing answers to - a stale link, a function deleted here or
    // elsewhere - lands on the empty state rather than on a dead screen.
    //
    // Only once that id has actually been applied. A refused switch never
    // applies it, and bouncing it to /editor all the same would ask for
    // confirmation a second time on the way back.
    effect(() => {
      const id = this.routeId();
      const applied = this.appliedId();
      const loaded = this.listLoaded();
      const known = this.store.functions().some((f) => f.id === id);
      if (!id || applied !== id || !loaded || known) return;
      untracked(() => void this.router.navigate(['/editor'], { replaceUrl: true }));
    });
  }

  ngOnInit(): void {
    void this.store.loadFunctions().then(() => this.listLoaded.set(true));
    this.loadTriggerFunctions();
    // Here and not in the app initializer: the route wants a superuser session,
    // which does not exist yet when the initializer runs.
    void this.instance.loadVersion();

    // The install runs in the background for up to a minute after the save
    // answered, so the save response alone would show one frozen value; and a
    // function is also written by agents, the management API and other tabs.
    // The server pushes both — nothing here polls.
    this.destroyRef.onDestroy(this.store.startLiveSync((change) => this.onRemoteChange(change)));
  }

  /** Puts the record's fields in the buffers, discarding whatever was typed there. */
  private fillBuffers(fn: FaasboxFunction | null): void {
    this.bufferBase = fn ? bufferFieldsOf(fn) : null;
    this.localName.set(fn?.name ?? '');
    this.localScript.set(fn?.script ?? '');
    this.localScriptDisabled.set(fn?.scriptDisabled ?? false);
    this.localPackageJson.set(fn?.packageJson ?? '');
    // Straight off the record, like everything above it: the starting sample
    // was written there when the function was created, so there is nothing to
    // substitute and an empty sample is an empty sample.
    this.localSampleBody.set(fn?.sampleBody ?? '');
    this.localSampleHeaders.set(readSampleHeaders(fn?.sampleHeaders ?? ''));
  }

  /** The one spelling of an editor address, so no caller builds it by hand. */
  private tabLink(id: string | null, tab: EditorTabSlug): unknown[] {
    return id ? ['/editor', id, 'tab', tab] : ['/editor'];
  }

  /**
   * Brings the selection and the active tab in line with the URL. It is the
   * only writer of both, and the only place the switch confirmation can live:
   * the browser Back button changes the function without going through any
   * click, and canDeactivate never fires on a parameter change.
   */
  private applyRoute(id: string | null, tab: string | null): void {
    if (id !== this.appliedId() && !this.mayLeave()) {
      // Refused: put the address bar back on the function being edited, in
      // place - a refusal has no business leaving a history entry behind.
      void this.router.navigate(this.tabLink(this.appliedId(), this.activeTab()), {
        replaceUrl: true,
      });
      return;
    }

    if (id !== this.appliedId()) {
      // A banner and a notice speak of the function they were raised on.
      this.remoteConflicts.set(this.NO_CONFLICT);
      if (id) this.deletedNotice.set(false);
    }
    this.appliedId.set(id);
    this.store.selectFunction(id);

    if (!id) {
      this.activeTab.set(DEFAULT_EDITOR_TAB);
      return;
    }

    // A bare /editor/<id> and an unknown slug both land on the default tab,
    // and the address is corrected in place rather than stacked on.
    if (!isEditorTabSlug(tab)) {
      this.activeTab.set(DEFAULT_EDITOR_TAB);
      void this.router.navigate(this.tabLink(id, DEFAULT_EDITOR_TAB), { replaceUrl: true });
      return;
    }
    this.activeTab.set(tab);
  }

  /**
   * Unsaved input anywhere on the open function. The Environment and Triggers
   * tabs save themselves, so neither is part of isDirty - but losing either
   * costs just as much. Triggers especially: the panel discards its rows as soon
   * as it loads again. Switching function and reloading ask this same question.
   */
  private hasUnsavedChanges(): boolean {
    return (
      this.isDirty() ||
      (this.envEditor()?.isDirty() ?? false) ||
      (this.triggersEditor()?.isDirty() ?? false)
    );
  }

  /**
   * A function that is already gone asks nothing: its deletion was confirmed on
   * its own, and there is nothing left to go back to.
   *
   * The browser's own confirm dialog, on purpose, where every other question
   * goes through DialogService: the route effect grants or refuses the switch
   * in the same turn, so the answer has to be synchronous. The reload asks the
   * same question, and keeps the same look.
   */
  private mayLeave(): boolean {
    const previous = this.appliedId();
    if (!previous || !this.store.functions().some((f) => f.id === previous)) return true;
    return !this.hasUnsavedChanges() || confirm('You have unsaved changes. Discard and switch?');
  }

  /** A tab picked from the folded bar unfolds it: the panel is what was asked for. */
  protected goToTab(slug: EditorTabSlug): void {
    const id = this.routeId();
    if (!id) return;
    this.editorOpen.set(true);
    void this.router.navigate(this.tabLink(id, slug));
  }

  protected toggleEditor(): void {
    const open = !this.editorOpen();
    this.editorOpen.set(open);
    if (!open) this.showRunner.set(true);
  }

  protected onRunnerOpenChange(open: boolean): void {
    this.showRunner.set(open);
    if (!open) this.editorOpen.set(true);
  }

  /**
   * Arrows move the active tab, Home and End go to the ends. Without them the
   * roving tabindex would be a regression: the inactive tabs are out of the tab
   * order, so the keyboard would only ever reach the one already active.
   */
  protected onTabKeydown(event: KeyboardEvent): void {
    const count = EDITOR_TAB_SLUGS.length;
    const current = EDITOR_TAB_SLUGS.indexOf(this.activeTab());
    let next: number;
    switch (event.key) {
      case 'ArrowLeft':
        next = (current - 1 + count) % count;
        break;
      case 'ArrowRight':
        next = (current + 1) % count;
        break;
      case 'Home':
        next = 0;
        break;
      case 'End':
        next = count - 1;
        break;
      default:
        return;
    }
    event.preventDefault();
    this.goToTab(EDITOR_TAB_SLUGS[next]);
    this.tabButtons()[next]?.nativeElement.focus();
  }

  /**
   * Re-reads what the sidebar shows - the functions and their trigger markers -
   * then the open function and every one of its tabs. The first two go together:
   * a function written from the API may arrive with its triggers, and reloading
   * one without the other would show it without its mark.
   *
   * The open function is what an agent or another tab may have rewritten, and
   * nothing else ever re-reads it: every panel loads on a change of id, which a
   * reload does not make.
   *
   * Refusing to discard unsaved input still reloads the list. The question is
   * about losing what was typed, and reading the list loses nothing - it is how
   * a function created elsewhere shows up without saving first.
   */
  protected async onRefresh(): Promise<void> {
    // Asked before the round trip: it is about what is on screen now.
    const reloadOpen =
      !this.hasUnsavedChanges() ||
      confirm('You have unsaved changes. Discard them and reload this function?');
    await Promise.all([this.store.loadFunctions(), this.loadTriggerFunctions()]);
    // A list that could not be read says nothing new about the open function.
    if (!reloadOpen || this.store.error()) return;
    const fn = this.store.selectedFunction();
    // Gone since: the unknown-id effect is already taking the editor back to /editor.
    if (!fn) return;
    this.reloadOpenFunction(fn);
  }

  /**
   * The open function and every one of its tabs, as the server holds them,
   * discarding whatever was typed: the sidebar's reload once confirmed, and the
   * banner's, whose click is the consent.
   */
  private reloadOpenFunction(fn: FaasboxFunction): void {
    this.fillBuffers(fn);
    this.envEditor()?.reload();
    this.triggersEditor()?.reload();
    this.invokeHint()?.reload();
    void this.filesTab()?.reload();
    this.logViewer()?.reload();
    this.remoteConflicts.set(this.NO_CONFLICT);
  }

  protected onBannerReload(): void {
    const fn = this.store.selectedFunction();
    if (fn) this.reloadOpenFunction(fn);
  }

  /**
   * What another writer did — an agent over MCP, the management API, the
   * PocketBase admin, another tab, or this one's own saves coming back — once
   * the store has gathered a burst of events into one change. The store hands
   * changes over one at a time, waiting for this to finish.
   *
   * The list is re-read first. The function open when the change came in, gone
   * since, brings the deleted notice. Otherwise the function open *now* is the
   * one dealt with — not the one open before the round trip: a function opened
   * meanwhile filled its buffers from the record the re-read has just replaced,
   * and only the merge brings them level. Its buffers merge field by field, the
   * Files tab re-reads the disk and its two self-saving tabs re-read theirs.
   * Nothing typed is ever overwritten — a collision goes to the banner. Nothing
   * navigates either: the function and the tab stay open, which is the point of
   * the whole exercise.
   */
  private async onRemoteChange(change: RemoteChange): Promise<void> {
    const openId = this.store.selectedId();
    const wasOpen = !!this.store.selectedFunction();
    if (!(await this.store.syncFunctions(change))) return;

    // Decided here, before anything else is awaited: the unknown-id effect is
    // already taking the editor back to /editor, and once there the selection
    // is empty. So the open function counts as deleted when it has left the
    // list and the selection is still it or already nothing — not when another
    // function was opened in the meantime.
    const selected = this.store.selectedId();
    if (
      openId &&
      wasOpen &&
      (selected === openId || selected === null) &&
      !this.store.functions().some((f) => f.id === openId)
    ) {
      this.deletedNotice.set(true);
    }

    if (change.everything || change.triggerFunctionIds.size > 0) {
      await this.loadTriggerFunctions().catch((e) =>
        console.warn('faasbox: could not re-read the trigger markers', e),
      );
    }

    const fn = this.store.selectedFunction();
    if (!fn) return;
    const raised: ConflictPart[] = [];
    if (change.everything || change.functionIds.has(fn.id)) {
      raised.push(...this.mergeOpenBuffers(fn));
      // A save writes or removes the files the record carries, this editor's own
      // saves included: they come back here as an echo. Not awaited: the tab
      // keeps its readings in order, and the two below must not wait for a disk.
      // Quiet: nobody asked for it, so it must not move what is being read.
      void this.filesTab()?.reload(true);
      if ((await this.envEditor()?.sync()) === 'conflict') raised.push('Environment');
    }
    if (change.everything || change.triggerFunctionIds.has(fn.id)) {
      if ((await this.triggersEditor()?.sync()) === 'conflict') raised.push('Triggers');
    }
    // Added to what stands rather than written over it: the banner may have
    // been answered while the tabs were reading.
    if (raised.length && this.store.selectedId() === fn.id) {
      this.remoteConflicts.update((current) => new Set([...current, ...raised]));
    }
  }

  /**
   * Takes into the buffers what was written elsewhere where nothing was typed,
   * and returns the parts where both moved apart. The base moves to what the
   * server now holds in every case, so the same remote value never collides
   * twice and a Save after a collision writes the screen over it.
   */
  private mergeOpenBuffers(fn: FaasboxFunction): ConflictPart[] {
    const remote = bufferFieldsOf(fn);
    const sending = this.inFlight();
    const inFlight = sending?.id === fn.id ? sending.fields : null;
    const { merged, conflicts } = mergeBuffers(
      this.bufferBase ?? remote,
      this.localBuffers(),
      remote,
      inFlight,
    );
    this.localName.set(merged.name);
    this.localScript.set(merged.script);
    this.localScriptDisabled.set(merged.scriptDisabled);
    this.localPackageJson.set(merged.packageJson);
    this.localSampleBody.set(merged.sampleBody);
    // Rebuilt only when it moved: a fresh array would redraw the rows being typed in.
    if (merged.sampleHeaders !== serializeHeaders(this.localSampleHeaders())) {
      this.localSampleHeaders.set(readSampleHeaders(merged.sampleHeaders));
    }
    this.bufferBase = remote;
    return conflicts;
  }

  /** What is on screen, in the form the record stores it. */
  private localBuffers(): BufferFields {
    return {
      name: this.localName(),
      script: this.localScript(),
      scriptDisabled: this.localScriptDisabled(),
      packageJson: this.localPackageJson(),
      sampleBody: this.localSampleBody(),
      sampleHeaders: serializeHeaders(this.localSampleHeaders()),
    };
  }

  /** Whether a part the banner may name still holds unsaved input. */
  private partDirty(part: ConflictPart): boolean {
    switch (part) {
      case 'Name':
        return this.nameDirty();
      case 'Script':
        return this.scriptDirty();
      case 'package.json':
        return this.packageJsonDirty();
      case 'Runner sample':
        return this.sampleDirty();
      case 'Environment':
        return this.envEditor()?.isDirty() ?? false;
      case 'Triggers':
        return this.triggersEditor()?.isDirty() ?? false;
    }
  }

  protected async loadTriggerFunctions(): Promise<void> {
    const res = await firstValueFrom(this.triggersService.listAll());
    this.functionBadges.set(badgesOf(res.items));
  }

  @HostListener('window:keydown', ['$event'])
  onKeydown(event: KeyboardEvent): void {
    if ((event.ctrlKey || event.metaKey) && event.key === 's') {
      event.preventDefault();
      if (this.isDirty() && !this.demoMode()) {
        this.save();
      }
    }
  }

  protected async save(): Promise<void> {
    if (this.demoMode()) return;
    const fn = this.store.selectedFunction();
    if (!fn) return;

    const sent = this.localBuffers();
    // Its echo may be re-read before this response is back: the merge has to
    // know it for what it is, so that what is typed meanwhile stays typing.
    // The base does not move until the answer says this version is the one
    // the server holds.
    const inFlight = { id: fn.id, fields: sent };
    this.inFlight.set(inFlight);

    try {
      // The store holds the saved record, so the unsaved markers clear as soon
      // as it is patched - including the package.json banner. plainEnv is left
      // out entirely: omitting it is what tells the server to keep the secrets
      // it holds, and the Environment tab writes them on its own.
      const updated = await this.store.updateFunction(fn.id, sent);
      // Only if the store kept this version: a write made elsewhere after it
      // may already have been re-read and merged, and its base stands.
      if (this.store.selectedFunction()?.updated === updated.updated) {
        this.bufferBase = bufferFieldsOf(updated);
      }
    } catch (e) {
      // The reason lives in the response body: a name outside the naming rule
      // is refused there, and the message names both the name and the rule.
      void this.dialog.alert({
        owner: this.destroyRef,
        title: 'Failed to save',
        message: errorText(e),
      });
    } finally {
      if (this.inFlight() === inFlight) this.inFlight.set(null);
    }
  }

  /**
   * Runs what the server already holds, and saves nothing. /invoke executes the
   * file on disk, so this is the last saved version, whatever is on screen: the
   * Save beside the button is what says the two differ. A package.json saved
   * just before is covered too: the invocation waits for the install the save
   * started rather than running against stale dependencies.
   *
   * It unfolds the Runner: the result is what the click was for.
   */
  protected async run(): Promise<void> {
    if (this.running() || this.saving()) return;
    this.showRunner.set(true);
    this.running.set(true);
    try {
      await this.runner()?.execute();
    } finally {
      this.running.set(false);
    }
  }

  /**
   * The sidebar navigates instead of selecting; the effect on the route
   * parameters does the rest, confirmation included.
   *
   * It lands on the Script tab rather than carrying the open one over. The six
   * tabs are not six views of one thing, they are six parts of a function,
   * and the one that says what a function *is* is its script: arriving on
   * another function's Files listing, or on triggers belonging to something one
   * has not read yet, is arriving nowhere.
   *
   * A saved link keeps naming its tab - applyRoute reads it off the URL, and
   * this rule lives at the click site precisely so that it does not reach
   * there.
   *
   * The drawer closes here for the same reason: picking a function is what
   * the drawer was opened for. A refused switch confirmation leaves it closed
   * on the function already open, which is where the user chose to stay.
   */
  protected onSelectFunction(id: string): void {
    this.sidebarOpen.set(false);
    void this.router.navigate(this.tabLink(id, DEFAULT_EDITOR_TAB));
  }

  /**
   * The name is asked in a dialog that shows the naming rule, and a name the
   * server refuses is said under the field, which keeps what was typed: one
   * wrong letter is fixed in place rather than typed all over again.
   */
  protected async onCreateFunction(): Promise<void> {
    if (this.demoMode()) return;
    let createdId = '';
    const name = await this.dialog.prompt({
      owner: this.destroyRef,
      title: 'New function',
      label: 'Name',
      hint: 'Letters, digits and hyphens, starting and ending with a letter or a digit. 64 characters at most.',
      confirmLabel: 'Create',
      submit: async (value) => {
        try {
          createdId = (await this.store.createFunction(value)).id;
          return null;
        } catch (e) {
          return errorText(e);
        }
      },
    });
    if (name === null || !createdId) return;
    // The store does not select what it creates: opening it is a navigation
    // like any other, so the URL follows and stays the only source of truth —
    // on the script, like every other opening, which is also where the
    // example the function is created with can be read.
    this.sidebarOpen.set(false);
    void this.router.navigate(this.tabLink(createdId, DEFAULT_EDITOR_TAB));
  }

  /** The question says what goes with the function: everything it holds, its folder included. */
  protected async onDeleteFunction(id: string): Promise<void> {
    if (this.demoMode()) return;
    const fn = this.store.sortedFunctions().find((f) => f.id === id);
    if (!fn) return;
    const confirmed = await this.dialog.confirm({
      owner: this.destroyRef,
      title: `Delete "${fn.name}"?`,
      message:
        'Its triggers, its execution history, its files — a site and a local database included — and the accounts of its page go with it. This cannot be undone.',
      confirmLabel: 'Delete',
      destructive: true,
    });
    if (!confirmed) return;

    try {
      await this.store.deleteFunction(id);
    } catch (e) {
      void this.dialog.alert({
        owner: this.destroyRef,
        title: 'Failed to delete',
        message: errorText(e),
      });
    }
  }

  protected logout(): void {
    this.authService.logout();
  }
}
