import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';

import type {
  DepsStateMessage,
  FaasboxFunction,
  FaasboxFunctionListResponse,
} from '@/models/faasbox-function.model';
import type { InvocationResult } from '@/models/invocation-result.model';
import { RealtimeService } from '@/editor/realtime.service';

const BASE_URL = '/api/collections/faasbox_functions/records';

/**
 * The fields the editor consumes, spelled out once for the list and for the
 * single record re-read after a change: what one of them returns, the other
 * must too, or a re-read record would lose a field the list had.
 */
const FUNCTION_FIELDS =
  'id,name,script,scriptDisabled,packageJson,sampleBody,sampleHeaders,depsStatus,depsError,created,updated';

/** Server-side subscription name carrying dependency installation states. */
const DEPS_TOPIC = 'faasbox_deps';

/**
 * A subscription to every record of a collection, cut down to the fields
 * named. PocketBase reads the options off the subscription name and sends each
 * event under that very name, options included, so the listener registered on
 * the same string receives it.
 *
 * The events are signals, never data: they say which record moved, and the
 * editor re-reads it. Asking for ids only keeps the lockfile and the encrypted
 * secrets off the wire, for the reason list() enumerates its fields.
 */
function recordsTopic(collection: string, fields: string): string {
  return `${collection}/*?options=${encodeURIComponent(JSON.stringify({ query: { fields } }))}`;
}

const FUNCTIONS_TOPIC = recordsTopic('faasbox_functions', 'id');
/** The relation is what the editor needs: which function's triggers moved. */
const TRIGGERS_TOPIC = recordsTopic('faasbox_triggers', 'id,function');

/** What the change feed hands over, one callback per kind of event. */
export interface FunctionChangeHandlers {
  onDepsState: (state: DepsStateMessage) => void;
  /** A function record was created, updated or deleted. */
  onFunctionChanged: (functionId: string) => void;
  /** A trigger of this function was created, updated or deleted. */
  onTriggerChanged: (functionId: string) => void;
  /** The stream came back: whatever was emitted meanwhile is lost. */
  onReconnect: () => void;
}

/**
 * The sample call, as the two write paths take it. Optional on both: nothing
 * substitutes a starting value for an absent one, so a function created without
 * a sample simply has none.
 */
type FunctionSample = Partial<Pick<FaasboxFunction, 'sampleBody' | 'sampleHeaders'>>;

@Injectable({ providedIn: 'root' })
export class FunctionsService {
  private readonly http = inject(HttpClient);
  private readonly realtime = inject(RealtimeService);

  /**
   * Every function, with the fields the editor consumes spelled out. The store
   * calls this on load *and* on every realtime reconnection, so pulling the whole
   * collection would ship each function's lockfile down the wire on every resumed
   * connection — a payload nobody looks at. get() asks for the same fields, and
   * runs after every change to a function, the editor's own saves included. Spelling out what we want also drops
   * `env` and `plainEnv`: the Environment tab reads the secrets through its own
   * route.
   *
   * `sampleBody` and `sampleHeaders` are asked for because the Runner has to
   * show them the moment a function is opened, and they are capped small
   * server-side for this very reason: what rides in this response rides in it
   * again on every resumed connection.
   *
   * The cost of enumerating is that a field added later stays absent here until
   * someone adds it. PocketBase offers no exclusion, and the alternative is
   * paying for the lockfiles. `nameHash` is deliberately not asked for: it is a
   * fingerprint the server looks rows up by, and nothing on screen has any use
   * for it.
   *
   * **No sort is asked for.** The name is encrypted at rest, so a SQL sort would
   * order ciphertext — which is to say noise, and no choice of cipher fixes
   * that. The order is settled by each caller once the list is in hand, on the
   * plaintext the server decrypted for the response. The list is capped and
   * fully loaded, so it costs nothing.
   */
  list() {
    return this.http.get<FaasboxFunctionListResponse>(BASE_URL, {
      params: {
        perPage: '200',
        fields: FUNCTION_FIELDS,
      },
    });
  }

  /** One function, with the same fields as list(): what a change signal re-reads. */
  get(id: string) {
    return this.http.get<FaasboxFunction>(`${BASE_URL}/${id}`, {
      params: { fields: FUNCTION_FIELDS },
    });
  }

  create(data: Pick<FaasboxFunction, 'name' | 'script' | 'packageJson'> & FunctionSample & { plainEnv?: Record<string, string> }) {
    return this.http.post<FaasboxFunction>(BASE_URL, data);
  }

  update(
    id: string,
    data: Partial<
      Pick<FaasboxFunction, 'name' | 'script' | 'scriptDisabled' | 'packageJson'> &
        FunctionSample & { plainEnv?: Record<string, string> }
    >,
  ) {
    return this.http.patch<FaasboxFunction>(`${BASE_URL}/${id}`, data);
  }

  delete(id: string) {
    return this.http.delete<void>(`${BASE_URL}/${id}`);
  }

  /**
   * Invokes through the very route an outside caller uses, carrying the body
   * and the headers it was given.
   *
   * The body is a **string** and travels as one: handing an object over would
   * have HttpClient serialise it, and what the function received would be a
   * document nobody wrote — which no signature computed over the original
   * bytes would survive. The server builds the envelope around it, exactly as
   * it does for a webhook arriving from outside.
   */
  invoke(name: string, body: string, headers: Record<string, string>) {
    return this.http.post<InvocationResult>(`/invoke/${name}`, body, { headers });
  }

  /**
   * Decrypted secrets of a function. Superuser only, and the only way to read
   * them back. The segment is the id: the route takes either spelling, and the
   * id is the one a rename in flight cannot invalidate.
   */
  getEnv(functionId: string) {
    return this.http.get<Record<string, string>>(`/api/faasbox/functions/${functionId}/env`);
  }

  /**
   * Streams what changes on the functions: their dependency install states,
   * and every write to a function or to one of its triggers, whoever made it —
   * an agent over MCP, the management API, the PocketBase admin, another tab,
   * or this one.
   *
   * **One connection for the three.** Every connect() opens its own stream, and
   * over HTTP/1.1 a browser allows six connections per origin, all tabs
   * together: a third stream per editor tab would saturate that from the second
   * tab on. The triggers ride here rather than in TriggersService for the same
   * reason — the topics of one stream have to be named in one place.
   *
   * The collection subscriptions are guarded by the collections' own rules,
   * which are unset: only a superuser session receives anything.
   */
  subscribeChanges(handlers: FunctionChangeHandlers): () => void {
    return this.realtime.connect({
      topics: [DEPS_TOPIC, FUNCTIONS_TOPIC, TRIGGERS_TOPIC],
      onMessage: (topic, data) => {
        if (topic === DEPS_TOPIC) {
          handlers.onDepsState(data as DepsStateMessage);
          return;
        }
        // The action is not read: a re-read says whether the record still
        // exists, and cannot be fooled by events arriving out of order.
        const record = (data as { record?: { id?: string; function?: string } }).record;
        if (topic === FUNCTIONS_TOPIC && record?.id) handlers.onFunctionChanged(record.id);
        if (topic === TRIGGERS_TOPIC && record?.function)
          handlers.onTriggerChanged(record.function);
      },
      onReconnect: handlers.onReconnect,
    });
  }
}
