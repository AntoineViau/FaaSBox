import { HttpErrorResponse } from '@angular/common/http';
import { computed, inject } from '@angular/core';
import { patchState, signalStore, withComputed, withMethods, withState } from '@ngrx/signals';
import { firstValueFrom } from 'rxjs';

import type { DepsStateMessage, FaasboxFunction } from '@/models/faasbox-function.model';
import { FunctionsService } from '@/editor/functions.service';
import { fresher, type RemoteChange, withRecord } from '@/editor/remote-change';
import { defaultBody, defaultHeaders, serializeHeaders } from '@/editor/request-headers';

/**
 * How long the change feed waits for quiet before handing a burst over. An
 * agent writing a function and its triggers in one transaction emits one event
 * per record; they are one change, and re-reading once is what they deserve.
 */
const REMOTE_CHANGE_QUIET_MS = 300;

type FunctionsState = {
  functions: FaasboxFunction[];
  selectedId: string | null;
  isLoading: boolean;
  error: string | null;
};

const initialState: FunctionsState = {
  functions: [],
  selectedId: null,
  isLoading: false,
  error: null,
};

export const FunctionsStore = signalStore(
  { providedIn: 'root' },
  withState(initialState),
  withComputed(({ functions, selectedId }) => ({
    selectedFunction: computed(() => {
      const id = selectedId();
      return id ? (functions().find((f) => f.id === id) ?? null) : null;
    }),
    /**
     * The order the sidebar shows, and the only one there is: the name is
     * encrypted at rest, so the server settles nothing. This sort was already
     * what the list was displayed in — it merely stopped being a second opinion.
     */
    sortedFunctions: computed(() =>
      functions()
        .slice()
        .sort((a, b) => a.name.localeCompare(b.name)),
    ),
  })),
  withMethods((store, functionsService = inject(FunctionsService)) => {
    /**
     * Writes the two dependency fields on one function and nothing else. The
     * event carries only those two, and replacing the whole record with it would
     * discard a script or a package.json the store holds fresher.
     *
     * The match is on the record id, and on nothing else. A save that renames
     * publishes its state under the new name before the response carrying that
     * name gets back here, so matching on the name loses those messages — and
     * when the same save empties package.json, the lost message is the only one
     * there will ever be, leaving a stale state on screen. Every writer on the
     * server holds the id, so there is no message left for a fallback to catch.
     */
    const applyDepsState = (state: DepsStateMessage): void => {
      patchState(store, {
        functions: store
          .functions()
          .map((f) =>
            f.id === state.functionId
              ? { ...f, depsStatus: state.depsStatus, depsError: state.depsError }
              : f,
          ),
      });
    };

    /** One function as the server holds it now, or null when it is gone. */
    const readOne = async (id: string): Promise<FaasboxFunction | null> => {
      try {
        return await firstValueFrom(functionsService.get(id));
      } catch (e) {
        if (e instanceof HttpErrorResponse && e.status === 404) return null;
        throw e;
      }
    };

    /**
     * Puts the re-read records in the list: a gone one leaves it, the others go
     * through withRecord. The list is read *after* the round trip, so whatever
     * landed meanwhile is kept.
     */
    const mergeRecords = (ids: string[], fresh: (FaasboxFunction | null)[]): void => {
      let functions = store.functions();
      ids.forEach((id, i) => {
        const latest = fresh[i];
        functions = latest ? withRecord(functions, latest) : functions.filter((f) => f.id !== id);
      });
      patchState(store, { functions });
    };

    return {
      applyDepsState,

      /**
       * Re-reads what a remote change points at, in the background: neither
       * isLoading nor error moves, since either would blank or freeze a list
       * that is still right as far as anyone knows. Returns false when nothing
       * could be read, the list left as it was.
       *
       * After a reconnection the whole list is read again, dependency fields
       * included: what was pushed during the gap is lost, and a stale
       * "installing" would otherwise stay on screen with nothing to ever lift
       * it. A record the store holds in a newer version is kept all the same.
       * Otherwise only the records named are read, by id.
       */
      async syncFunctions(change: RemoteChange): Promise<boolean> {
        try {
          if (change.everything) {
            const res = await firstValueFrom(functionsService.list());
            const known = new Map(store.functions().map((f) => [f.id, f]));
            patchState(store, {
              functions: res.items.map((latest) => {
                const held = known.get(latest.id);
                return held && latest.updated < held.updated ? held : latest;
              }),
            });
            return true;
          }
          const ids = [...change.functionIds];
          if (ids.length === 0) return true;
          mergeRecords(ids, await Promise.all(ids.map(readOne)));
          return true;
        } catch (e) {
          // Kept visible: a feed that silently stops applying is a live display
          // that has become a fiction.
          console.warn('faasbox: could not re-read the changed functions', e);
          return false;
        }
      },

      /**
       * Opens the change feed and returns the function that closes it. Install
       * states land in the store as they arrive. Writes to functions and
       * triggers are gathered until the feed has been quiet for a moment, then
       * handed to `onChange` as one change — which re-reads through
       * syncFunctions, since it has to see the open function before and after.
       *
       * **One change is handled at a time.** Two handled side by side could
       * finish in the wrong order — the older re-read applied last, the panels
       * re-reading over each other — and nothing would come to correct it.
       * Signals arriving meanwhile wait, gathered, and go out as the next
       * change once the current one is done.
       */
      startLiveSync(onChange: (change: RemoteChange) => Promise<void>): () => void {
        let functionIds = new Set<string>();
        let triggerFunctionIds = new Set<string>();
        let everything = false;
        let timer: ReturnType<typeof setTimeout> | null = null;
        let handling = false;
        let closed = false;

        const pending = () => functionIds.size > 0 || triggerFunctionIds.size > 0 || everything;
        const flush = () => {
          timer = null;
          // The change in hand calls back here when it is done.
          if (handling || closed) return;
          const change: RemoteChange = { functionIds, triggerFunctionIds, everything };
          functionIds = new Set();
          triggerFunctionIds = new Set();
          everything = false;
          handling = true;
          onChange(change)
            .catch((e) => console.warn('faasbox: could not apply a remote change', e))
            .finally(() => {
              handling = false;
              if (pending()) settle();
            });
        };
        const settle = () => {
          if (timer !== null) clearTimeout(timer);
          timer = setTimeout(flush, REMOTE_CHANGE_QUIET_MS);
        };

        const close = functionsService.subscribeChanges({
          onDepsState: applyDepsState,
          onFunctionChanged: (id) => {
            functionIds.add(id);
            settle();
          },
          onTriggerChanged: (id) => {
            triggerFunctionIds.add(id);
            settle();
          },
          onReconnect: () => {
            everything = true;
            settle();
          },
        });

        return () => {
          closed = true;
          if (timer !== null) clearTimeout(timer);
          close();
        };
      },

      async loadFunctions(): Promise<void> {
        patchState(store, { isLoading: true, error: null });
        try {
          const res = await firstValueFrom(functionsService.list());
          patchState(store, { functions: res.items, isLoading: false });
        } catch (e) {
          patchState(store, { isLoading: false, error: (e as Error).message });
        }
      },

      selectFunction(id: string | null): void {
        patchState(store, { selectedId: id });
      },

      async createFunction(name: string): Promise<FaasboxFunction> {
        // The template is the first thing anyone reads about the contract, so it
        // shows the whole of it at once: the body, a header, a secret and the
        // trigger, one variable each, gathered into the answer on the last line.
        // It runs as it stands — the Runner starts on a body and a header that
        // feed it, and the function is created with the variable it reads.
        const defaultScript = `// The whole call arrives on stdin, in a single envelope.
const req = JSON.parse(await Bun.stdin.text());
const body = JSON.parse(req.body || "{}");

const visitor = body.name;
const header = req.headers?.["x-header-name"]; // header names are lowercased
const secret = process.env.SECRET; // see Environment tab — returning it puts it in the logs
const trigger = req.trigger; // "http", "route", "cron", "startup" or "mcp"

console.log(JSON.stringify({ message: "Hello from ${name}!", visitor, header, secret, trigger }));
`;
        const created = await firstValueFrom(
          // The demo variable ships with the function so the template runs on the
          // first click rather than reading undefined. Its value is a stand-in,
          // and it deletes like any other, from the Environment tab.
          functionsService.create({
            name,
            script: defaultScript,
            packageJson: '',
            // The sample call is written here, like the script, and for the
            // same reason: what the panel shows has to be what the record
            // holds. Left to a fallback on an empty column, an emptied body
            // would be indistinguishable from one nobody ever typed, and could
            // never be saved empty.
            sampleBody: defaultBody(),
            sampleHeaders: serializeHeaders(defaultHeaders()),
            plainEnv: { SECRET: 'a-secret-value' },
          }),
        );
        // The selection is not touched here: it belongs to the URL, and the
        // editor navigates to the new function so the address bar follows.
        // Merged rather than appended: the echo of this very creation may have
        // been re-read and listed before this response came back.
        patchState(store, { functions: withRecord(store.functions(), created) });
        return created;
      },

      async updateFunction(
        id: string,
        data: Partial<
          Pick<
            FaasboxFunction,
            'name' | 'script' | 'scriptDisabled' | 'packageJson' | 'sampleBody' | 'sampleHeaders'
          > & {
            plainEnv?: Record<string, string>;
          }
        >,
      ): Promise<FaasboxFunction> {
        const updated = await firstValueFrom(functionsService.update(id, data));
        patchState(store, {
          // Through fresher, for both of its rules. The install is scheduled
          // synchronously by the save hook, so this response left the server
          // carrying "pending" — and the channel has very likely pushed
          // "installing" past it before this promise settled. And a re-read of
          // a write made elsewhere after this one may already be in the store.
          // Mapped, never added: a function deleted meanwhile stays deleted.
          functions: store.functions().map((f) => (f.id === id ? fresher(f, updated) : f)),
        });
        return updated;
      },

      async deleteFunction(id: string): Promise<void> {
        await firstValueFrom(functionsService.delete(id));
        // The selection is not cleared here: it belongs to the URL, and clearing
        // it would be redundant anyway - selectedFunction resolves to null as
        // soon as the record leaves the list, and the editor navigates back to
        // the empty state on an id nothing answers to.
        patchState(store, { functions: store.functions().filter((f) => f.id !== id) });
      },
    };
  }),
);
