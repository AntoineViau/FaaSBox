# 06 - API Keys & Security

FaaSBox is designed with security as a top priority. This guide explains how to manage access and how the underlying security model works.

## The Trust Boundary

Everything below assumes one thing: **the person running the instance is the person who writes its functions.** Their code is trusted by construction — FaaSBox exists to execute it. The boundary the platform defends is the *external caller*, not the function.

That is why the protections here are about who may invoke a function and what leaves the process, not about what the function itself is allowed to do. A function can read files, open outbound connections, and burn CPU; that is the product, not a hole in it.

**One road crosses that boundary without a key, and only because you open it.** A function with a [public route](05-triggers.md#public-route) answers anyone at `/f/{idOrName}`, and every file of its `public/` folder can be read by anyone under that address: **the whole folder is public**, whether or not a page links to a file, so keep secrets, databases and source files out of it. Nothing outside `public/` is ever served there, and neither is a name starting with a dot. That road lives on a host of its own, `FAASBOX_PAGES_URL`, and never beside the Editor: the Editor keeps your session in the browser's local storage, and a page served from the same origin — a single unescaped parameter in it — could read it. On the pages host nothing else answers, and on every other host `/f/` does not. See [Serving public pages](10-deployment.md#serving-public-pages). What the function writes on that road is then yours to make safe for its visitors: escape what you echo.

Found a hole on the other side of that boundary? **Do not open a public issue.** [SECURITY.md](../SECURITY.md) has the private reporting channel, the expected response time, and the full in-scope / out-of-scope list.

## Two Ways to Prove Who You Are

There are two credentials on this instance, and they are not interchangeable.

| | An API key | An OAuth token |
|---|---|---|
| How you get one | you create it and copy the value | an agent asks, you click **Authorize** |
| Where it lives | wherever you paste it | in the agent's own storage |
| Where it works | every FaaS endpoint | [`/mcp`](13-ai-agents.md) only |
| Reach | a scope you choose, and `canManage` if you tick it | everything, always |
| How long | forever, or the expiry you set | ninety days, renewed on use |
| How you end it | uncheck **Active**, or delete the key | **Revoke** on the AI Agent page |
| Where you manage it | the **API keys** page | the **AI Agent** page |

**A token does not restrict.** There is no selector on the consent screen: authorizing an agent grants it every function of the instance, read and write, exactly as an unscoped key carrying `canManage` would. The screen says so in words before you click. Everything under [Management Keys](#management-keys) about what that costs applies unchanged.

What a token buys you instead is that **no secret is ever pasted anywhere**, that it dies on its own after ninety days, and that renewing it is how a stolen copy announces itself — presenting a token that has already been rotated kills the whole authorization.

Tokens only exist if `FAASBOX_PUBLIC_URL` is set. Without it, the key is the only credential there is.

## API Key Management

Access to all FaaS endpoints (except `/health`, the [agent guide](09-api-reference.md#15-agent-guide) at `/llms.txt`, and the public route of a function you published) is restricted by API keys.

### Creating a Key

Two paths, one result. Both go through the same endpoint — the editor simply calls it for you — and both reveal the raw value exactly once.

**From the editor.** Sign in, click **API keys** at the top of the left sidebar — it is there from the first visit, whether or not you have written a function yet — then fill the creation form:

1.  A **Name**, for your own reference. Required.
2.  A **Scope**: either *All functions*, or a selection among the functions that exist on the instance.
3.  **Can manage functions**, off by default. See [Management Keys](#management-keys) below before ticking it.
4.  An optional **Expiration** date. The key stays valid through the end of that day (UTC). Ticking the management box fills it in with a date 30 days out, if you have not typed one — a proposal, which you can change or clear.

The key is then revealed once, with a copy button and a warning. Dismiss the panel or leave the page and the value is gone for good.

The picker shows you names and records **ids** — see the next section for why. It always writes a well-formed list, `["*"]` when you pick *All functions*, so it cannot produce the malformed scope described below. Typing the field by hand in the admin UI can.

**From the API.** `POST /api/faasbox/keys`, superuser auth required:

```bash
curl -X POST http://localhost:8080/api/faasbox/keys \
  -H "Authorization: $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"my-app","allowedFunctions":["k9m2xq7p4wz1n3v"],"expiresAt":"2026-12-31T23:59:59Z"}'
```

`allowedFunctions`, `expiresAt` and `canManage` are all optional. An empty or absent `allowedFunctions` means the key can invoke any function; an absent `expiresAt` means it never expires; an absent `canManage` means invoke-only. `expiresAt` is a date string — RFC3339 (`2026-12-31T23:59:59Z`) or a plain `2026-12-31`, which lands at midnight UTC. A value that cannot be parsed is rejected with `400`: it is never silently dropped, since that would turn a key you meant to bound into a perpetual one.

### Management Keys

A key has two independent dimensions of authority. The **scope** says *which* functions it reaches. The **`canManage`** flag says *what it may do* with them:

| `canManage` | What the key can do |
|-------------|---------------------|
| Absent or `false` | Invoke functions and list them. This is what every key could do before the flag existed. |
| `true` | The above, plus create, replace and delete functions, read their execution history, read, upload and delete the files in their folders, add, replace and delete the accounts that protect their public pages, and open an [MCP session](13-ai-agents.md) that does all of it — see [09 - API Reference](09-api-reference.md). |

**Read that second row again before you tick the box.** Replacing a function means writing the code this server executes. A leaked invocation key lets someone call what you already wrote; a leaked management key lets them write anything and have it run, with your secrets in its environment and your network within reach. The two are not on the same scale, and the flag is off by default for that reason.

Three things follow:

- **Give a management key an expiration.** The creation form proposes one; the API does not, so pass `expiresAt` yourself.
- **Scope it if you can.** A management key restricted to named functions replaces and deletes those, and **creates nothing** — creation needs an unrestricted key, since there is no name yet to weigh against a scope. If a robot only maintains one function, a scoped key is the right shape.
- **The flag does not grant secrets.** A management key can *write* environment variables, never read them back: `GET /api/faasbox/functions/{idOrName}/env` stays superuser-only. Writing them is part of deploying a function; reading them is not.

Creating keys is not part of it either — `POST /api/faasbox/keys` remains superuser-only, so a management key cannot mint itself a better one.

The second point deserves a warning of its own when the holder is an **AI agent**: an agent that has to *create* functions needs an unrestricted key, so it reaches every function of the instance. Authorizing one through the browser instead spares you the pasted key but not the reach — a token grants the same thing. Read [13 - AI Agents](13-ai-agents.md) before you hand out either.

```bash
curl -X POST http://localhost:8080/api/faasbox/keys \
  -H "Authorization: $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"deploy-bot","canManage":true,"expiresAt":"2026-12-31T23:59:59Z"}'
```

### Function Scope

A scope is a list of function **ids** — the values `GET /functions` returns, not the names you read in the editor.

**Why ids.** A name is a field you can edit. When the scope was written in names, renaming `echo` to `echo-v2` silently stopped the key from granting it — and if you later created a *new* function called `echo`, the old key started granting that one instead. Neither event produced any signal: the scope was a list of strings that happened to match, never a reference. With ids, renaming a function changes nothing about who may invoke it, which is the only sane reading of "this key may call that function".

The picker on the **API keys** page does the translation for you: it lists names, it stores ids, and it keeps showing the current name of every function a key grants. An id that no longer matches any function is shown as-is — that is a dangling grant, and seeing it is the only way it ever gets cleaned up.

The `allowedFunctions` field has three states, not two:

| Field | Meaning |
|-------|---------|
| Absent, `null`, or `[]` | No restriction — the key invokes any function. |
| A list of ids, e.g. `["k9m2xq7p4wz1n3v"]` | Only those functions. `["*"]` means all of them. |
| Anything else | **The key is denied**, on every invocation. |

The third case matters if you ever edit a key by hand in the admin UI. A value that is valid JSON but is not a list of strings — an object, a bare string, a list of numbers — cannot be interpreted as a scope. FaaSBox refuses the request with `403` rather than assuming the key is unrestricted, and logs the failure at `Error` level with the key's name so you can find it. A restriction that cannot be read is never treated as an absence of restriction.

A scope written in **names** is not malformed, just wrong: it is a well-formed list that matches no id, so the key grants nothing and `GET /functions` comes back empty. That is the safe direction to fail in, but it is worth recognising if you scripted key creation before this rule existed.

#### The Scope Also Filters the Listing

`GET /functions` returns only the functions within the scope of the presented key. A key scoped to one function sees that one alone, and `count` reflects that filtered list. Without this, any valid key would learn the name, id and invocation URL of every function on the instance — the restriction would apply to calling them but not to discovering them.

A superuser session is unrestricted and sees the full list.

**What this does not do: hide that a function exists.** `POST /invoke/{idOrName}` on a function outside your scope still answers `403` and names it, rather than pretending it is not there with a `404`. That is deliberate. Turning the refusal into a `404` would make a legitimate integration painful to debug — you could no longer tell a typo from a missing grant — and it would buy little, since a caller can probe names one at a time either way. FaaSBox treats the *inventory* as worth withholding and the *existence of one named function* as not a secret. If your threat model needs the stronger property, the scope filter is not enough on its own.

A restricted key does get `403` — not `404` — for a segment that designates nothing at all. Otherwise the two codes together would answer "does this name exist?" for every guess, which is exactly the inventory the filter above withholds.

### Key Storage (Hashing)
When a key is generated:
- A random 40-character string is created (prefixed with `fbx_`).
- The server calculates the **SHA-256 hash** of this key.
- **Only the hash is stored in the database.**
- The raw key is returned to you **once**. 

> 🔒 **Security Note**: This means that even if someone gets access to your database, they cannot use the stored hashes to invoke your functions. They would need the original raw key.

The hash stays a hash and is never encrypted, for exactly that reason: encrypting it would turn the database plus the encryption key back into a working credential. What *is* encrypted on a key record is its **label** and its **visible prefix** — the two things that identify it on screen.

### Revocation

From the editor's **API keys** page, each key carries an **Active** checkbox and a delete button — unchecking one disables the key, deleting one removes it. A key that can manage functions is labelled as such next to its name, so the page shows you what you are about to keep. The same two operations are available by hand in the `faasbox_api_keys` collection (`active = false`, or delete the record). Either way, the change takes effect on the next request: nothing is cached.

The page also lets you narrow or widen the scope of a key that already exists, which is the cheap way to apply least privilege after the fact.

Deleting a **function** does not touch the keys scoped to it: their list keeps an id that now designates nothing, which grants nothing. Tidying it is a matter of hygiene, not of security.

**Agents are revoked elsewhere.** An authorized agent holds no key and does not appear on this page: it is listed, with its dates and its **Revoke** button, on the **AI Agent** page. Revoking one takes effect on its next call, same as here.

---

## What Is Encrypted at Rest

Your database file is what gets backed up, replicated to S3 and restored on another machine. FaaSBox encrypts what you put in it, column by column, with `FAASBOX_ENCRYPTION_KEY`.

**Encrypted**: the name of each function, its code, its `package.json` and lockfile, the output of its dependency install, the name, schedule and payload of each trigger, the `stdout`, `stderr` and request payload of every execution, the label and visible prefix of each API key, and the name, identifier and redirect URLs of each authorized agent — on top of the [environment variables](04-environment-variables.md) that were already encrypted.

**Not encrypted**, and on purpose:

- **Credential hashes** — the SHA-256 of an API key, the token fingerprints of an agent, the bcrypt hash of a [page account](05-triggers.md#protecting-the-page-with-accounts)'s password. Encrypting one would make the database plus the key hand back a usable credential. The username of a page account is encrypted like the rest.
- **Two lookup fingerprints** — see below.
- **The shape of your instance** — how many functions, when they were created and changed, how many times each ran, with what status, duration and exit code, and roughly how big each encrypted value is. Column-level encryption does not go below that. If that floor matters to you, encrypt the backup itself.

**Two columns the server looks up by value are encrypted anyway**: the name of a function, which every `/invoke/{name}` call resolves, and the identifier of an authorized agent. No ciphertext survives a `WHERE` clause on its own — so each carries a **keyed fingerprint** in a column beside it, and that is what the server searches and what keeps two functions from sharing a name.

The fingerprint is a keyed one, not a plain hash, and that distinction is the whole point. Function names are short and guessable — `webhook`, `send-email`, `daily-report` — so a plain hash of one would fall to a dictionary in seconds from a stolen database, handing back exactly what encrypting the column removed. The key that computes the fingerprint is `FAASBOX_ENCRYPTION_KEY`, which is not in the database: **keep it out of your backups and the fingerprints stay meaningless; ship it alongside them and they become guessable again.** What a fingerprint does reveal, always, is that two identical values are identical — that is the price of being able to find a row at all.

> ⛔ **Losing the key now costs you the instance, not just its secrets.** Before, a lost key meant unreadable environment variables and nothing else; your code, history and triggers stayed. Now a database written under a key you no longer have cannot be opened at all — and the server will not even start. Keep a copy of the key somewhere other than the machine that runs FaaSBox, and treat it as part of the backup.

Two practical consequences: there is **no full-text search** over function code or logs, and none can be added without reopening this decision. And the editor reads these values in the clear because the server decrypts them for its responses — a database opened directly with an SQLite client shows base64.

**One file is not covered: the request log.** PocketBase keeps its own log of HTTP requests in a second SQLite file beside the database, `auxiliary.db` — the one behind the `Logs` section of the admin UI, which is not your execution history. It is neither encrypted nor replicated, so it never travels with your backup. On the machine that runs FaaSBox, though, it holds each request line as it was received — static files excepted, the Editor's and those of a `public/` folder —, `/invoke/{name}` URLs included, which names the function that the database itself keeps encrypted. Encryption at rest protects the copy that **leaves** the machine; it does not protect the disk of a running instance, where `FAASBOX_ENCRYPTION_KEY` sits in the process environment anyway. If that matters to you, shorten its retention in the admin UI: open `Logs`, then the `Logs settings` button, and lower `Max days retention` — it defaults to five days, and `0` turns the request log off altogether.

---

## Security Layers

### 1. Request Validation
- **Method**: Functions only respond to `POST` requests.
- **Body Size**: Requests larger than 1 MB are rejected with a `413 Payload Too Large` error. Configurable via `FAASBOX_MAX_BODY_SIZE`.
- **Header**: The `X-API-Key` header is mandatory, on every route but `/mcp` — which also takes an `Authorization: Bearer` token.

### 2. Runtime Isolation
Every function call spawns a new **Bun subprocess**. This ensures:
- **No Shared Memory**: One function cannot access another function's variables or memory.
- **Crash Protection**: If a function crashes or enters an infinite loop, it doesn't affect the main PocketBase server.
- **Process Group Cleanup**: Each subprocess runs in its own process group. On timeout or cancellation, the entire group is killed, preventing zombie child processes.
- **Resource Limits**: We capture and limit the size of `stdout` and `stderr` (1 MB each by default, `FAASBOX_MAX_OUTPUT_SIZE`), and store only the first 8 KB of each in the execution logs (`FAASBOX_MAX_LOG_OUTPUT`).

### 3. Environment Sanitization
When a subprocess is spawned, it does **not** inherit the environment variables of the host system. We provide a minimal, sanitized environment:
- `FUNCTION_NAME`, `NODE_ENV`, `PATH`, `HOME`.
- Only explicitly configured secrets are added.

### 4. Non-Root Execution
In the official Docker image, the application runs as a dedicated `faasbox` user, not as `root`. This follows the principle of least privilege.

### 5. Rate Limiting
PocketBase's built-in rate limiter is switched on at startup. The rules are PocketBase's own — FaaSBox adds none and rewrites none:

| Covered | Limit |
|---|---|
| Authentication, superuser sign-in included | 2 requests / 3 s |
| Record creation through the collections API | 20 requests / 5 s |
| `/api/batch` | 3 requests / 1 s |
| Everything else under `/api/`, including the function management routes | 300 requests / 10 s |

This is why a **third wrong password in a row answers `429 Too Many Requests`** instead of `400`: it puts a ceiling on how fast anyone can guess your superuser password. Wait a few seconds and the next attempt goes through normally — nothing is locked, only slowed.

Two things are deliberately **not** covered:

- **`/invoke/{name}` is under no rule.** Calling your functions is not throttled by request rate. What bounds it is `FAASBOX_MAX_CONCURRENCY`, which answers `429` when too many runs are already in flight — a different `429`, with a different cause. See [09 - API Reference](09-api-reference.md).
- **The public route `/f/{name}` is under no rule either**, and the functions it runs share those same execution slots with `/invoke` and the triggers. Anyone who keeps them busy makes `/invoke` answer `429` and scheduled runs wait. A file of `public/` takes no slot, so nothing bounds how many are asked for: what each costs is a disk read and a few database lookups. A rule under PocketBase's limiter would not help: behind a proxy, every visitor arrives from the proxy's address, and one counter would throttle them all together.
- **The OAuth endpoints are under no rule either**, `/oauth/register` included. What keeps the registrations it creates from piling up is the hourly cleanup, not the limiter.

**The rules are yours to change** from the PocketBase admin at `/_/`, in the settings. FaaSBox never writes them — edit, add or remove a rule and it stays exactly as you left it, across restarts.

**The on/off switch is not.** FaaSBox turns the limiter on at every startup where it finds it off, so switching it off in the admin holds until the next restart and no longer. There is no environment variable to keep it off either — the limiter is meant to be on, and the rules above are where you shape what it does.

If you run behind a reverse proxy, read [Behind a reverse proxy](10-deployment.md#behind-a-reverse-proxy) — it changes who the limits apply to.

---

## Best Practices

1.  **Least Privilege**: Create specific API keys for specific applications and restrict them to only the functions they need to call. Leave **Can manage functions** off unless the caller genuinely writes functions, and give it an expiration when you do.
2.  **Regular Rotation**: Periodically rotate your API keys.
3.  **Secret Management**: Never hardcode API keys or sensitive data in your `index.ts`. Use the [Encrypted Environment Variables](04-environment-variables.md) system.
4.  **Back Up the Encryption Key**, separately from the database it opens. A replica without its key is not a backup — it is an unopenable file.
5.  **Audit Logs**: Regularly check the `faasbox_logs` collection for any suspicious activity or unexpected errors.
