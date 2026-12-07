/**
 * One account of a public page: the name a visitor signs in with on `/f/`.
 * Never its password — the server keeps a hash and gives nothing back. Dates
 * are RFC3339 UTC.
 */
export interface PageAccount {
  username: string;
  created: string;
  updated: string;
}

/** The accounts of one function, sorted by name. Empty means an open page. */
export interface PageAccountList {
  accounts: PageAccount[];
  count: number;
}
