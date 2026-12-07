import { HttpClient } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';

import type { PageAccount, PageAccountList } from '@/models/page-account.model';

const BASE_URL = '/api/faasbox/functions';

/**
 * The accounts that protect the public page of a function. A function carrying
 * at least one asks every visitor of its page for a username and a password;
 * one carrying none serves its page to anyone.
 *
 * Each call writes at once, on the management routes the superuser session goes
 * through — there is no Save to wait for. The path segment is the function id,
 * the spelling a rename in flight cannot invalidate.
 */
@Injectable({ providedIn: 'root' })
export class PageAccountsService {
  private readonly http = inject(HttpClient);

  list(functionId: string) {
    return this.http.get<PageAccountList>(`${BASE_URL}/${functionId}/page-accounts`);
  }

  /** Adds an account, or replaces the password of the account of that name. */
  set(functionId: string, username: string, password: string) {
    return this.http.put<PageAccount>(`${BASE_URL}/${functionId}/page-accounts`, {
      username,
      password,
    });
  }

  /**
   * Deletes an account. The last one gone, the page is open to anyone again.
   *
   * The name is encoded by hand rather than through `params`: Angular's codec
   * decodes `;`, `+` and a few others back after encoding them, and the server
   * drops a query pair carrying a raw `;`. A name is free, so a name with one is
   * legitimate, and it would arrive as "missing username".
   */
  remove(functionId: string, username: string) {
    return this.http.delete<void>(
      `${BASE_URL}/${functionId}/page-accounts?username=${encodeURIComponent(username)}`,
    );
  }
}
