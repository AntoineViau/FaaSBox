# 09 - API Reference

FaaSBox provides a set of HTTP endpoints for managing and invoking functions. All endpoints (except `/health`, `/api/faasbox/instance`, the [agent guide](#15-agent-guide) `/llms.txt`, and the [public route](#14-public-route) `/f/{idOrName}` on the pages host) require authentication.

## Authentication
Use the `X-API-Key` header with a valid API key.
```text
X-API-Key: fbx_your_key_here
```

## Rate limits
Every endpoint under `/api/` — the management routes below, the key creation route, and PocketBase's own — is behind a rate limiter: 300 requests per 10 seconds, and 2 per 3 seconds on authentication. Over the limit, the answer is `429 Too Many Requests`. `POST /invoke/{idOrName}` and the public route `/f/{idOrName}` are under no such rule; the `429` they can return means something else entirely, and is documented with them. See [Rate Limiting](06-api-keys-and-security.md#5-rate-limiting).

---

## 1. Invoke a Function
**Endpoint**: `POST /invoke/{idOrName}`

Executes the function the path segment designates.

- **Path Parameter**: `{idOrName}` - The **id** or the **name** of the function. Both work; see [Which one the segment designates](#which-one-the-segment-designates) below.
- **Request Body**: anything that is valid **UTF-8** text — JSON, plain text, XML, form-encoded (max 1 MB by default, `FAASBOX_MAX_BODY_SIZE`). It is never parsed on the way in.
- **What the function receives**: not the body alone, but an [envelope](03-writing-functions.md#the-input-envelope) describing the call, on `stdin`:

    ```json
    {
      "trigger": "http",
      "method": "POST",
      "path": "/invoke/stripe-webhook",
      "query": { "dry": "1" },
      "headers": { "stripe-signature": "t=1756290000,v1=8f3a…", "content-type": "application/json" },
      "body": "{\"id\":\"evt_1\",\"type\":\"invoice.paid\"}"
    }
    ```

    Four rules govern it, and they are the input contract of this endpoint:

    1. `body` is **always a string**, carrying what you sent byte for byte. An empty body gives `""`. Nothing is parsed for the function, so an HMAC computed over `body` matches the signature you sent.
    2. **Header names are lowercased**, and a header or query parameter given twice becomes one value joined by `", "`, in the order received. `query` is `{}` when there is no query string.
    3. **`x-api-key`, `authorization`, `cookie` and `proxy-authorization` are removed**, whatever their casing. They authenticate you, and FaaSBox does not forward a caller's credentials to the code being called — nor to the [execution logs](07-execution-logs.md), which store the envelope.
    4. `FAASBOX_MAX_BODY_SIZE` bounds **the body you sent**, not the envelope built around it. Large headers do not eat into your payload budget.
- **Response**:
    ```json
    {
      "function": "echo",
      "result": { ... },
      "duration_ms": 42,
      "stderr": "...",
      "truncated": false
    }
    ```
    `function` is always the **name**, whichever spelling reached it.
- **Error Codes**:
    - `400`: The path segment is not a usable identifier, or the request body is not valid UTF-8. A JSON envelope carries text, so arbitrary bytes are refused before anything runs rather than silently mangled — binary payloads are not supported.
    - `401`: Missing or invalid API key.
    - `403`: Key disabled, expired, not authorized for this function, or carrying a scope that cannot be read (see [06 - API Keys & Security](06-api-keys-and-security.md)). A key with a restricted scope also gets `403` — never `404` — for a segment designating nothing, so it cannot use the two codes to map the instance.
    - `404`: Function not found.
    - `413`: Request body too large (default 1 MB, configurable via `FAASBOX_MAX_BODY_SIZE`).
    - `429`: Too many concurrent invocations (default 4, configurable via `FAASBOX_MAX_CONCURRENCY`).
    - `500`: The function's dependencies could not be installed, so it never ran. The message carries the end of the `bun install` output (see [03 - Writing Functions](03-writing-functions.md)), and the same text lands in `depsError` on the function record.
    - `502`: The function ran, but its output was cut at the capture limit and what remains is not valid JSON. The result is incomplete and is not returned. The error message carries the effective limit and names `FAASBOX_MAX_OUTPUT_SIZE`, the variable that raises it.
    - `504`: Function timed out (> 30s).

    A `500` from a failed install looks like this:
    ```json
    {
      "error": "failed to install dependencies: error: package nope@1.0.0 not found",
      "stdout": "",
      "stderr": "",
      "duration_ms": 843
    }
    ```

    `duration_ms` is the whole time the call spent on dependencies before giving up — including any wait for an install already running on the same function — and the invocation is recorded in the logs like any other failure.

    A `502` body looks like this:
    ```json
    {
      "function": "export-report",
      "error": "function output exceeded the 1048576 bytes capture limit and the truncated result is not valid JSON; raise FAASBOX_MAX_OUTPUT_SIZE or return less data",
      "truncated": true,
      "stderr": "...",
      "duration_ms": 128
    }
    ```

    Truncation alone is not an error: a `stdout` cut at the limit that still parses as JSON, or a run where only `stderr` was cut, is returned normally with `"truncated": true`. A cut `stdout` that does not parse is refused whatever it held, free text included: returning the surviving fragment would pass a mutilated answer off as a complete one.

### Which one the segment designates

A function has two handles: a **name**, which you choose and can change, and an **id**, which FaaSBox assigns once and never changes. The URL accepts either.

The rule is a single one, and it applies everywhere a function is named in a URL:

> The segment is looked up **as an id first**. If no function carries that id — and in every other case — it is looked up **as a name**. **The id wins**: if one function carries the id `X` and another is named `X`, `/invoke/X` reaches the first.

That last sentence is not hypothetical. A name may contain the same characters as an id, so nothing about the look of a segment settles which one it is. The consequence is worth knowing: naming a function after another function's id makes it unreachable by name. Ids are 15 lowercase letters and digits, so this only happens on purpose.

**Which one should you use?** The id, for anything that has to keep working. A name is a label meant to be changed, and changing it breaks every caller wired on it — FaaSBox will not redirect the old URL to the new one. The id is stable for the life of the function, and it is what `GET /functions` hands you.

The same rule governs the management endpoints below, and `GET /api/faasbox/functions/{idOrName}/logs`, `.../env`, `.../files` and `.../files/content`.

---

## 2. List Functions
**Endpoint**: `GET /functions`

Returns the functions **within the scope of the presented key** — not necessarily every function on the server.

- **Response**:
    ```json
    {
      "functions": [
        { "id": "k9m2xq7p4wz1n3v", "name": "echo", "invoke": "/invoke/echo" },
        { "id": "b3t8rl5c2fh6d9s", "name": "ping-site", "invoke": "/invoke/ping-site" }
      ],
      "count": 2
    }
    ```
- **Error Codes**:
    - `401`: Missing or invalid API key.
    - `403`: Key disabled, expired, or carrying a scope that cannot be read.

`id` is the stable handle: it is what a key's scope lists, and it survives a rename. `invoke` is spelled with the name because that is the readable form — `/invoke/{id}` reaches the same function and is what to wire an integration on.

The same `allowedFunctions` scope that governs `/invoke/{idOrName}` governs this listing (see [06 - API Keys & Security](06-api-keys-and-security.md)). A key restricted to one function sees that one and nothing else; `count` reflects the filtered list, not the real total. A superuser session sees everything.

A function whose **script is disabled** (`scriptDisabled`) is listed too: it is a [site](03-writing-functions.md#serving-a-site-from-public) served from its `public/` folder. Its `invoke` path answers `404` while its script stays disabled.

A key whose scope names only functions that no longer exist gets `{"functions": [], "count": 0}` — an empty list, not an error.

---

## 3. Manage Functions

Four endpoints write functions over HTTP, with an API key rather than a superuser token: create, read, replace, delete. There is no `PATCH`.

| Endpoint | Effect | Codes |
|---|---|---|
| `POST /api/faasbox/functions` | Creates a function | `201`, `400`, `401`, `403`, `409` |
| `GET /api/faasbox/functions/{idOrName}` | Reads it | `200`, `400`, `401`, `403`, `404` |
| `PUT /api/faasbox/functions/{idOrName}` | Replaces it | `200`, `400`, `401`, `403`, `404` |
| `DELETE /api/faasbox/functions/{idOrName}` | Deletes it | `204`, `400`, `401`, `403`, `404` |

**Authentication**: an API key carrying the `canManage` flag (see [06 - API Keys & Security](06-api-keys-and-security.md)), or a superuser session. A valid key *without* the flag gets `403` on all four — invoking and rewriting are two different rights.

**Scope**: the key's `allowedFunctions` applies to the three endpoints that name a function, exactly as it does to `/invoke`. `POST` is the exception: it carries no function in its path, and there is nothing to compare a scope against for a function that does not exist yet. **A key with a restricted scope therefore changes and deletes the functions it names, but creates none** — otherwise it could grant itself a function it was never given.

### Request body (`POST` and `PUT`)

```json
{
  "name": "echo",
  "script": "const req = JSON.parse(await Bun.stdin.text()); console.log(JSON.stringify({ok: true, body: req.body}));",
  "scriptDisabled": false,
  "packageJson": "{\"dependencies\":{}}",
  "sampleBody": "{\"id\":\"evt_1\"}",
  "sampleHeaders": [
    { "name": "Stripe-Signature", "value": "t=1,v1=abc" },
    { "name": "Content-Type", "value": "application/json" }
  ],
  "plainEnv": { "STRIPE_KEY": "sk_test_..." },
  "triggers": [
    { "name": "nightly", "schedule": "0 3 * * *", "timezone": "Europe/Paris", "payload": {}, "active": true, "maxQueue": 1 },
    { "name": "boot", "kind": "startup", "startupDelayMinutes": 5, "payload": {}, "active": true },
    { "name": "public", "kind": "route", "active": true }
  ]
}
```

- `name` is read by `POST` only. On `PUT` the **path** identifies the function; a `name` in the body may repeat that identity — either the current name or the id, so a `GET` response can be edited and sent straight back — but a different one is a `400`. **This route never renames.** A silent rename would break every URL wired on the old name with nothing in the exchange saying so; rename from the editor instead.
- `script`, `scriptDisabled`, `packageJson`, `sampleBody` and `sampleHeaders` are **replaced whole**. `PUT` replaces the function: a field the body does not carry becomes empty. Sending only `script` therefore clears `packageJson`, and with it the dependencies — and clears the sample call along the way. Send the full set every time.
- `scriptDisabled: true` declares a **site**: the function runs no code and only serves the files of its `public/` folder, so `script` may be empty. The script is kept as long as each `PUT` sends it back — a body carrying only `"scriptDisabled": true` empties it, like any field it leaves out — and sending `false` again then runs it as it was. **Omitted, it is `false`** — on `PUT` too, so a `PUT` that leaves it out of a site enables the script again. While it is `false`, an empty `script` — or one made only of spaces and blank lines — is a `400`.
- `sampleBody` and `sampleHeaders` are the **sample call** saved with the function: the request the Editor's Runner replays, and what someone opening the function sees without having to compose a call of their own. The body is sent as written — JSON, XML, a form, a signed payload — and the headers are a list of `{ "name", "value" }` whose **order is kept**. Write the call the function expects and it is documentation that runs. It is not a vault: everyone who can read the function reads its sample, so put the *shape* of a signed request there and never a live secret — those belong in `plainEnv`. Four header names are dropped from the envelope on the way in (see [The Rules for Headers and Query](03-writing-functions.md#the-rules-for-headers-and-query)); a sample may carry one and it is stored as sent, but it will not reach the function.
- `triggers`, when present, is the complete set of triggers, not a patch. `active` defaults to `true` when omitted, `maxQueue` to `0` (no limit).
- `kind` says what a trigger is: `"cron"` for a schedule, `"startup"` to fire once when the server comes up, `"route"` to **publish** the function, and the files of its `public/` folder, at [`/f/{idOrName}`](#14-public-route) — anyone can then call it without a key. **Omitted, it reads as `"cron"`** — a body written before the other kinds existed still describes what it described. The rules are exclusive: a `cron` trigger must carry a `schedule` that parses, a `startup` or `route` trigger must carry **no** `schedule` at all, a function carries **one `route` at most** — active or not —, and any violation is a `400`. On a `route`, `payload`, `maxQueue`, `startupDelayMinutes` and `timezone` are stored and ignored.
- `timezone` says which clock the five columns of `schedule` are read in. An **IANA zone name** — `Europe/Paris`, `Asia/Kolkata` — and nothing else: a zone the server cannot resolve is a `400`, and so are `Local`, `localtime` and `posixrules` even where the server *can* resolve them. None of the three names a place: `Local` is the timezone of the running process (`TZ`, else `/etc/localtime`), `localtime` is a link to that same file placed inside the zone database on some systems, and `posixrules` is whichever zone the operating system pinned there — absent from the database FaaSBox ships. Accepting any of them would make the trigger fire on the clock of the machine, so the same record would mean one thing on the host that wrote it and another on the host that runs it, with nothing in the record saying so. **Omitted or empty, it reads as `"UTC"`** — a body written before this field existed still describes what it described. It is ignored on a `startup` trigger, whose delay is counted from boot and has no wall clock.
- `startupDelayMinutes` is how long after the server comes up a `startup` trigger fires. A whole number of minutes, `0` to `1439` (23h59); anything else is a `400`. It is ignored on a cron trigger.
- A startup trigger is armed **at boot and only at boot**. Writing one through this route does not fire it and does not arm it on the running server — it waits for the next start. Cron triggers, by contrast, are picked up immediately.
- **The whole request is one write, or none of it is.** The function and its triggers are saved together: if any trigger is refused, the call answers `400` and *nothing* is applied — not the script, not `packageJson`, not `plainEnv`, not the other triggers. A refused `POST` leaves no function behind, so the corrected retry still creates rather than colliding with a `409`.

### `plainEnv`: absent and empty do not mean the same thing

This is the trap of the contract, and it is worth reading twice:

| `plainEnv` in the body | Effect |
|---|---|
| **Absent**, or `null` | The stored secrets are **preserved**. |
| `{}` | Every secret is **deleted**. |
| A non-empty object | The secrets are **replaced whole** — variables not listed are dropped. |

A client that serialises an empty object where it meant to send nothing destroys the secrets of that function, with no confirmation and no way back. If you are writing a script or an agent tool around this endpoint, say so in its description.

Anything other than an object of string values is a `400`, and nothing is written.

Reading secrets back is *not* part of this contract: `GET` never returns them. Only the superuser endpoint below decrypts them.

### `triggers`: same rule

| `triggers` in the body | Effect |
|---|---|
| **Absent**, or `null` | The existing triggers are **preserved**. |
| `[]` | Every trigger is **deleted**. |
| A non-empty list | The triggers are **replaced whole**. |

### Response (`POST`, `GET`, `PUT`)

```json
{
  "id": "k9m2xq7p4wz1n3v",
  "name": "echo",
  "script": "...",
  "scriptDisabled": false,
  "packageJson": "...",
  "sampleBody": "{\"id\":\"evt_1\"}",
  "sampleHeaders": [{ "name": "Stripe-Signature", "value": "t=1,v1=abc" }],
  "depsStatus": "installing",
  "depsError": "",
  "triggers": [
    { "name": "boot", "schedule": "", "payload": {}, "active": true, "maxQueue": 0, "kind": "startup", "startupDelayMinutes": 5, "timezone": "UTC" },
    { "name": "nightly", "schedule": "0 3 * * *", "payload": {}, "active": true, "maxQueue": 1, "kind": "cron", "startupDelayMinutes": 0, "timezone": "Europe/Paris" }
  ]
}
```

`kind` and `timezone` always come back filled, even for a trigger written without them: the response says `"cron"` and `"UTC"` where the stored columns are empty. A `GET` response sent straight back as a `PUT` therefore writes those values explicitly, which is what the empty columns meant.

`DELETE` answers `204` with no body.

**Never `env`, never `bunLock`.** The encrypted environment and the lockfile are mechanics, not contract: a caller that never saw them cannot be broken by them changing. Use `id` for anything that has to keep working — it survives a rename, and it is what a key's scope lists.

`depsStatus` is what the record says at that instant, not the end of the install: `bun install` runs in the background and the reply does not wait for it. Poll with `GET`, or simply call `POST /invoke/{idOrName}` — the invocation path installs what is missing before running.

### What each code means

- `400`: the body is not valid JSON, the name is not a usable identifier, the script is empty while `scriptDisabled` is `false`, `plainEnv` is not an object of strings, a `name` in a `PUT` body designates another function, or a trigger breaks the rules of its kind. It is also the answer when a record is refused by field validation, and the body then names the field:
    ```json
    { "error": "The function was refused", "fields": { "script": "Must be no more than 1048576 character(s)." } }
    ```
    A trigger refused the same way says which one, since a function and a trigger both carry a `name`:
    ```json
    { "error": "Trigger \"nightly\" was refused", "fields": { "name": "Cannot be blank." } }
    ```
    **The rules that depend on the kind answer in a different shape**: a message, and **no `fields` object** — there is no single field to blame when what is wrong is the combination.
    ```json
    { "error": "Trigger \"nightly\" was refused: A cron trigger needs a schedule: five fields, minute hour day-of-month month day-of-week." }
    ```
    That covers a `cron` trigger with a blank or unparsable `schedule`, a `startup` trigger carrying a `schedule`, a `startupDelayMinutes` outside `0`–`1439`, and a `timezone` the server cannot resolve — the last one on **either** kind, since no record may carry an unknown zone:
    ```json
    { "error": "Trigger \"nightly\" was refused: Unknown timezone \"Europe/Nulle-Part\". Expected an IANA zone name such as \"Europe/Paris\", or nothing at all for UTC." }
    ```
    A client reading `fields.schedule` to detect a blank schedule has to read the message instead.

    An empty script on a function whose script is enabled answers the same way, with a message pointing at the switch:
    ```json
    { "error": "The script is empty. Write one, or disable it (scriptDisabled) to serve only the files of the public/ folder." }
    ```
    `script` and `packageJson` are capped at **1,048,576 characters each** — the editor uses the same ceiling. It is counted in characters, not bytes, so a non-ASCII file gets more than a megabyte of room.

    `sampleBody` and `sampleHeaders` have a far smaller ceiling of their own, **16,384 characters each**, and the Editor obeys it too. `sampleHeaders` is measured on its stored form, the serialised list, not on any single value. The refusal names the field: `The sampleBody of a function is limited to 16384 characters.` A sample is an example of a call, not an archive of one.

    `plainEnv` has its own ceiling, about **75 KB of secrets in clear**. It applies to the encrypted form actually stored, and encryption plus its encoding cost a third on top, which is where the figure comes from.
- `401`: missing or invalid `X-API-Key`.
- `403`: the key lacks `canManage`, its scope does not cover this function, its scope cannot be read, or it is restricted and tried to create.
- `404`: the segment designates no function. `PUT` **never creates** — a `404` is a `404`.
- `409`: `POST` on a name another function already carries.

### Deleting

`DELETE` removes the record. Its triggers and its execution logs go with it, by the cascade on their relation, and its folder is removed from disk. **The history is destroyed** — that is deliberate, in the same spirit as log retention, and there is no undo.

### Example

```bash
curl -X POST http://localhost:8080/api/faasbox/functions \
  -H "X-API-Key: fbx_..." \
  -H 'Content-Type: application/json' \
  -d '{"name":"echo","script":"console.log(JSON.stringify({ok:true}))","packageJson":"{}"}'
```

---

## 4. Read a Function's Logs
**Endpoint**: `GET /api/faasbox/functions/{idOrName}/logs`

Returns the execution history of one function, most recent first.

**Authentication**: an API key carrying the `canManage` flag, or a superuser session — the same right as [Manage Functions](#3-manage-functions) above, and its `allowedFunctions` scope applies here exactly as it does there. A valid key *without* the flag gets `403`. The bar is higher than invocation on purpose: an entry carries the `requestPayload` and the output of runs **someone else triggered**, which an invocation response never shows you.

This is the endpoint to reach for when the trigger is a cron. A scheduled run answers no HTTP response, so the log entry is the only trace it leaves: without this, knowing whether last night's run succeeded took a superuser token.

- **Query Parameter**: `limit`, the number of entries to return.

    | `limit` | Result |
    |---|---|
    | Absent or empty | 50 |
    | A whole number from 1 to 200 | that many |
    | Above 200 | capped at 200 |
    | Not a number, `0`, or negative | **400** |

    The two refusals differ deliberately. `limit=1000` is a legitimate ask the server bounds; `limit=abc` is an ask nobody can honour, and answering the default would return something other than what you requested. There is **no pagination**: with a default retention of 1000 entries and a ceiling of 200, you cannot walk the whole history of a chatty function. The endpoint is for debugging the last runs.

- **Response**:
    ```json
    {
      "logs": [
        {
          "id": "9d1x4kq7mz2p8rb",
          "functionName": "noisy",
          "trigger": "http",
          "status": "success",
          "durationMs": 42,
          "stdout": "{\"ok\":true}",
          "stderr": "diag",
          "requestPayload": { "n": 3 },
          "exitCode": 0,
          "truncated": false,
          "created": "2026-08-09T10:12:31Z"
        }
      ],
      "count": 1
    }
    ```
- `count` reflects the list returned, not the total the function carries.
- A function that never ran returns `{"logs": [], "count": 0}` with a `200`. Nothing there is not an error.
- **No `function` field**: the endpoint is already per function, and the identity is in the path. `functionName` stays because it says something else — the name the function carried **when it ran**, deliberately not refreshed (see [07 - Execution Logs](07-execution-logs.md)). A rename therefore does not split the history: the entries written under the old name keep coming back, still spelling it.
- `created` is RFC3339 UTC, the same format as `modified` in the file endpoints below — not PocketBase's own layout.
- `requestPayload` is the [envelope](03-writing-functions.md#the-input-envelope) the run received, relayed as stored, and is `null` for an entry that carries none. **Expect two shapes**: an envelope cut at the 4 KB storage cap is no longer valid JSON, so it comes back as an escaped **string** instead of an object. Code reading this endpoint has to handle both.
- **Error Codes**:
    - `400`: the segment is not a usable identifier, or `limit` cannot be read.
    - `401`: missing or invalid `X-API-Key`.
    - `403`: the key lacks `canManage`, or its scope does not cover this function.
    - `404`: the segment designates no function.

### Example

```bash
curl -s "http://localhost:8080/api/faasbox/functions/noisy/logs?limit=5" \
  -H "X-API-Key: fbx_..."
```

---

## 5. MCP Endpoint
**Endpoint**: `POST /mcp`

Serves this instance's functions to an AI agent over the [Model Context Protocol](https://modelcontextprotocol.io), in **Streamable HTTP**. It is not a REST endpoint: the body is JSON-RPC, and a client speaks it for you. See [13 - AI Agents](13-ai-agents.md) for how to plug one in.

**Authentication**: two forms, and this is the one endpoint that takes either.

- An API key carrying the `canManage` flag, in the same `X-API-Key` header as everywhere else, or a superuser session. The right required is the one [Manage Functions](#3-manage-functions) requires, and for the same reason: a tool that writes a function decides what this server executes.
- An **OAuth access token**, in `Authorization: Bearer fbo_...`, obtained through the flow in [OAuth Authorization](#6-oauth-authorization). A token is worth an API key carrying `canManage` with no scope restriction — nothing downstream tells the two apart.

Presenting both is not an error: the **key wins** and the token is ignored. One credential is weighed per request.

A request with no credential answers `401` carrying the signpost that starts the flow, provided `FAASBOX_PUBLIC_URL` is set:

```text
WWW-Authenticate: Bearer resource_metadata="https://your-instance/.well-known/oauth-protected-resource"
```

**This header is served on `/mcp` and nowhere else.** `/invoke`, `/functions` and the management routes take an API key and only an API key, so advertising a discovery document to them would send a caller with a `curl` on a whole OAuth journey to obtain a token they do not accept. It is also absent when `FAASBOX_PUBLIC_URL` is unset, since the document it names is then not served.

The endpoint is **stateless**: every request carries its own authorization, and no session outlives the request that opened it. `GET /mcp` therefore answers `405` — there is no server-to-client stream to open.

**Scope**: the key's `allowedFunctions` applies to every tool exactly as it applies to the routes they mirror. A key with a restricted scope reads, changes, runs and deletes the functions it names, and — as on `POST /api/faasbox/functions` — **creates none**. A token declares no scope, so it reaches every function.

- **Tools**:

    | Tool | Mirrors |
    |---|---|
    | `list_functions` | `GET /functions` |
    | `get_function` | `GET /api/faasbox/functions/{idOrName}` |
    | `create_function` | `POST /api/faasbox/functions` |
    | `update_function` | `GET` then `PUT`, merged — see below |
    | `delete_function` | `DELETE /api/faasbox/functions/{idOrName}` |
    | `invoke_function` | `POST /invoke/{idOrName}` |
    | `get_function_logs` | `GET /api/faasbox/functions/{idOrName}/logs` |
    | `list_function_files` | `GET /api/faasbox/functions/{idOrName}/files` |
    | `read_function_file` | `GET .../files/content`, text only |
    | `write_function_file` | `PUT .../files/content`, content as text or base64 |
    | `delete_function_file` | `DELETE .../files/content` |
    | `list_page_accounts` | `GET /api/faasbox/functions/{idOrName}/page-accounts` |
    | `set_page_account` | `PUT .../page-accounts` |
    | `delete_page_account` | `DELETE .../page-accounts?username=` |

    Each one calls the same code its route calls, so the refusals above are the refusals a tool reports — they arrive as a tool error the agent can read and act on, rather than as an HTTP status. A refused name, a refused field, an invalid cron expression and a scope refusal therefore reach the agent **word for word**. A failure on the server's side does not: it is written to the server log and the agent is told only that the call failed, exactly as the matching route answers `500` with a fixed wording.

    Two file tools differ from their routes in what an agent can carry. `read_function_file` returns text up to `FAASBOX_MAX_FILE_VIEW`; a binary file is refused, and the refusal tells the agent where to go instead — a function that opens the file and returns JSON, or the download endpoint with an API key. `write_function_file` carries the content inside the JSON message, so a binary file travels as base64 and the 32 MB cap on an MCP request stops it around 24 MB; a larger file goes through the upload endpoint.

    `update_function` is the one that is not a plain relay. `PUT` replaces the function whole, so the tool **reads it first and merges** what the caller sent onto what is stored: a call carrying only `script` keeps `scriptDisabled`, the `packageJson`, the sample call, the triggers and the secrets. The explicit empty values still mean what they mean everywhere else — `plainEnv` as `{}` deletes every secret, `triggers` as `[]` deletes every trigger, `packageJson` as `""` clears the dependencies, and `sampleHeaders` as `[]` clears the sample headers.

- **Instructions**: the session receives the contract for writing a FaaSBox function at initialization — the input envelope and the `stdout` contract, the naming rule, the size caps, the background install, the three kinds of trigger, and what a write replaces. They close on where this instance serves its [public pages](#14-public-route) — the address a published function answers at — or on the fact that it serves none. Nothing has to be pasted into the agent.
- **Invoking**: a function an agent runs through `invoke_function` receives `{"trigger": "mcp", "body": …}` on `stdin`. There is no HTTP request behind the call, so the envelope carries no method, path or headers, and the run is recorded in the [logs](07-execution-logs.md) with `trigger` set to `mcp`.
- **Error Codes**:
    - `400`: the body is not a valid MCP message, or `Accept` does not carry both `application/json` and `text/event-stream`.
    - `401`: no credential, an invalid `X-API-Key`, or a token that does not pass — unknown, expired, revoked, or issued for another resource. The refusal never says which, and carries the `WWW-Authenticate` above.
    - `403`: the key lacks `canManage`, is disabled or expired, or carries a scope that cannot be read.
    - `405`: on `GET` and `DELETE`, which a stateless server does not serve.

---

## 6. OAuth Authorization

FaaSBox can also act as an **OAuth 2.1 authorization server**, so an agent connects by opening a browser and clicking *Authorize* instead of being handed a key to paste. The endpoints below are what a client drives; the tokens they issue are accepted on [`/mcp`](#5-mcp-endpoint) and nowhere else.

**They only exist if `FAASBOX_PUBLIC_URL` is set.** An authorization server has to publish its own address, and FaaSBox refuses to guess it: without that variable every route in this section answers `404`, and a line at startup says so. See [10 - Deployment](10-deployment.md#the-environment-variables).

The value must be a bare origin — `https://faasbox.example.com`, no path, no query, no fragment — and `http://` is accepted on a loopback host only. Anything else is refused with a message naming the reason, and the routes stay down.

### Discovery

Three public documents, no authentication, readable cross-origin.

| Endpoint | Standard | What it says |
|---|---|---|
| `GET /.well-known/oauth-protected-resource` | RFC 9728 | `/mcp` is the resource, and this instance is the authorization server guarding it |
| `GET /.well-known/oauth-protected-resource/mcp` | RFC 9728 §3 | the same document, at the form that carries the resource path |
| `GET /.well-known/oauth-authorization-server` | RFC 8414 | where `/authorize`, `/token` and `/register` are, and what the server supports |

The last one declares `S256` as the only PKCE method, `none` as the only token endpoint authentication method, `faasbox` as the only scope, and `authorization_response_iss_parameter_supported: true`.

### `POST /oauth/register`

Dynamic client registration (RFC 7591), **unauthenticated**, as the standard requires. Registering is not access: a registered client holds nothing until a human authorizes it.

- **Request Body**: `{"client_name": "my agent", "redirect_uris": ["http://127.0.0.1:41234/callback"]}`. At least one absolute redirect URI is required.
- **Response**: `201` with the metadata echoed back plus a `client_id`. **No `client_secret` is ever issued** — an agent on your machine cannot keep one, so the client is public and PKCE secures the exchange.
- **400** with `invalid_redirect_uri` if `redirect_uris` is missing, empty, relative, or carries a fragment.

Registrations that no authorization ever follows are deleted after twenty-four hours.

### `GET /oauth/authorize`

Takes `response_type=code`, `client_id`, `redirect_uri`, `code_challenge`, `code_challenge_method=S256`, `resource`, and optionally `state`. PKCE and `resource` (RFC 8707) are both **required**.

- An unknown `client_id`, or a `redirect_uri` that does not match one the client registered, is refused **on the spot** with `400`. Nothing is redirected: sending a browser to an unvalidated URI is an open redirect.
- A loopback redirect URI — `http://127.0.0.1:<port>/...` or `http://localhost:<port>/...` — matches whatever port it listens on (RFC 8252). Every other URI has to match exactly.
- Any other problem redirects to the registered URI with an OAuth `error`, the `state` you sent, and an `iss` naming this server (RFC 9207).
- A valid request records the demand and redirects the browser to `/consent`, in the editor. You sign in if you are not already, read what the token would grant, and click. Approving mints an authorization code, valid **one minute and one use**.

### `POST /oauth/token`

Form-encoded, no client authentication.

| `grant_type` | Parameters |
|---|---|
| `authorization_code` | `code`, `code_verifier`, `client_id`, `redirect_uri`, `resource` |
| `refresh_token` | `refresh_token`, `client_id`, `resource` |

- **Response**: `access_token`, `token_type: Bearer`, `expires_in` (one hour), `refresh_token` (ninety days), `scope: faasbox`.
- **The refresh token rotates.** Every use returns a new one and retires the old, and presenting a retired one **revokes the whole authorization** — it means two holders. The same is true of an authorization code presented twice.
- **400** with the OAuth error code: `invalid_grant` for an unknown, replayed, expired or mismatched credential, `invalid_target` for a missing or foreign `resource`, `unsupported_grant_type` otherwise.

### One scope, and it grants everything

There is nothing to choose on the consent screen. A token issued here is worth an API key carrying `canManage` with no scope restriction: read, write, run and delete any function of the instance, and read its logs. The consent screen says so in words before you click, which is why it is worth reading rather than clicking through.

Tokens are opaque strings, stored only as a SHA-256 hash — a stolen database yields nothing usable.

### Presenting a token

`Authorization: Bearer fbo_...` on `/mcp`. What is checked, in order: the shape this server mints, the authorization the token belongs to, that the authorization is still active, that the token has not expired, and that the `resource` it was issued for is this server's. Every failure is a `401` that does not say which check caught it.

The last one is a second barrier — `/oauth/authorize` already refuses to open an authorization for a foreign resource — and it is what stops a token minted for another MCP server from being replayed here.

### Ending an authorization

From the **AI Agent** page of the editor, or by setting `status` to `revoked` on the `faasbox_oauth_grants` record. Either way it takes effect on the agent's **next call**: the authorization is read on every request, and there is no session to invalidate.

---

## 7. Create API Key
**Endpoint**: `POST /api/faasbox/keys`

**Requires Superuser Authentication** (PocketBase standard `Authorization: Bearer <token>`).

Creates a new hashed API key.

- **Request Body**:
    ```json
    {
      "name": "My App",
      "allowedFunctions": ["k9m2xq7p4wz1n3v", "b3t8rl5c2fh6d9s"],
      "expiresAt": "2027-01-01 00:00:00.000Z"
    }
    ```
- `allowedFunctions` is a list of function **ids** — the values `GET /functions` returns. Names are not accepted: a scope written in names would stop granting anything the day a function was renamed. Leave it out for a key with no restriction, or pass `["*"]` for an explicit wildcard.
- `expiresAt` is optional and RFC3339. Leave it out and the key never expires.
- **Response**:
    ```json
    {
      "key": "fbx_...",
      "name": "My App",
      "note": "Store this key securely. It will not be shown again."
    }
    ```
- **400** if the body is not valid JSON, if `name` is missing or empty, or if `expiresAt` is present but not a valid RFC3339 date. The response names which one: `invalid JSON body`, `"name" is required`, or `"expiresAt" must be an RFC3339 date`.
- An unreadable `expiresAt` is rejected rather than ignored. Dropping it would hand back a key that never expires when you asked for one that does — widening access instead of narrowing it, silently.
- **500** if the key cannot be generated.

---

## 8. Read a Function's Environment
**Endpoint**: `GET /api/faasbox/functions/{idOrName}/env`

**Requires Superuser Authentication** (PocketBase standard `Authorization: Bearer <token>`).

Returns the decrypted environment variables of a function, as a flat JSON object. This is the only endpoint that turns a stored secret back into plaintext; the editor uses it to show what a function carries before you replace it.

- **Response**:
    ```json
    {
      "STRIPE_KEY": "sk_test_...",
      "DB_PASSWORD": "super-secret-pass"
    }
    ```
- A function with no secrets returns `{}`.
- **404** if the segment designates no function, **400** if it is not a usable identifier.
- **500** if the stored value cannot be decrypted — for instance after `FAASBOX_ENCRYPTION_KEY` changed. An empty object is never returned in that case, since it would read as "no variable" and invite an overwrite.

---

## 9. List a Function's Files
**Endpoint**: `GET /api/faasbox/functions/{idOrName}/files`

**Authentication**: an API key carrying the `canManage` flag, or a superuser session — the same right as [Manage Functions](#3-manage-functions), with the key's `allowedFunctions` scope applied the same way. A valid key *without* the flag gets `403`. The folder holds the script in clear, the installed dependencies and whatever the function wrote, and a file put there can be code the function imports: reaching it is managing the function.

Returns **one level** of the function's folder on disk. Never recursive.

- **Query Parameter**: `path`, relative to the function folder. Omit it or leave it empty for the root.
- **Response**:
    ```json
    {
      "path": "",
      "entries": [
        { "name": "node_modules", "dir": true,  "entries": 412, "modified": "2026-08-06T09:12:31Z" },
        { "name": "bun.lock",     "dir": false, "size": 297,    "modified": "2026-08-06T09:12:00Z" },
        { "name": "data.csv",     "dir": false, "size": 1840,   "modified": "2026-08-06T10:02:47Z", "writable": true },
        { "name": "index.ts",     "dir": false, "size": 412,    "modified": "2026-08-06T09:12:00Z" }
      ]
    }
    ```
- Directories come first, then files, each group sorted by name.
- `size` is carried by files, `entries` by directories. `entries` counts one level of that directory — it is there to tell you what you are about to walk into, and it is never a recursive total.
- `writable: true` marks a file you may replace or delete through the endpoints below: at the root, and in `public/` and its folders. The managed files never carry it, and neither does a file seen through a symbolic link to a folder: reading follows such a link, writing does not.
- A function whose folder does not exist yet — never invoked, no dependencies — returns `{"path": "", "entries": []}` at the root, and `public` lists empty the same way until a first file is put there. Nothing there is not an error; a function that does not exist at all is a `404`.
- **400** if the segment is not a usable identifier, if `path` leaves the function folder, or if `path` names a file rather than a directory.
- **404** if the segment designates no function, or if `path` names something that does not exist.

---

## 10. Read, Upload and Delete a Function's Files

Three endpoints on one path, `/api/faasbox/functions/{idOrName}/files/content`, under the same authentication and scope as [List a Function's Files](#9-list-a-functions-files).

| Method | Effect | Codes |
|---|---|---|
| `GET` | Reads a file, or downloads it with `download=1` | `200`, `400`, `401`, `403`, `404`, `413`, `415` |
| `PUT` | Uploads a file to the root of the folder, or under `public/` | `200`, `201`, `400`, `401`, `403`, `404`, `409`, `413`, `507` |
| `DELETE` | Deletes a file at the root of the folder, or under `public/` | `204`, `400`, `401`, `403`, `404`, `409` |

`401` and `403` are the authentication's — a missing or wrong key, a key without `canManage` or out of scope. None of the refusals below uses them.

### Reading

Two modes on one endpoint, chosen by `download`.

- **Query Parameters**: `path` (required, relative to the function folder), `download=1` to fetch the file instead of reading it.
- **Response** without `download`, for a textual file under the view limit:
    ```json
    {
      "path": "index.ts",
      "size": 412,
      "content": "const req = JSON.parse(await Bun.stdin.text());\n…"
    }
    ```
- **415** if the file is binary, with `{"error": "binary"}`. The verdict is a NUL byte in the first 8 KB, never the extension — `node_modules` is full of files without one.
- **413** if the file is larger than `FAASBOX_MAX_FILE_VIEW` (default 256 KB), with `{"error": "too large", "size": 4194304}`.
- **Response** with `download=1`: the file itself, served as `Content-Disposition: attachment`, **with no size limit**. The limit is on what is rendered inline, not on what can be fetched — displaying 40 MB in a browser is a defect, downloading them is not. `415` and `413` do not apply here.
- **400** if the segment is not a usable identifier, if `path` is missing, if `path` names a directory, if it names something that is not a regular file — a named pipe a function left there, say, with `{"error": "not a regular file"}` —, or if `path` leaves the function folder.
- **404** if the segment designates no function, or if `path` names something that does not exist.

A `path` that leaves the folder is a `400`, never a `404`: the refusal is a rule, not an absence, and answering "not found" would suggest that a different spelling might work.

That refusal covers symbolic links, and that is the point rather than a detail. A function executes arbitrary code with its own folder within reach, so it can drop a link pointing at `/etc/passwd` or at the database and wait for it to be followed. The server therefore resolves links **before** deciding, not after: a check made on the requested path alone would stop a `../..` typed into the URL and let the link through.

### Uploading

```bash
curl -X PUT \
  -H "X-API-Key: fbx_..." \
  --data-binary @data.csv \
  "https://your-instance.example.com/api/faasbox/functions/{idOrName}/files/content?path=data.csv"

# a file of the site its public route serves
curl -X PUT \
  -H "X-API-Key: fbx_..." \
  --data-binary @site.css \
  "https://your-instance.example.com/api/faasbox/functions/{idOrName}/files/content?path=public/css/site.css"
```

- **Query Parameters**: `path` (required), either a **file name**, written at the root of the folder, or a path **under `public/`**, whose missing folders are created; `overwrite=1` to replace an existing file. No other folder can be written into.
- **Body**: the file itself, raw. Not JSON, not multipart; the `Content-Type` is ignored. Up to `FAASBOX_MAX_UPLOAD_SIZE`, 32 MB by default, and within five minutes: the server closes a request still being read after that.
- **Response**: `201` for a new file, `200` for a replacement:
    ```json
    { "path": "data.csv", "size": 1840, "modified": "2026-08-06T10:02:47Z", "replaced": false }
    ```

At the root of the folder, the function reads the file from `import.meta.dir`. Under `public/`, **anyone can read it** as soon as the function has an active [public route](#14-public-route). Files go up one request at a time, under the [rate limit](#rate-limits) of `/api/`: a script uploading a large site has to expect a `429`. **A file lives on the instance's disk only**: it is not in the database, nothing backs it up, and a host whose disk does not survive a redeployment loses it (see [10 - Deployment](10-deployment.md#persistence)). What it holds is yours: the server never looks inside, and refuses nothing but the names below. A `package-lock.json` or a `yarn.lock` you put there may be picked up by the next dependency install — your call, not a refusal.

A name is free: spaces, accents, a leading dot are accepted — though a name starting with a dot is not served from `public/`. Each name of a path only has to be one: not empty, not `.` or `..`, no NUL byte, valid UTF-8, 255 bytes at most, what the filesystem accepts. The path is refused rather than cleaned: `public/../index.ts` is a `400`. Four names are refused **at the root** because FaaSBox manages them itself — `index.ts`, `package.json` and `bun.lock`, written from the database, and `node_modules`, installed by FaaSBox — whatever their case; under `public/` they are ordinary files. A name starting with `.faasbox-`, which the server keeps for its own files, is refused at any depth. Edit the script and the dependencies through [Manage Functions](#3-manage-functions).

| Code | Body | Meaning |
|---|---|---|
| `400` | `{"error": "missing path"}` | `path` is missing |
| `400` | `{"error": "subdirectories are only supported under public/"}` | `path` holds a `/` and does not start with `public/` |
| `400` | `{"error": "invalid name"}` | a name in `path` is empty, is `.` or `..`, carries a NUL byte, is not UTF-8, or is past 255 bytes |
| `400` | `{"error": "reserved name"}` | the name is one FaaSBox manages |
| `404` | `{"error": "Function not found"}` | the segment designates no function |
| `409` | `{"error": "exists"}` | a file of that name exists and `overwrite=1` is absent |
| `409` | `{"error": "directory"}` | a folder carries that name, with or without `overwrite` |
| `409` | `{"error": "function directory is not a plain directory"}` | the function's folder has been replaced by a link; nothing is written |
| `409` | `{"error": "parent folder is not a plain directory"}` | a folder on the way, `public/` included, is a file or a symbolic link; nothing is written |
| `413` | `{"error": "too large", "limit": 33554432}` | the body is past the limit |
| `507` | `{"error": "disk full"}` | the disk of the instance is full; nothing is written |

The content is written to a temporary file next to the target, then renamed over it: a function reading the file while it is replaced keeps the old one, and the next read gets the new one whole. A refused or interrupted upload leaves no file behind; the folders it created under `public/` stay, empty.

### Deleting

`DELETE .../files/content?path=data.csv` deletes a file at the root, `?path=public/css/site.css` one under `public/`, and both answer `204`. There is no undo. Folders stay, even empty. A symbolic link is removed itself, never what it points at; one met on the way to the file is a `409`, as for an upload. The naming rule applies as for an upload: a reserved name is a `400`, a folder a `409` `directory`, and a file that is not there — or a function whose folder does not exist yet — a `404`.

---

## 11. Health Check
**Endpoint**: `GET /health`

**No Authentication Required.**

Used for container health checks or load balancer heartbeat. Verifies that the SQLite database is accessible.

- **Response**: `200 OK`
    ```json
    {
      "status": "ok"
    }
    ```
- **Error Response**: `503 Service Unavailable` (database not accessible)
    ```json
    {
      "status": "unhealthy",
      "error": "database not accessible"
    }
    ```

---

## 12. Instance Mode
**Endpoint**: `GET /api/faasbox/instance`

**No Authentication Required.**

Says what this instance is: whether it is a read-only demo, what it is
called, and where its public pages are served. The editor reads it before its
first render, to close the controls a showcase does not offer, to label its own
header, and to show the public URL of a function.

- **Response on a normal instance**: `200 OK`
    ```json
    {
      "demoMode": false,
      "name": "toto",
      "pagesUrl": "https://pages.example.com"
    }
    ```
- **Response on a demo instance**: `200 OK`
    ```json
    {
      "demoMode": true,
      "name": "toto",
      "pagesUrl": "https://pages.example.com",
      "email": "demo@example.com",
      "password": "demo"
    }
    ```

`name` is what [`FAASBOX_NAME`](04-environment-variables.md#server-configuration-variables)
holds, and it is **always** present — an empty string on an instance that sets
no name, or one whose value was refused. It does not follow the rule the two
credentials follow: a label is not a secret.

`pagesUrl` is the origin the [public route](#14-public-route) is served on, as
[`FAASBOX_PAGES_URL`](10-deployment.md#serving-public-pages) set it, the default
port removed. It is **always** present too, and empty when no page is served:
the variable is not set, or its value was refused. A demo instance publishes it
like any other. It is no secret either — it is in every link to a page.

The two credential fields exist only in demo mode, and they are exactly what
`FAASBOX_DEMOMODE_EMAIL` and `FAASBOX_DEMOMODE_PASSWORD` hold — empty strings
when those are not set. A normal instance never returns them, even if both
variables are set on it.

Both answers carry `Cache-Control: no-store` and `Pragma: no-cache`, so no
browser or proxy keeps a copy. Demo mode is switched on at startup, and a client holding yesterday's
answer would open an editor whose controls promise what the instance now
refuses.

> ⚠️ This endpoint is public and unauthenticated, so **the credentials of a demo
> instance are published to anyone who asks**. That is the point — the sign-in
> form shows them — but it means the account they name is open to the world,
> the PocketBase admin included. Only ever point them at an instance you are
> content to publish whole.

### What a demo instance refuses

On an instance started with `FAASBOX_DEMOMODE=true`, `GET`, `HEAD` and `OPTIONS`
behave exactly as documented above. **Every other method answers `403`**,
whatever the endpoint:

```json
{
  "error": "this instance is a read-only demo"
}
```

That covers `POST /invoke/{idOrName}`, the whole of [Manage Functions](#3-manage-functions),
uploading and deleting a [function's files](#10-read-upload-and-delete-a-functions-files),
adding, replacing and deleting the [accounts of a public page](#16-protect-a-public-page),
[Create an API key](#7-create-api-key), `/mcp`, and PocketBase's own
collections API — the admin at `/_/` reads normally and writes nothing.

Three exceptions let a visitor in and keep the editor alive, and they are named
one by one rather than by prefix: `POST /api/collections/_superusers/auth-with-password`,
`POST /api/collections/_superusers/auth-refresh` and `POST /api/realtime`.

**[OAuth](#6-oauth-authorization) is a mixed case**, since only three of its
eight endpoints carry a `POST`. `/oauth/register`, `/oauth/token` and the
consent decision fall with everything else. `GET /oauth/authorize` is refused
too, by name: it records a pending authorization request before redirecting, so
it writes despite its method — and a demo instance no longer runs the hourly
pass that would collect those records. The three discovery documents and the
consent-request lookup stay open; they only read, and the `/agents` page reads
one of them to know what this instance supports.

The practical effect is that no agent can authorize itself against a demo
instance, and none can call it: every MCP message is a `POST`.

**The [public route](#14-public-route) is served**, on `GET` and `HEAD`; its
other methods fall with the rest. It runs code on a `GET`, and that is the one
read a demo cannot leave as it is: on an ordinary instance the run writes an
entry carrying the visitor's request. On a demo it writes nothing — the run is
not recorded, and the history stays as it was seeded. A page protected by
accounts still asks for them.

Nothing else changes: no collection gains an access rule, and the session a
visitor opens is an ordinary superuser session.

---

## 13. Instance Version
**Endpoint**: `GET /api/faasbox/version`

**Requires Superuser Authentication** (PocketBase standard `Authorization: Bearer <token>`). An API key is refused with `401`, whatever its scope.

Says which build of FaaSBox answers. The editor shows it beside the **FaaSBox** title of its header once you are signed in.

- **Response**: `200 OK`
    ```json
    {
      "version": "0.7.2"
    }
    ```

A released image answers with its tag, without the leading `v`. Anything built another way — `go run`, or a `docker build` without `--build-arg FAASBOX_VERSION=...` — answers `"dev"`.

It is not a field of [Instance Mode](#12-instance-mode) on purpose: that endpoint is public, and a version handed to anyone who asks tells a scanner which known flaws to try.

---

## 14. Public Route
**Endpoint**: `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE` `/f/{idOrName}`, and `GET`, `HEAD` on what is under it — **on the pages host only**

**No API key.** A function carrying [accounts](#16-protect-a-public-page) asks for HTTP Basic credentials (RFC 7617); one carrying none asks for nothing.

Runs a function that a trigger of kind `"route"` publishes, for anyone who asks — or, on a protected page, for anyone who signs in — and answers with the response the function describes. When the function has a `public/index.html`, `GET` and `HEAD` get that page instead. It is the one route into a function that takes no key; see [Serving a Public Page](03-writing-functions.md#serving-a-public-page) for the function's side. The same trigger serves the files of the function's `public/` folder, without running anything: see [Files of the site](#files-of-the-site) below.

- **Where**: only on the host [`FAASBOX_PAGES_URL`](10-deployment.md#serving-public-pages) names, compared with the `Host` header as received. On that host nothing else answers — not the Editor, not `/api/`, not the admin, all `404`. On every other host, `/f/` answers `404` and runs nothing. Without the variable, no function is served: `/f/` answers `404` on every host and every method. A [demo instance](#what-a-demo-instance-refuses) serves it too, on `GET` and `HEAD`: the other methods answer `403` there, and no run is recorded in the execution history.
- **Path Parameter**: `{idOrName}`, resolved by the [same rule](#which-one-the-segment-designates) as everywhere else.
- **Request Body**: same rules as [Invoke a Function](#1-invoke-a-function) — valid UTF-8, `FAASBOX_MAX_BODY_SIZE` at most, `400` and `413` otherwise.
- **What the function receives**: the same envelope as `/invoke`, with `"trigger": "route"`, the method used, and `path` set to the path asked for, `/f/{idOrName}` or `/f/{idOrName}/`. `x-api-key`, `authorization`, `cookie` and `proxy-authorization` are removed. On a protected page, `"user"` carries the name the visitor signed in with; the password never enters.
- **Response**: what the function's [response envelope](03-writing-functions.md#serving-a-public-page) says — its status, its headers, its body as is. `Content-Length` is computed by the server. No `content-type` means `text/plain; charset=utf-8`.
- **`OPTIONS`** never reaches the function: the server's CORS layer answers a preflight with `204` itself. A response to a request carrying `Origin` gets `Access-Control-Allow-Origin: *`, which the function's own `headers` may override.
- **Error Codes** — every body is fixed or names one of the server's own rules, never what the function wrote:
    - `400`: The request body is not valid UTF-8.
    - `401`: `{"error":"authentication required"}` with `WWW-Authenticate: Basic realm="{idOrName}", charset="UTF-8"` — the page is protected, and the request carried no credentials, malformed ones, an unknown name or a wrong password. The four are indistinguishable on purpose. The function does not run, no execution slot is taken, and nothing is written to the execution logs. Nothing limits the number of attempts.
    - `404`: `{"error":"not found"}` — no such function, no **active** route on it, or a malformed segment. The three are indistinguishable on purpose, and none of them is written to the execution logs. A protected page that does not exist answers `404` too, before any credential is weighed.
    - `413`: Request body too large.
    - `429`: Every execution slot is taken. `/f/` shares them with `/invoke` and the triggers (`FAASBOX_MAX_CONCURRENCY`).
    - `500`: `{"error":"function failed"}` — the function threw, exited non-zero, or its dependencies could not be installed.
    - `502`: The function's output is not a valid response envelope, or was cut at the capture limit. The message names the rule.
    - `504`: `{"error":"function timed out"}` (> 30s).

Every request that reaches a function is recorded in the [execution logs](07-execution-logs.md) with `trigger: "route"`, its envelope included — except on a demo instance, which records none.

```bash
curl -i https://pages.example.com/f/hello?name=Ada
curl -i -u alice:s3cret https://pages.example.com/f/dashboard
```

### Files of the site

| Request | Answer |
|---|---|
| `GET`, `HEAD` `/f/{idOrName}` | `301` to `{idOrName}/` when `public/index.html` exists, or the function when there is none |
| `GET`, `HEAD` `/f/{idOrName}/` | `public/index.html`, or the function when there is none |
| `POST`, `PUT`, `PATCH`, `DELETE` `/f/{idOrName}` or `/f/{idOrName}/` | the function |
| `GET`, `HEAD` `/f/{idOrName}/css/site.css` | `public/css/site.css`, or `404` |
| `GET`, `HEAD` `/f/{idOrName}/blog/` | `public/blog/index.html`, or `404` |
| `GET`, `HEAD` `/f/{idOrName}/blog`, when `public/blog` is a folder | `301` to `blog/` |
| any other method below `/f/{idOrName}/` | `404` |

- **A function whose script is disabled** answers `404` wherever the table says *the function*.
- **Nothing runs below `/f/{idOrName}/`.** A path that names no file is a `404` from the server. No execution slot is taken, nothing is written to the [execution logs](07-execution-logs.md), and a file is served while every slot is busy.
- **The two redirects are relative** and keep the query string.
- **Not served**, all `404`: anything outside `public/`, a name starting with a dot — except `.well-known` at the top of `public/` —, a symbolic link that leaves `public/`, anything that is not a regular file, the content of a folder without an `index.html`. When `public` itself is a symbolic link, nothing is.
- **Caching**: a file carries an `ETag`, a `Last-Modified` and `Cache-Control: no-cache`, so a browser keeps it and asks every time whether it changed; `If-None-Match` on an unchanged file answers `304`. The redirects carry the same `Cache-Control`. On a protected page it is `private, no-cache`. `Range` requests answer `206`.
- **Content type**: from the extension, or from the first bytes when the extension is unknown.
- **Not in a frame on another site**: a file carries `X-Frame-Options: SAMEORIGIN`, which cannot be lifted. A function can override that header for its own page, in its response envelope.
- **On a protected page**, every address above answers the same `401` without valid credentials, whether or not a file is there.
- **Codes**: `200`, `206`, `301`, `304`, `401`, `404`, `416` for a range past the end of the file, and `500` with `{"error":"cannot read the file"}` when the server is short of a resource of its own. A download that takes more than five minutes is cut.

---

## 15. Agent Guide
**Endpoint**: `GET /llms.txt`

**No Authentication Required.**

The guide an AI agent reads when it holds an API key but no MCP client — see [Without MCP](13-ai-agents.md#without-mcp-a-key-and-llmstxt). Markdown, served as `text/plain; charset=utf-8`, opening on the instance's title and a quoted summary, as the [llms.txt](https://llmstxt.org) proposal lays out.

- **What it carries**: how to call this instance — the `X-API-Key` header, the `canManage` flag —, the routes of sections 1 to 4 with their bodies and the codes that matter, the four on a function's files (sections 9 and 10) and where the ones under `public/` are served, the three on the accounts of its page (section 16), the contract for writing a function, and where this instance serves its [public pages](#14-public-route), or the fact that it serves none. When [`FAASBOX_OPERATOR_NOTE`](04-environment-variables.md#server-configuration-variables) is set, the operator's note comes right after the summary. The contract is the text the [MCP endpoint](#5-mcp-endpoint) hands a session, what a public route publishes included — over MCP, that part comes with the tools that write a trigger —, except for its last point: there, the tool merges what the agent left out; here, `PUT` replaces the whole function, and the guide says so.
- **What it leaves out**: the server version, which is not public (see [Instance Version](#13-instance-version)), and any address taken from the request. Its paths are relative to wherever it was fetched from.
- **Composed once, at startup**: it follows the version of the server answering, and the instance name, the operator's note and the pages host the server was started with.
- **Where**: on every host but the pages host, which serves `/f/` and nothing else. A demo instance serves it too; nothing it describes can be written there.

```bash
curl https://your-instance/llms.txt
```

---

## 16. Protect a Public Page
**Endpoints**:

- `GET /api/faasbox/functions/{idOrName}/page-accounts`
- `PUT /api/faasbox/functions/{idOrName}/page-accounts`
- `DELETE /api/faasbox/functions/{idOrName}/page-accounts?username={name}`

**Authentication**: an API key carrying `canManage`, or a superuser session — the same as [Manage Functions](#3-manage-functions), scope included: a key restricted to some functions manages the accounts of those, and is refused `403` on the others.

The accounts of a function decide who may open its [public route](#14-public-route). A function carrying at least one asks every visitor for a username and a password; one carrying none serves its page to anyone. They are written one at a time — a `PUT` adds or replaces one account, a `DELETE` removes one — and nothing replaces the whole set, so a client that does not know every account cannot erase them by accident. They are not part of the function the management routes publish: a `PUT` on the function leaves them alone.

The username travels in the body or in the query, never in the path. In the query of a `DELETE`, percent-encode it — `encodeURIComponent` in a browser, `--data-urlencode` with `curl -G` —: a raw `;`, `&` or `+` changes what the server reads, and a name may carry any of them. It cannot be empty, contain `:` or a control character, or be longer than 255 bytes; anything else is accepted — a space, an accent, an `@`. The password cannot be empty or longer than 72 bytes, and has no minimum length. It is stored as a hash, and **no route ever returns it**: a password that is lost is replaced, never read back.

- **List** — `GET`, answers `200`, sorted by username:
    ```json
    {
      "accounts": [{ "username": "alice", "created": "2026-12-07T10:00:00Z", "updated": "2026-12-07T10:00:00Z" }],
      "count": 1
    }
    ```
    An empty list is a page open to anyone (as long as a route is active).
- **Add or replace** — `PUT`, body `{"username": "alice", "password": "..."}`. Answers `201` with the account when the name is new, `200` when it existed and its password was replaced.
- **Delete** — `DELETE ?username=alice`, answers `204`. Deleting the **last** account opens the page to anyone who has its address again.

What a function protected this way receives, and what a visitor sees, are in [Public Route](#14-public-route).

| Code | Body | When |
|---|---|---|
| `200` | the account, or the list | a password replaced, or a listing |
| `201` | the account | a new account |
| `204` | — | an account deleted |
| `400` | `{"error":"Invalid JSON body"}` | the `PUT` body cannot be read |
| `400` | `{"error":"invalid username"}` | the name breaks the rule above |
| `400` | `{"error":"invalid password"}` | the password is empty or longer than 72 bytes |
| `400` | `{"error":"missing username"}` | `DELETE` without `username` |
| `403` | — | the key lacks `canManage`, or its scope does not reach the function |
| `404` | `{"error":"Function not found"}` | no such function |
| `404` | `{"error":"account not found"}` | no account of that name on the function |

```bash
curl -X PUT https://your-instance/api/faasbox/functions/dashboard/page-accounts \
  -H "X-API-Key: fbx_..." -d '{"username":"alice","password":"s3cret"}'
curl -X DELETE "https://your-instance/api/faasbox/functions/dashboard/page-accounts?username=alice" \
  -H "X-API-Key: fbx_..."
```

---

## Internal Collections API
Since FaaSBox is built on PocketBase, you can also use the standard PocketBase Web APIs to manage the collections (`faasbox_api_keys`, `faasbox_triggers`, `faasbox_logs`, `faasbox_functions`, `faasbox_page_accounts`, and — on an instance that publishes its address — `faasbox_oauth_clients` and `faasbox_oauth_grants`).

Refer to the [PocketBase API Documentation](https://pocketbase.io/docs/api-records/) for details on listing, creating, and updating records in these collections. **Note**: these collections have `nil` API rules, so **only a superuser reaches them** — and a superuser token is full power over the instance: dropping collections, reading every secret in clear, changing the password.

For writing functions, prefer [Manage Functions](#3-manage-functions) above; for reading their history, prefer [Read a Function's Logs](#4-read-a-functions-logs). Both need an API key rather than that token, and both publish a contract rather than the record: the internal columns (`env`, `bunLock`, and whatever the install machinery adds next) can change without breaking what you built on them.
