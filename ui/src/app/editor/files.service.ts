import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';

import type {
  FunctionFileContent,
  FunctionFileListing,
  FunctionFileWritten,
} from '@/models/function-file.model';

const BASE_URL = '/api/faasbox/functions';

/**
 * Reads and writes what a function's directory holds on disk.
 *
 * These routes are the only ones that show what the disk carries rather than
 * what the database does — what `bun install` left behind, what a running
 * function wrote, and the files uploaded here. An uploaded file lives on that
 * disk only: it is not in the database and nothing backs it up.
 *
 * The path segment is the function id. The routes take a name just as well, but
 * the directory itself is named by the id, and asking by id is the spelling that
 * cannot be invalidated by a rename in flight.
 */
@Injectable({ providedIn: 'root' })
export class FilesService {
  private readonly http = inject(HttpClient);

  /** One level of the directory. Never recursive; an absent directory lists empty. */
  list(functionId: string, path: string) {
    return this.http.get<FunctionFileListing>(`${BASE_URL}/${functionId}/files`, {
      params: { path },
    });
  }

  /**
   * A file rendered inline. Fails with a body saying why when the file is
   * binary or past the view cap — read that body rather than the status text,
   * it is what names the reason.
   */
  read(functionId: string, path: string) {
    return this.http.get<FunctionFileContent>(`${BASE_URL}/${functionId}/files/content`, {
      params: { path },
    });
  }

  /**
   * The file itself, uncapped. It comes back through HttpClient rather than a
   * plain link because the route needs the session: a browser navigation
   * carries no Authorization header and would come back 401.
   */
  download(functionId: string, path: string) {
    return this.http.get(`${BASE_URL}/${functionId}/files/content`, {
      params: { path, download: '1' },
      responseType: 'blob',
    });
  }

  /**
   * Puts a file at the root of the directory or under `public/`, the body being
   * the file itself; the missing folders of `public/` are created. An existing
   * path is refused with `exists` unless `overwrite` is set: the caller asks
   * first, then sends again.
   */
  upload(functionId: string, path: string, file: Blob, overwrite: boolean) {
    const params: Record<string, string> = { path };
    if (overwrite) params['overwrite'] = '1';
    return this.http.put<FunctionFileWritten>(`${BASE_URL}/${functionId}/files/content`, file, {
      params,
    });
  }

  /** Deletes a file at the root of the directory or under `public/`. There is no undo. */
  remove(functionId: string, path: string) {
    return this.http.delete<void>(`${BASE_URL}/${functionId}/files/content`, {
      params: { path },
    });
  }
}
