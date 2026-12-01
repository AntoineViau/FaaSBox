/**
 * The session a console hands to the sign-in page, in the fragment:
 * `/login?email=…#token=<jwt>`. A fragment reaches neither the server nor a
 * Referer.
 *
 * Read once, before the router: the fragment is removed from the address bar
 * here, whether the token turns out to be good or not, so it never enters the
 * router's state and the session-history entry the page was loaded in no
 * longer carries it. The browser's own history may still have recorded the
 * link — the token's short lifetime is the only bound on that.
 *
 * The query string is kept: `email` still fills in the form when the token is
 * refused, and `returnUrl` still says where to go once it is accepted.
 *
 * Only `/login` is read, and only the `token` parameter: any other fragment is
 * left as it is.
 */
export function takeHandedToken(): string | null {
  if (location.pathname !== '/login' || !location.hash) return null;
  const token = new URLSearchParams(location.hash.slice(1)).get('token');
  if (token === null) return null;
  history.replaceState(history.state, '', location.pathname + location.search);
  return token || null;
}
