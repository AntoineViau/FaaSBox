import type { FaasboxFunction } from '@/models/faasbox-function.model';
import { readSampleHeaders, serializeHeaders } from '@/editor/request-headers';

/**
 * What another writer changed, as the store hands it over once a burst of
 * realtime events has settled. Ids only: the events are signals, and what they
 * point at is re-read.
 */
export type RemoteChange = {
  /** Functions whose record was created, updated or deleted. */
  functionIds: ReadonlySet<string>;
  /** Functions one of whose triggers was created, updated or deleted. */
  triggerFunctionIds: ReadonlySet<string>;
  /**
   * The stream was down for a while: what was emitted meanwhile is lost, and
   * nothing says what it was about. Everything is to be re-read.
   */
  everything: boolean;
};

/** What a panel made of a re-read of what it shows. */
export type SyncOutcome = 'unchanged' | 'applied' | 'conflict';

/**
 * The parts of a function a remote change can collide with, as the banner names
 * them and in the order it lists them.
 */
export const CONFLICT_PARTS = [
  'Name',
  'Script',
  'package.json',
  'Runner sample',
  'Environment',
  'Triggers',
] as const;

export type ConflictPart = (typeof CONFLICT_PARTS)[number];

/**
 * The editor's buffers, in the form the record stores them. The headers are
 * compared serialized: that is how the record holds them, and how sampleDirty
 * already compares them.
 */
export type BufferFields = Pick<
  FaasboxFunction,
  'name' | 'script' | 'scriptDisabled' | 'packageJson' | 'sampleBody' | 'sampleHeaders'
>;

const BUFFER_FIELDS: (keyof BufferFields)[] = [
  'name',
  'script',
  'scriptDisabled',
  'packageJson',
  'sampleBody',
  'sampleHeaders',
];

/** The switch belongs to the Script part: it is set in that tab, above the code. */
const PART_OF: Record<keyof BufferFields, ConflictPart> = {
  name: 'Name',
  script: 'Script',
  scriptDisabled: 'Script',
  packageJson: 'package.json',
  sampleBody: 'Runner sample',
  sampleHeaders: 'Runner sample',
};

/**
 * The buffer fields of a record. The headers go through a read and a write so
 * that two spellings of the same list — key order, a malformed row the reader
 * drops — compare equal, as they do on screen.
 */
export function bufferFieldsOf(fn: FaasboxFunction): BufferFields {
  return {
    name: fn.name,
    script: fn.script,
    scriptDisabled: fn.scriptDisabled,
    packageJson: fn.packageJson,
    sampleBody: fn.sampleBody,
    sampleHeaders: serializeHeaders(readSampleHeaders(fn.sampleHeaders)),
  };
}

/**
 * Three versions of each buffer field: `base`, what the buffers were filled
 * from; `local`, what is on screen; `remote`, what the server holds now.
 *
 * - remote is base: nobody else touched the field, what is on screen stays;
 * - local is base: nothing was typed in it, the remote value is taken;
 * - local is remote: both sides wrote the same thing, there is nothing to do;
 * - otherwise both moved apart: what was typed stays, and the field collides.
 *
 * This is what lets the editor's own saves come back as echoes without being
 * told apart: past the response, remote is base; before it, local is remote.
 * And a change to another field than the one being typed in merges silently —
 * a rename made elsewhere while the script is being edited moves the name and
 * leaves the script alone.
 *
 * `inFlight` is what a save of this function has sent and not heard back
 * about. It only serves to recognise that save's echo: a remote value equal to
 * what was sent is measured against it, so what is typed during the round trip
 * stays typing. Any other remote value is measured against the base, and still
 * collides — a write made elsewhere is not one's own save because a save
 * happens to be under way.
 */
export function mergeBuffers(
  base: BufferFields,
  local: BufferFields,
  remote: BufferFields,
  inFlight: BufferFields | null = null,
): { merged: BufferFields; conflicts: ConflictPart[] } {
  const merged = { ...local };
  const conflicts = new Set<ConflictPart>();
  for (const field of BUFFER_FIELDS) {
    const echo = inFlight !== null && remote[field] === inFlight[field];
    const from = echo ? inFlight[field] : base[field];
    if (remote[field] === from || local[field] === remote[field]) continue;
    if (local[field] === from) {
      takeField(merged, remote, field);
      continue;
    }
    conflicts.add(PART_OF[field]);
  }
  return { merged, conflicts: [...conflicts] };
}

/**
 * Copies one field across. Generic so the field keeps its own type: indexed by
 * the union of the keys, the target would accept only what is common to a
 * string and a boolean, which is nothing.
 */
function takeField<K extends keyof BufferFields>(
  to: BufferFields,
  from: BufferFields,
  field: K,
): void {
  to[field] = from[field];
}

/**
 * What a record the store already holds becomes once the server answered
 * about it again — a re-read, or the response to a write made here.
 *
 * **An older answer loses.** A re-read that left before a save made here and
 * came back after its response, or a slow re-read overtaken by a newer one,
 * would otherwise put back a version the server no longer holds, and the
 * buffers would follow it. `updated` is PocketBase's own stamp, fixed-width,
 * so it compares as text; an equal stamp is the same version. This assumes the
 * server clock does not step back, to the millisecond.
 *
 * The dependency fields keep whatever the store holds: they only ever come
 * from the initial load and the realtime channel. A response or a re-read
 * that left the server carrying "pending" may well arrive after the channel
 * pushed "installing" past it, and applying it would walk the display
 * backwards with nothing to ever push it forward again.
 */
export function fresher(known: FaasboxFunction, latest: FaasboxFunction): FaasboxFunction {
  return latest.updated < known.updated
    ? known
    : { ...latest, depsStatus: known.depsStatus, depsError: known.depsError };
}

/** The list with `latest` in it: added when unknown, merged through fresher otherwise. */
export function withRecord(
  functions: FaasboxFunction[],
  latest: FaasboxFunction,
): FaasboxFunction[] {
  return functions.some((f) => f.id === latest.id)
    ? functions.map((f) => (f.id === latest.id ? fresher(f, latest) : f))
    : [...functions, latest];
}
