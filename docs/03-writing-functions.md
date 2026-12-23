# 03 - Writing Functions

FaaSBox uses **Bun** as its runtime, which means you can write modern TypeScript or JavaScript with native support for ESM, top-level await, and npm packages.

## Naming Rules

A function's name is what callers put in the URL — `POST /invoke/my-function`. It therefore has to be a clean URL path segment, and must follow these rules:

- **Allowed characters**: letters (`a-z`, `A-Z`), digits (`0-9`), and hyphens (`-`).
- **Must start and end** with a letter or digit (not a hyphen).
- **Maximum length**: 64 characters.

Examples:

| Name           | Valid?                       |
| -------------- | ---------------------------- |
| `my-function`  | Yes                          |
| `hello123`     | Yes                          |
| `a`            | Yes                          |
| `-my-function` | No (starts with a hyphen)    |
| `my-function-` | No (ends with a hyphen)      |
| `my_function`  | No (underscores not allowed) |

These rules are **enforced when you save**, not merely recommended. A name outside them is refused with a `400` whose message quotes the name and restates the rule, and nothing is written — the same refusal from the editor, from the [management API](09-api-reference.md) and from the PocketBase admin UI. Renaming is checked the same way, so the function keeps the name it had. In the editor, the dialog that creates a function shows these rules under its field, and a refused name is said there, without closing it: you fix the name in place instead of typing it again.

## Basic Structure

A function is an `index.ts`, written in the **Script** tab of the editor.

```typescript
// index.ts

// 1. Read the envelope from stdin, then its body — which is a string
const req = JSON.parse(await Bun.stdin.text());
let data = {};
try {
  data = JSON.parse(req.body || "{}");
} catch (e) {
  console.error("Failed to parse the body:", e);
}

// 2. Business Logic
const result = {
  hello: data.name || "world",
  received: data,
};

// 3. Return output via stdout (JSON)
console.log(JSON.stringify(result));
```

Two parses, not one, and that is deliberate — see [The Input Envelope](#the-input-envelope) below.

**A new function does not start empty.** Creating one from the Editor fills the **Script** tab with a working example that reads all four sources — the body, a header, a secret and the trigger — one variable each, gathered into the answer on the last line. It runs on the first click, because the Editor is set up around it: the Runner starts on a body and an `X-Header-Name` header the example reads, and the function is created holding the `SECRET` variable it reads, on a stand-in value. Delete the lines you do not need; the variable deletes from the **Environment** tab like any other.

You do not have to type that skeleton from memory either: in the **Script** tab, type `faasbox` and the completion popup offers it as `faasbox-handler`. The individual steps are there too — `faasbox-input` to read the envelope and its body, `faasbox-output` to return a JSON result, `faasbox-log` to write to stderr, and `faasbox-env` to read a secret.

> **Disabling the script un-serves the function.** At the top of the **Script** tab, check **Disable script** and save: `index.ts` leaves the disk, the code editor turns read-only, and `POST /invoke` answers `404` until you uncheck the box and save again. The script itself is kept: unchecking the box runs it again as it was. The function stays listed, and its [site](#serving-a-site-from-public), if it has one, stays online. Nothing else is lost: the record, its secrets, its triggers, its folder and its installed dependencies all stay where they are.
>
> **An empty script is refused** while the box is unchecked: spaces and blank lines count as empty, and saving answers with an error that points at the box. A function that should run no code says so with the box, not with an empty tab.

## Input and Output

- **Input**: An envelope describing the call, passed as JSON to `stdin`. Read it with `Bun.stdin.text()` and parse it — see [The Input Envelope](#the-input-envelope).
- **Output**: Anything written to `stdout` is captured and returned as the `result` field in the API response. We highly recommend returning a JSON string. On a [public route](#serving-a-public-page), `stdout` describes the HTTP response instead.
- **Logs**: Anything written to `stderr` (e.g., `console.error()`) is captured in the `stderr` field of the response and saved to the execution logs.

## The Input Envelope

`stdin` carries an envelope, not the raw payload. A function is therefore told *how* it was called and not only what it was sent — which is what makes a signed webhook verifiable, and what lets a function wired on two schedules know which one woke it.

Its shape follows the trigger.

**An HTTP call** — `POST /invoke/{name}`:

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

**A trigger** — a cron schedule, or the server coming up:

```json
{ "trigger": "cron", "triggerName": "nightly at 3", "body": "{\"full\":true}" }
```

`trigger` is `startup` instead of `cron` for a [startup trigger](05-triggers.md#running-at-startup); everything else is identical.

**A visitor on a public route** — `/f/{name}` on the pages host, with no key: the same shape as an HTTP call, with `"trigger": "route"` and the method the visitor used (see [Serving a Public Page](#serving-a-public-page)). When the page is [protected by accounts](05-triggers.md#protecting-the-page-with-accounts), the envelope also carries `"user"`, the name the visitor signed in with:

```json
{ "trigger": "route", "method": "GET", "path": "/f/dashboard", "query": {}, "headers": { "accept": "text/html" }, "body": "", "user": "alice" }
```

`"user"` is there on a protected page only. An open page, `/invoke`, a trigger and an agent never carry it. The password never reaches the function: the `authorization` header is one of the four that are always stripped.

**An AI agent**, through the [MCP endpoint](13-ai-agents.md) — no HTTP request is behind the call, so nothing is invented to describe one:

```json
{ "trigger": "mcp", "body": "{}" }
```

### `body` Is Always a String

Whatever the trigger, `body` is a **string**, and it carries what was sent **byte for byte**. FaaSBox never parses it for you:

```typescript
const req = JSON.parse(await Bun.stdin.text());
const data = JSON.parse(req.body); // only when you expect JSON
```

That is one parse more than before, and it buys two things. A body the server had parsed and re-serialised would fail every **HMAC signature check** — Stripe, GitHub, Shopify and Slack all sign the exact bytes they send. And a body that is not JSON at all — plain text, XML, `application/x-www-form-urlencoded` — reaches your function intact instead of being refused on the way in.

Two absences to know:

- An HTTP call with **no body** gives `""`, never `"{}"`. Guard with `req.body || "{}"` if you parse unconditionally.
- A trigger with **no payload** gives `"{}"` — that is what an empty payload has always normalised to.

### The Rules for `headers` and `query`

- **Header names are lowercased.** HTTP declares them case-insensitive, so read `req.headers["stripe-signature"]`, never `req.headers["Stripe-Signature"]`.
- **A repeated name becomes one comma-joined value**, in the order received: `?tag=a&tag=b` gives `"a, b"`, and so does the same header sent twice. Both objects stay flat, string to string.
- **`query` is `{}`** when the URL carried no query string.
- **Four headers never reach your function**, whatever their casing: `x-api-key`, `authorization`, `cookie` and `proxy-authorization`. They are what proves who the caller is, and FaaSBox does not hand a caller's credentials to the code being called — nor write them to the [execution logs](07-execution-logs.md), which store the envelope. There is no setting for this.

### A Body That Is Not Text Is Refused

The envelope is JSON, and JSON carries text. A request body that is not valid **UTF-8** is refused with a `400` before anything runs, rather than being silently mangled on the way in. Genuinely binary payloads are not a case FaaSBox serves today.

### Verifying a Signed Webhook

The whole point, in one function:

```typescript
const req = JSON.parse(await Bun.stdin.text());

const signature = req.headers["x-hub-signature-256"] ?? "";
const expected =
  "sha256=" +
  new Bun.CryptoHasher("sha256", process.env.WEBHOOK_SECRET).update(req.body).digest("hex");

if (signature !== expected) {
  console.error("bad signature");
  process.exit(1);
}

const event = JSON.parse(req.body);
console.log(JSON.stringify({ ok: true, type: event.type }));
```

`req.body` goes into the hash **untouched**. Parsing it first and re-serialising it would change a space or a key order and break the comparison.

### When the Output Is Too Big

Each stream is captured up to **1 MB** by default (see [Technical Limits](#technical-limits)). Past it, the rest is dropped and the response carries `"truncated": true`. The bound applies per stream: `stdout` and `stderr` each get their own megabyte.

> **Changed default.** The capture limit used to be 10 MB. It is now 1 MB, matching the request body limit — there was no reason to accept ten times more on the way out than on the way in. A function that returns between 1 and 10 MB now gets cut where it used to pass whole. If that is your case, raise `FAASBOX_MAX_OUTPUT_SIZE` on the server.

If your function writes JSON and the cut lands mid-document, the result is unusable: FaaSBox refuses it with a `502` instead of handing back the surviving fragment as a plain string. The error message states the effective limit and names the variable that raises it, `FAASBOX_MAX_OUTPUT_SIZE` — set it on the server and restart. Returning less data works too, and is usually the better fix.

Free-text output is not affected as long as it fits under the limit: it comes back as a raw string, exactly as before.

## Serving a Public Page

A function with a **public route** trigger ([05 - Triggers](05-triggers.md#public-route)) answers anyone, without a key, at:

```
https://<pages host>/f/<name-or-id>
```

It is the one way into a function that asks for no key: a page for a browser, a webhook from a sender that cannot set `X-API-Key`, a redirect. A page made of files that never change — HTML, stylesheets, images, fonts — needs no code at all: see [Serving a Site from `public/`](#serving-a-site-from-public). It is served only on the host `FAASBOX_PAGES_URL` names, never beside the Editor — see [10 - Deployment](10-deployment.md#serving-public-pages) for why.

On that route `stdout` is not wrapped in `{function, result}`: it **describes the response**, in an envelope that mirrors the one on `stdin`.

```json
{ "status": 200, "headers": { "content-type": "text/html; charset=utf-8" }, "body": "<h1>Hello</h1>" }
```

| Field          | Rule                                                                                                       |
| -------------- | ---------------------------------------------------------------------------------------------------------- |
| `body`         | Required. A string, written out exactly as given.                                                          |
| `status`       | Optional. An integer from 200 to 599. Defaults to `200`.                                                   |
| `headers`      | Optional. A flat object of strings. Without `content-type`, the response is `text/plain; charset=utf-8`.  |
| `bodyEncoding` | Optional. `"base64"` decodes `body` into bytes — an image, a PDF.                                          |

A page:

```typescript
const req = JSON.parse(await Bun.stdin.text());
const name = escapeHtml(req.query.name ?? "world");

console.log(JSON.stringify({
  headers: { "content-type": "text/html; charset=utf-8" },
  body: `<h1>Hello ${name}</h1>`,
}));

function escapeHtml(s: string): string {
  return s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
}
```

A redirect:

```typescript
console.log(JSON.stringify({ status: 302, headers: { location: "https://example.com" }, body: "" }));
```

> **Escape what you echo.** A page that writes a query parameter, a header or the body back into HTML without escaping it lets anyone who sends a link run their script on your pages host. The host is kept apart from the Editor so that such a slip cannot reach your session — it still reaches your visitors.

A page can be kept for a few people by giving the function accounts ([Protecting the Page with Accounts](05-triggers.md#protecting-the-page-with-accounts)). The function then runs only for a visitor who signed in, and reads who it is in `req.user` — escape it like anything else you echo:

```typescript
const req = JSON.parse(await Bun.stdin.text());
console.log(JSON.stringify({
  headers: { "content-type": "text/html; charset=utf-8" },
  body: `<h1>Hello ${escapeHtml(req.user ?? "visitor")}</h1>`,
}));
```

### What Is Refused

The envelope is read strictly. A run that prints anything else is answered with a `502`, and the message names the rule broken — never what the function printed. Refused:

- `stdout` that is not one JSON object, or that holds anything after it;
- an unknown field: `{"ok": true}` is an ordinary result, not an empty page. Names are case-sensitive, so `Body` or `STATUS` is an unknown field too;
- `body` missing or not a string, `status` not an integer between 200 and 599, a `bodyEncoding` other than `base64`, a `body` that is not valid base64;
- a header the server sets itself: `content-length`, `transfer-encoding`, `connection`, `keep-alive`, `upgrade`, `te`, `trailer`;
- a header name that is not a valid HTTP token, a value containing CR, LF or NUL, or the same header twice under two casings;
- an output cut at the [capture limit](#when-the-output-is-too-big), whatever its shape: a truncated page is never served.

The run is recorded as an `error` in the execution logs, and the server log says which rule was broken — and which field or header — next to the function's name.

A few things are not refused, but do not do what you might expect:

- **One value per header.** `headers` is flat, so a page sets one `set-cookie` at most.
- **`204` and `304` carry no body.** Whatever `body` holds is dropped, as HTTP requires.
- **`OPTIONS` never reaches the function.** A CORS preflight is answered by the server itself with `204`. A response to a cross-origin request carries `access-control-allow-origin: *`, which the function may override in its `headers` on a simple request.
- **`HEAD`** runs the function like a `GET`; the body is dropped on the way out.

### Serving a Site from `public/`

Put files in the `public/` folder of a function, and its public route serves them as they are, at the function's address followed by their path:

| File | Address |
| ---- | ------- |
| `public/index.html` | `https://<pages host>/f/<name-or-id>/` |
| `public/css/site.css` | `https://<pages host>/f/<name-or-id>/css/site.css` |
| `public/blog/index.html` | `https://<pages host>/f/<name-or-id>/blog/` |

Nothing runs: the server reads the file itself. A page with twenty images costs no execution slot and writes no execution log, where producing each of them from a function would take twenty runs.

**To publish a site**, create a function, check **Disable script** at the top of its **Script** tab and save, add a [public route](05-triggers.md#public-route), and upload the files — from the [Files tab](#putting-files-there), with the [file endpoints](09-api-reference.md#uploading), or by asking an AI agent. Files go up one at a time; folders are created as needed. Uploads share the [rate limit](06-api-keys-and-security.md#5-rate-limiting) of `/api/`, 300 requests per 10 seconds by default, which a script sending a large site has to respect. A site is not replaced as a whole either: a visitor who comes while you upload can see some files old and some new.

**Link with relative paths.** Your site lives under `/f/<name-or-id>/`, not at the root of the host. Write `css/site.css` or `../img/logo.png`; a link starting with `/`, like `/css/site.css`, leaves your site and answers `404`. Site generators often write links that start with `/`: look for a setting called *base*, *base URL* or *public path*, and give it a relative value (`./` for Vite) or `/f/<name>/`.

**Everything in `public/` is public.** Whoever can open the page can read every file of the folder, linked or not. Never put a secret, a database or a source file there — and remember that whatever your function writes into `public/` is published too. Accounts protect the files along with the page ([Protecting the Page with Accounts](05-triggers.md#protecting-the-page-with-accounts)).

Three rules complete the picture:

- **Names starting with a dot are not served**: `.env` or `.git` answer `404`. The one exception is `.well-known/` at the top of `public/`, where `security.txt` and proofs of domain ownership live.
- **A folder is never listed.** Without an `index.html`, it answers `404`. A path that names no file answers `404` too: your function does not run for it.
- **A function can have both a script and a site.** When `public/index.html` exists, a visit (`GET` or `HEAD`) shows it, with or without the trailing slash: `/f/<name>` redirects to `/f/<name>/`. The script answers `POST`, `PUT`, `PATCH` and `DELETE` at either address, so a form in your page can post to it. Without `public/index.html`, the script answers everything.

> **Adding `public/index.html` takes the visits away from your script.** Some callers use `GET` and expect the script: an OAuth provider sending the user back with `?code=…`, a service that checks your webhook address before using it. They would receive the page, with a `200` and no error. Keep such a script in a function that has no `public/index.html`.

There is no rewriting for single-page applications: an address your client-side router invented answers `404` when it is opened directly. Use a router that keeps its state after a `#`.

### When It Fails

The visitor is anyone, so a failure tells them nothing about the function:

| Case                                                              | Status | Body                             |
| ----------------------------------------------------------------- | ------ | -------------------------------- |
| No such function, no active public route, or a malformed name     | 404    | `{"error":"not found"}`          |
| Every execution slot taken                                        | 429    | a fixed message                  |
| The function threw, exited non-zero, or its dependencies failed   | 500    | `{"error":"function failed"}`    |
| The run passed 30 seconds                                         | 504    | `{"error":"function timed out"}` |
| `stdout` is not a valid response envelope                         | 502    | the rule broken                  |

A function without an active public route and a function that does not exist answer the same thing. What the function wrote to `stdout` and `stderr` is in the [execution logs](07-execution-logs.md), with `route` as the trigger.

## Handling Dependencies

To use npm packages, give your function a `package.json` — the **package.json** tab of the editor, next to the script. A function that uses dependencies is therefore two files:

```text
index.ts        your code
package.json    your dependencies
```

**package.json example:**

```json
{
  "name": "use-moment",
  "dependencies": {
    "moment": "^2.30.1"
  }
}
```

**index.ts example:**

```typescript
import moment from "moment";

console.log(
  JSON.stringify({
    now: moment().format("MMMM Do YYYY, h:mm:ss a"),
  }),
);
```

### How Dependency Installation Works

- FaaSBox automatically detects the `package.json`.
- **Saving** your function runs `bun install` in its directory, in the background. The save returns immediately — you do not wait for the install.
- The corollary matters: an edited `package.json` that has not been saved installs **nothing**. The dependency is on your screen and nowhere else, which is why the editor shows a banner until you save.
- It caches the `node_modules` and only re-installs when the dependency spec changed. Editing your script alone never triggers an install.
- When it does re-install, it **starts from an empty `node_modules`**: the old one is deleted first. This is what makes a dependency you removed from your `package.json` actually go away — `bun` on its own updates the lockfile but leaves the package folder behind, still importable, until the next restart on a fresh machine breaks the import for you.
- The flip side: **a failed install leaves your function with no dependencies at all.** It used to keep running against the previous `node_modules`; it no longer does. A typo in a package name, once saved, breaks the function — HTTP calls and cron runs alike — until you fix the `package.json`. Fixing it and saving starts a clean install and puts the function back.
- If an invocation arrives before the install is done, it waits for it rather than failing.
- **After a restart**, FaaSBox reinstalls what the machine lost on its own, in the background, one function at a time. The server answers straight away — the pass does not hold it up — and the editor shows each function go from `installing` to `ready` while it runs.
- An invocation still installs on its own when needed, as a fallback: a `node_modules` removed by hand, or a startup install that failed. In that case, and only then, the caller waits for the install.
- **Timeout**: The installation process has a 60-second timeout. Past it the install is stopped and reported as a timeout, in those words — raise nothing, split your dependencies or drop the heaviest one. The 60 seconds cover `bun install` itself: a call that had to queue behind another install of the same function is not charged for the wait.

### Your Versions Stay Put

`"^1.11.0"` accepts any 1.x release, so the same `package.json` could install a different version tomorrow. It does not: the first install records the exact versions it resolved, and every install after that reuses them.

The pinning **survives a redeployment**. FaaSBox keeps it with your function rather than on the machine, so a restart on a fresh filesystem reinstalls the versions you have been running, not whatever is newest.

A version range is only re-resolved when you **change your `package.json`**. Adding a dependency resolves that one and leaves the others exactly where they were.

There is nothing to do and nothing to look at: no file to commit, no file to edit, no setting. The flip side is that a function stays on its versions until you touch its `package.json` — including for a patch release you would have wanted. Editing the `package.json` and saving is how you ask for a refresh.

### Following the Installation

The **package.json** tab of the editor shows where the install stands, right above the code. It updates **on its own**, without reloading the page: the server pushes each change as it happens, so a save that changes your dependencies shows the install start, run and finish while you watch. A save that leaves them alone — a script edit, a secret, a cron trigger — moves nothing there: with no install to run, the panel keeps saying what it already said. A function with no `package.json` shows nothing at all.

A failed install is shown there in full, with the `bun` output preformatted in a scrollable block — the same text the record carries.

The same information lives on the function record, in two fields:

| `depsStatus` | Meaning                                                                                   |
| ------------ | ----------------------------------------------------------------------------------------- |
| _(empty)_    | The function declares no `package.json`.                                                  |
| `pending`    | The install has been requested, or was interrupted before it could finish and is still owed. |
| `installing` | `bun install` is running.                                                                 |
| `ready`      | `node_modules` matches the current dependencies.                                          |
| `error`      | The last install failed — `depsError` says why.                                           |

Both fields are written whichever way the install was triggered: by saving the function, by the startup pass, or by an invocation that had to install on its own. A `ready` left behind by a restart on a fresh filesystem is therefore corrected within seconds of the server coming back, without waiting for anyone to call the function.

An install that never got to finish — the server shut down, or the HTTP call that triggered it was abandoned — goes back to `pending`, never to `error`. Nothing is wrong with the dependencies in that case: the work is simply still owed, and the next call or the next startup does it.

`depsError` opens on one of three things:

- **`dependency install timed out`** — the 60 seconds ran out.
- **`dependency install was killed by the system…`** — something outside stopped the process, most often the machine running out of memory. Nothing can say which for certain: a killed process leaves no note.
- Anything else — `bun`'s own output, which names the package or the lockfile at fault.

The output kept is the **end** of the install, not its beginning: `bun` prints its progress first and its failure last. A long install that overflows the field opens on a `...[truncated, N bytes total]` marker saying how much was dropped ahead of what you are reading.

Both fields are also readable from the PocketBase admin UI, in the `faasbox_functions` collection — useful when you want the raw value rather than the editor's rendering.

## What the Function's Folder Holds

Every function has a folder of its own on the server. FaaSBox writes into it: `index.ts` and `package.json` on every save, `bun.lock` once an install has resolved your versions, and `node_modules/` once `bun install` has run.

The **Files** tab of the editor browses that folder as it is on disk right now. That is its whole point: the other tabs show what the database holds, this one shows what the machine actually has. It is where you look when an install behaved strangely, when you want to know which version of a package really landed, or when you want to read a file out of `node_modules` without opening a shell in the container — which, on an ephemeral host, you may not be able to do at all.

Navigation is what you expect: the current path is shown at the top, a button goes back to the parent folder, and each level lists its folders first and its files after, both by name. A folder's name is underlined, like a link, and its line carries how many entries it holds, `node_modules` included — a number worth knowing before you click into it. Clicking a file shows it on the right, with a **Download** button.

Two files are shown differently:

- A **binary** file is not printed. The verdict is a NUL byte in its first kilobytes, not its extension — `node_modules/.bin` is full of files with no extension at all. Download it to inspect it.
- A file **larger than 256 KB** (`FAASBOX_MAX_FILE_VIEW`) is not printed either, and the message says how big it is. The limit is on what gets displayed, never on what gets downloaded: the **Download** button works whatever the size.

> **Your working directory is the functions root, not your own folder.** A function that writes to a relative path — `Bun.write("cache.json", …)` — creates the file next to its folder, not inside it, so the Files tab will not show it. Build the path from `import.meta.dir`, which is your own folder, if you want the file to land where the tab looks.

### Putting Files There

At the root of the folder, the tab also takes files of your own — a CSV, a JSON file, a prepared SQLite database, an image — for your function to read. The `public/` folder takes files too, for anyone to read: they are the ones a public route [serves as a site](#serving-a-site-from-public). The **public/** button of the root leads there, even before the folder exists; the first upload creates it. **Upload** sends a file into the folder you are looking at; uploading a name that already exists asks before replacing it. A file the server marks as yours shows a **Delete** button next to **Download**, and deleting has no undo.

```typescript
const csv = await Bun.file(import.meta.dir + "/data.csv").text();
```

A name is yours to choose — spaces, accents, a leading dot — up to 255 bytes. Four names are refused at the root, because FaaSBox writes or installs them itself: `index.ts`, `package.json`, `bun.lock` and `node_modules`, whatever their case. In `public/` they are ordinary names. Any name starting with `.faasbox-` is refused everywhere. Editing the managed files stays where it belongs: `index.ts` in the **Script** tab, `package.json` in its own; emptying `node_modules` is not something you ask for here, saving a `package.json` is what triggers an install. A file is uploaded up to 32 MB by default (`FAASBOX_MAX_UPLOAD_SIZE`). Uploading goes to the root, or to `public/` and the folders in it: the button is disabled anywhere else. The tab does not create folders inside `public/`; the [upload endpoint](09-api-reference.md#uploading) and an AI agent do, from the path they are given.

**An uploaded file lives on the instance's disk, and only there.** It is not stored in the database and nothing backs it up: it lasts as long as that disk does. On a host that keeps the disk between restarts — a server of your own, or a container with a [persistent volume on the functions folder](10-deployment.md#persistence) — it stays. On a platform that hands you a fresh disk at every deployment, it is gone after the next one, and a function reading it fails until you upload it again. Backing it up is yours to arrange, like any file on a server.

What a file holds is yours too. FaaSBox does not look inside: replacing a SQLite database while an old `-wal` file sits next to it, for instance, is yours to sort out — delete the `-wal` and `-shm` files first.

An AI agent connected to the instance can do the same — list, read, upload and delete — through its file tools or the [file endpoints](09-api-reference.md#10-read-upload-and-delete-a-functions-files) with an API key.

### Writing to It Yourself

Nothing stops your function from writing into that folder, and **what it writes is still there on the next invocation**. Between two calls the folder is left alone: a restart rewrites `index.ts`, `package.json` and `bun.lock` from the database and touches nothing else, and an install wipes `node_modules` and nothing else. A file you put next to your script stays where you put it.

That is enough for a **local database**. `bun:sqlite` ships with Bun, so there is nothing to install and nothing to configure:

```typescript
import { Database } from "bun:sqlite";

const db = new Database(`${import.meta.dir}/data.sqlite`, { create: true });
db.exec("PRAGMA journal_mode = WAL");
db.exec("PRAGMA busy_timeout = 5000");
db.exec("CREATE TABLE IF NOT EXISTS hits (at TEXT NOT NULL)");
db.query("INSERT INTO hits (at) VALUES (?)").run(new Date().toISOString());
```

Three things come with it:

- **Concurrent invocations are concurrent processes.** Two calls arriving together are two `bun` processes opening the same file, not two handles inside one runtime. That is what the two `PRAGMA` lines above are for: WAL mode lets one read while another writes, and `busy_timeout` makes the loser of a write race wait rather than fail. WAL also puts a `-wal` and a `-shm` file beside your database, so the Files tab shows three entries where you wrote one. Closing the database — `db.close()`, which the snippet above leaves out — checkpoints the `-wal` back into the file and removes both.
- **Deleting the function deletes the folder**, database included. There is no undo, and the execution history goes with it.
- **FaaSBox neither backs it up nor restores it** — what your function writes there, and what you upload there alike. [Litestream](14-litestream-replication.md) replicates the database that holds your functions — not these folders. The folder lasts as long as the instance's disk: on a host whose filesystem does not survive a redeployment, it comes back empty and your function starts again on a blank database, unless the functions folder sits on a [persistent volume](10-deployment.md#persistence). What you keep there is yours to back up.

## Testing in the Editor

The FaaSBox Editor includes a built-in **Runner** panel that lets you test your function without leaving the browser.

1. Open your function in the Editor.
2. The **Runner** panel sits below the code. If it is folded, click the arrow at the right of its bar — or just click **Run**, at the right of the tab bar, which unfolds it. The tabs above fold the same way, with the arrow at the right of the tab bar, and the Runner then takes the whole height; clicking a tab unfolds them. The two are never folded at once: folding one unfolds the other.
3. Set the **headers** on the left, and type the **body** on the right (it defaults to `{}`).
4. Click **Run**. If you changed something, click **Save** first.

The result appears in the row underneath, and it belongs to that run alone: switch function and it clears rather than following you. What you see under a function is always that function's own output, or nothing at all. It carries:

- **Status** (success or error) and execution time.
- **Result**: the parsed stdout output.
- **stdout / stderr**: raw output streams, displayed separately.

### The Body and the Headers

The body is **free text**, sent exactly as typed. Nothing parses it on the way out, so a JSON object, a form, a plain sentence or a signed XML document are all things you can put there — and your function receives them in `req.body` byte for byte. A typo in JSON is no longer refused before the call: it surfaces where it belongs, in what your function answers.

The headers are yours to set, one name and one value per row, which is what makes a **signed webhook testable from the Editor**: paste the signature header your provider sends and verify it for real. Two rows are filled in for you and delete like any other: `Content-Type: application/json` — without it, a body sent as text announces `text/plain` — and the `X-Header-Name` header the example script of a new function reads.

**The body and the headers are saved with the function.** They are fields of it, like your script: switch to another function and you see that function's sample, come back and yours is where you left it. A rename carries it along, deleting the function takes it with it. The two rows and the body described above are written when the Editor creates the function, exactly as the example script is — so they are yours from the start, and clearing one clears it for good rather than bringing the example back.

The Editor is not the only author. A function written through the [management API](09-api-reference.md#3-manage-functions) or by an [agent](13-ai-agents.md) carries the sample its author sent, and none when they sent none — nothing is substituted for what nobody wrote. That is worth knowing when you open a function you did not write: the call in the panel is the one whoever wrote it says the function expects.

The body and each header list are capped at **16,384 characters**, which is generous for an example of a call and deliberately too small to be an archive of one — the sample travels with the function every time the Editor lists them. Over the cap, the save is refused and the message names the field.

Because they belong to the function, they are written by the same **Save** as the rest: change the body alone and **Save** appears at the right of the tab bar, exactly as it does for the script. Without saving, the sample is not lost — the call still goes out with what is on screen — it is simply not there the next time you open the function.

One thing to be clear about: an encrypted-at-rest field is not a vault. Anyone who can read this function reads its sample, and the Editor shows it to them. Paste the *shape* of the signed request you need to test, not a live secret — a production webhook secret, a real bearer token, a customer's payload. If you need a real value to run a test, put it in the [Environment](04-environment-variables.md) tab and have your function read it from there.

The Runner calls `POST /invoke/{name}`, the same route as any outside caller, so what your function receives is the ordinary envelope built by the server. Two consequences worth knowing. Your browser adds headers of its own — `user-agent`, `accept` and a few more — exactly as any HTTP client would. And the [four headers that never reach a function](#the-rules-for-headers-and-query) do not reach it from here either: type `Authorization` or `X-API-Key` and the Runner tells you, on the spot, that it will not arrive.

### Run and Save

Both sit at the right of the tab bar, so you reach them from any of the six tabs, and with the tabs folded.

**Run** is always there. It executes what the server holds: the Runner calls the same `/invoke/{name}` endpoint as any other caller, and that endpoint runs the file on disk. Nothing is saved, so what you get is your last saved version. It is greyed out while a run or a save is under way, and on a function whose script is disabled, which has nothing to run.

**Save** only appears while what is on your screen differs from what is saved, and it disappears as soon as the save goes through. It writes the name, the script and its **Disable script** box, the `package.json` and the sample call, and executes nothing. To test what you just typed, click **Save**, then **Run** — without saving, `/invoke` would never see it. `Ctrl+S` saves too. If your `package.json` changed, saving starts the dependency install and the run waits for it to finish rather than executing against stale dependencies.

The rule of thumb: if **Save** is on screen, **Run** is about to test something other than what you are looking at. The sample is the exception: the call always goes out with the body and the headers on screen, saved or not.

If the save fails — the server refusing the record, for instance — nothing is written and **Save** stays on screen. Fix what the message reports and click again. Your environment variables are not part of this: the **Environment** tab has its own **Save**, and the function's never touches your secrets.

This is the fastest way to iterate on a function. You can also use `curl` for automated testing (see [06 - API Keys and Security](06-api-keys-and-security.md)).

### Calling It from Outside

The Editor tells you how, right under the name field: a line reading `POST /invoke/<your-function>`, and an **Example with curl** link next to it. The dialog it opens carries the whole call — the address of the instance you are looking at, the headers, a payload — ready to paste into a terminal. The key in it is a placeholder: a key's value is only ever shown once, when it is created, so you have to paste a real one in from the [API keys](06-api-keys-and-security.md) page.

That line only shows while the script is active. Once **Disable script** is checked and saved, `POST /invoke` answers `404`, so neither the line nor its example is offered; if the function has no public address either, the Editor says that nothing answers for it yet.

When the function is published by an active [public route](05-triggers.md#public-route) and the server serves public pages, the Editor also gives its public address — **Public page:** followed by the link, which opens the page in a new tab, and an icon that copies the address to the clipboard. The line under it names the methods that address answers to, without an API key: `GET`, `HEAD`, `POST`, `PUT`, `PATCH` and `DELETE` while the script is active, `GET` and `HEAD` only when it is disabled or on a [demo instance](15-demo-mode.md). So a webhook or a form can post to a function that runs a script. Publishing changes nothing about `/invoke`: while the script is active, `POST /invoke/<your-function>` keeps answering to a key as before.

Renaming a function changes that URL. The Editor warns you as soon as the name field leaves the saved name: callers cabled on the old name get a `404`, while those cabled on the function's id keep working. The warning does not block the save — it tells you the price, it does not refuse the rename.

## Best Practices

1.  **Know where your state lives**: Anything two functions share, and anything you cannot afford to lose, belongs in PocketBase (via its API) or an external database. What a single function keeps for itself — a cache, a local index, a working file — can live in [its own folder on disk](#writing-to-it-yourself): that folder survives from one invocation to the next, but nothing backs it up.
2.  **Error Handling**: Wrap your logic in `try/catch` and use `console.error` for debugging.
3.  **JSON Always**: Always try to return valid JSON. This makes it easier for the calling application to parse the result.
4.  **Keep it Small**: Smaller functions start faster and are easier to maintain.

## Technical Limits

| Feature                            | Limit                                 |
| ---------------------------------- | ------------------------------------- |
| Execution Timeout                  | 30 seconds                            |
| Install Timeout                    | 60 seconds                            |
| Max Request Body                   | 1 MB (`FAASBOX_MAX_BODY_SIZE`)        |
| Max Envelope Stored in Logs        | 4 KB (`FAASBOX_MAX_LOG_PAYLOAD`)      |
| Max Stdout Capture                 | 1 MB (`FAASBOX_MAX_OUTPUT_SIZE`)      |
| Max Stderr Capture                 | 1 MB (`FAASBOX_MAX_OUTPUT_SIZE`)      |
| Max Stdout/Stderr Stored in Logs   | 8 KB each (`FAASBOX_MAX_LOG_OUTPUT`)  |
| Max Concurrent Executions          | 4 (global, `FAASBOX_MAX_CONCURRENCY`) |
| Max File Shown in the Files Tab    | 256 KB (`FAASBOX_MAX_FILE_VIEW`)      |
| Max Uploaded File                  | 32 MB (`FAASBOX_MAX_UPLOAD_SIZE`)     |
| Log Records Kept                   | 1000 (`FAASBOX_MAX_LOG_RETENTION`)    |
| Max `index.ts` / `package.json`    | 1,048,576 characters each             |
| Max Secrets per Function           | ~75 KB in clear                       |

The request body limit bounds **what the caller sent**, not the envelope built around it: the headers a client happens to send never eat into your payload budget.

Every limit that names a variable is a **default**, not a hard ceiling: set the variable on the server and restart. See [04 - Environment Variables](04-environment-variables.md).

The last two rows are **constants**, and they are the two you can hit while writing rather than while running. They are counted in characters, not bytes, so a non-ASCII file gets more than a megabyte of room. Past either one the save is refused and the response names the field — nothing is ever trimmed behind your back.

Capture limits and log limits are separate: the HTTP response carries the full captured output, while the copy written to `faasbox_logs` is trimmed. See [07 - Execution Logs](07-execution-logs.md).
