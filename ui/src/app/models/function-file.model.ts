/**
 * One line of a function directory listing.
 *
 * `size` is carried by files and `entries` by directories, so each is optional:
 * the server leaves out the one that means nothing for that kind of entry.
 * `entries` counts one level, never a walk. `writable` marks what an upload may
 * replace and what may be deleted: files at the root, and under `public/`.
 */
export interface FunctionFileEntry {
  name: string;
  dir: boolean;
  size?: number;
  entries?: number;
  modified: string;
  writable?: boolean;
}

/** One level of a function directory. `path` is relative to the function root. */
export interface FunctionFileListing {
  path: string;
  entries: FunctionFileEntry[];
}

/** A file rendered inline: textual, and under the server's view cap. */
export interface FunctionFileContent {
  path: string;
  size: number;
  content: string;
}

/** What an upload answers with. `replaced` tells a replacement from a creation. */
export interface FunctionFileWritten {
  path: string;
  size: number;
  modified: string;
  replaced: boolean;
}

/**
 * Why the server refused. Reading answers `binary` on a NUL byte in the first
 * kilobytes, and `too large` with the size past the view cap — the download is
 * offered in both cases. Writing answers a short code (`exists`, `invalid name`,
 * `reserved name`...) and `too large` with the `limit` an upload went past.
 */
export interface FunctionFileRefusal {
  error: 'binary' | 'too large' | 'exists' | string;
  size?: number;
  limit?: number;
}
