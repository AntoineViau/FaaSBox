# 04 - Environment Variables & Secrets

Functions often need sensitive information like API keys, database credentials, or private tokens. FaaSBox provides a secure way to manage these.

## The Problem
Storing secrets in your `index.ts` or as plain text in a database is a security risk. If someone gains access to your repository or database, your secrets are exposed.

## The Solution: AES-256-GCM Encryption
FaaSBox stores secrets **encrypted at rest**. They are only decrypted in memory just before the function is executed.

So is the rest of what you put in the instance: your function code, its `package.json`, its triggers and its execution logs are all encrypted in the database (see [06 - API Keys & Security](06-api-keys-and-security.md#what-is-encrypted-at-rest)).

### 1. The encryption key
`FAASBOX_ENCRYPTION_KEY` is **required**. The server refuses to start without it — there is nothing it could read or write.

Give it to the FaaSBox server as an environment variable.

```bash
# Generate a random 32-byte key (64 hex characters)
openssl rand -hex 32
```

Pass this to your Docker container:
```bash
-e FAASBOX_ENCRYPTION_KEY=your_64_char_hex_string
```

> ⚠️ **Warning**: this key is the instance. Lose it and the database is unreadable for good — not just the secrets, but the function code, the triggers and the history with them. Change it and the same thing happens to everything written under the old one. Back it up somewhere other than the machine that runs FaaSBox.

### 2. Configure Secrets for a Function

**From the editor.** Open your function and switch to the **Environment** tab. It lists the variables the function currently carries, one row per variable, with the values masked — click **Reveal** to read them.

- **Add** appends an empty row: type a name on the left, its value on the right.
- The trash button removes a row.
- **Save** writes the whole set to the database, encrypted.

This tab saves on its own. The function's own **Save**, at the right of the tab bar, never touches your secrets, so a script you are still editing has no bearing on them, and the reverse holds too.

> ⚠️ **Saving replaces the whole set.** There is no merge: a row you delete is deleted from the function, and saving with no rows at all removes every variable. This is why the tab shows you what is there — editing it blind would drop what you could not see.

Values are readable because the tab is superuser-only, and a superuser can already print `process.env` from any function. Hiding them protected nothing while hiding what a save was about to overwrite.

Three things the tab refuses rather than doing quietly:

- Saving while it could not read the current variables — they are left untouched instead of being replaced by what is on screen.
- The same name twice, since one of the two would silently win.
- A name containing a space or an `=`, which would not reach your function under the name you typed.

A row whose name is left empty is simply ignored when saving.

**From the PocketBase Admin UI.** The same thing by hand: in the **faasbox_functions** collection, write your JSON object in the `plainEnv` field of the record whose **name** matches your function, then save.

Either way, on save:

- The server encrypts the JSON using your `FAASBOX_ENCRYPTION_KEY`.
- The encrypted blob is stored in the `env` field.
- The `plainEnv` field is **automatically cleared**.

A record saved without touching `plainEnv` keeps its secrets — editing a script never disturbs them.

**How much a function may carry.** Roughly **75 KB of secrets in clear**, all variables taken together. The ceiling is on the encrypted blob actually stored, and encryption plus its encoding cost a third on top, which is where that figure comes from. Past it the save is refused and names the field; nothing is ever trimmed behind your back, so a secret that saved is a secret stored whole.

### 3. Access Secrets in your Function
Secrets are injected into the function's environment and are available via `process.env`.

```typescript
// index.ts
const apiKey = process.env.STRIPE_KEY;

if (!apiKey) {
  throw new Error("STRIPE_KEY is not defined!");
}

// ... use the key
```

## Built-in Environment Variables
All functions receive these variables by default:
- `FUNCTION_NAME`: The name of the current function.
- `NODE_ENV`: Always set to `production`.
- `HOME`, `PATH`: Standard system paths.

No other environment variables from the host server are leaked to the function processes.

## Server Configuration Variables
These environment variables configure the FaaSBox server itself (not injected into functions):

| Variable | Description | Default |
|----------|-------------|---------|
| `SUPERUSER_EMAIL` | Email of the superuser account created on first start, when the instance has none; change it afterwards from the editor header, or in the admin (`/_/`) | *(none)* |
| `SUPERUSER_PASSWORD` | Password of that account on first start; change it afterwards from the editor header, or in the admin (`/_/`) | *(none)* |
| `SUPERUSER_RESET` | Imposes `SUPERUSER_EMAIL` and `SUPERUSER_PASSWORD` again at every start — the way back in after a lost password | `false` |
| `FAASBOX_ENCRYPTION_KEY` | 64-char hex key encrypting the database at rest | *(required)* |
| `FAASBOX_PUBLIC_URL` | The address this instance answers on, as a bare origin, `http://` or `https://` included | *(OAuth disabled)* |
| `FAASBOX_PAGES_URL` | A second address of this instance, as a bare origin, on which published functions are served at `/f/` | *(no public page)* |
| `FAASBOX_NAME` | A name for this instance, shown in the interface and used to name its MCP server | *(unnamed)* |
| `FAASBOX_OPERATOR_NOTE` | A note to the agents that work on this instance, one line of 300 characters at most | *(no note)* |
| `FAASBOX_DEMOMODE` | Turns the instance into a read-only showcase | `false` |
| `FAASBOX_DEMOMODE_EMAIL` | Email the sign-in form of a demo instance shows prefilled | *(empty)* |
| `FAASBOX_DEMOMODE_PASSWORD` | Password the sign-in form of a demo instance shows prefilled | *(empty)* |
| `FAASBOX_MAX_CONCURRENCY` | Max concurrent function executions | `4` |
| `FAASBOX_MAX_LOG_RETENTION` | Max number of execution logs to keep | `1000` |
| `FAASBOX_MAX_OUTPUT_SIZE` | Bytes captured per output stream, `stdout` and `stderr` alike | `1048576` |
| `FAASBOX_MAX_BODY_SIZE` | Bytes accepted in a request body | `1048576` |
| `FAASBOX_MAX_LOG_OUTPUT` | Bytes of `stdout` and `stderr` kept in each log record | `8192` |
| `FAASBOX_MAX_LOG_PAYLOAD` | Bytes of `requestPayload` kept in each log record | `4096` |
| `FAASBOX_MAX_FILE_VIEW` | Bytes a file may hold and still be shown in the **Files** tab | `262144` |
| `FAASBOX_MAX_UPLOAD_SIZE` | Bytes one file uploaded into a function's folder may carry | `33554432` |

Every numeric setting behaves the same way: an absent variable uses the default silently, and a value that is unparsable, negative or zero falls back to the default with a message in the server log. A bad numeric setting never prevents startup.

`FAASBOX_ENCRYPTION_KEY` is the exception, and the only variable of the table that is not optional: absent, malformed, or the wrong length, the server stops and says so.

`SUPERUSER_EMAIL` and `SUPERUSER_PASSWORD` **seed** the account: they create it on the first start of an instance that has no superuser, and are left alone once one exists. A password or an address you change from the editor header or in the admin survives every restart, and editing the two variables afterwards changes nothing. When they no longer describe the account — the password does not open it, or no superuser has the address — a line at startup says so, naming the address and never the password. For an address with no account, the line gives both ways out: if you changed the address, set `SUPERUSER_EMAIL` to the new one; to create an account with that address, set `SUPERUSER_RESET=true`. Without them, no account is created and nothing is said. `SUPERUSER_RESET=true` is what imposes them again, by address, at every start for as long as it is set: see [12 - Lost Password](12-lost-password.md), and remove it once you are signed in.

`FAASBOX_DEMOMODE` and `SUPERUSER_RESET` are the two flags of the table, and the two variables — after `FAASBOX_ENCRYPTION_KEY` — whose unreadable value stops the server instead of falling back. The reason is what they command: a bound that falls back costs a misconfigured limit, while `FAASBOX_DEMOMODE=treu` would leave every write route of something published as a showcase wide open, and a `SUPERUSER_RESET` read the wrong way would either impose a password nobody meant to impose or miss the recovery it was set for. `true`, `1`, `false`, `0` and their casings are accepted; anything else is refused by name and by value. Absent, each is simply `false`.

The two companions of `FAASBOX_DEMOMODE`, `FAASBOX_DEMOMODE_EMAIL` and `FAASBOX_DEMOMODE_PASSWORD`, command nothing and are read as they stand: they fill the two fields of the sign-in form on a demo instance, and they create no account — the one they name must already exist as a superuser. See [15 - Demo Mode](15-demo-mode.md) for what the mode stops, what it publishes, and why those two variables are not simply the superuser ones.

`FAASBOX_NAME` tells your boxes apart. Set it to `toto` and both the sign-in card and the editor header read **FaaSBox toto** — you see which box you are signing in to before you sign in, not after — and the snippets on the **AI Agent** page name the server `faasbox-toto` instead of `faasbox` — which is what stops a second instance from overwriting the first in your agent's configuration when you paste both. Letters, digits, `.`, `-` and `_`, 32 characters at most; nothing else, and nothing is trimmed, so ` toto ` is refused rather than tidied. A refused value leaves the instance unnamed with a line in the server log, exactly like a bad numeric setting — a label is not worth refusing to start over.

> ⚠️ The name is published by a **public, unauthenticated** route, the same one the sign-in form reads. Anyone who can reach the instance can read it. It is a label, not a secret: do not put a client name or an internal environment in it.

`FAASBOX_OPERATOR_NOTE` tells an agent what FaaSBox cannot know about your instance: your house rules, a document to read first, a service you run next to it. The text opens the instructions an agent receives when it connects over [MCP](13-ai-agents.md#what-the-agent-gets), and appears near the top of the guide at [`/llms.txt`](09-api-reference.md#15-agent-guide). Both announce it as a note from the operator of the instance:

```bash
FAASBOX_OPERATOR_NOTE="House rules for this instance are at https://example.com/rules.txt: read them before publishing a page."
```

It is one line of 300 characters at most, an emoji counting for two. A value that is longer, that carries a line break, a tab or an invisible character, or that holds nothing but spaces, is refused **whole**: it is never cut, because half an address is worse than none. The instance then starts without a note, and a line in the server log gives the reason and the length, not the value. Absent or empty, agents read exactly what they read without the variable.

> ⚠️ `/llms.txt` is **public**: anyone who can reach the instance can read the note. Never put a secret in it.

> ⚠️ An agent that follows a link in the note may hold a key that opens the whole instance: every function, its code and its history. Whoever can edit the document you link to can influence what that agent does. Only link to something you control.

`FAASBOX_PUBLIC_URL` is the exception to the "has a default" rule, because no guessed address would be right: it is what the OAuth authorization server publishes as its own identity. It must carry its scheme — `https://faasbox.example.com`, never `faasbox.example.com` — because an issuer without one is not an absolute URL. Absent or malformed, the OAuth endpoints are not mounted and a startup line says why; an agent then connects with an API key, as it does today. See [09 - API Reference](09-api-reference.md#6-oauth-authorization) for the endpoints and [10 - Deployment](10-deployment.md#telling-the-instance-its-own-address) for what to put in it.

`FAASBOX_PAGES_URL` follows the same model for the [public route](05-triggers.md#public-route) of a function: no default, a bare origin, and — absent, malformed, or equal to the host of `FAASBOX_PUBLIC_URL` — no page is served and a startup line says why. A [demo instance](15-demo-mode.md) reads it like any other. It must name a host of its own; [10 - Deployment](10-deployment.md#serving-public-pages) says why, and what the second name takes.

### Notes on the size limits

`FAASBOX_MAX_OUTPUT_SIZE` applies **per stream**. A single invocation can therefore hold twice that much in memory, `stdout` plus `stderr`.

`FAASBOX_MAX_FILE_VIEW` bounds **display only**. A file past it is not rendered in the Files tab, and its **Download** button still fetches it whole — raising the variable changes what you can read on screen, never what you can retrieve.

`FAASBOX_MAX_UPLOAD_SIZE` bounds **one upload**, not the disk: an upload is streamed to the disk rather than held in memory, and past the limit it is refused whole. How much the functions' folders may hold altogether is the host's business — FaaSBox sets no quota. Over MCP a file also travels inside a request capped at 32 MB, so raising the variable only helps uploads made over HTTP. Whatever the variable says, an upload has to arrive within five minutes: the server closes a request still being read after that, as it does any request.

Capture limits and log limits are independent. `FAASBOX_MAX_OUTPUT_SIZE` bounds what the engine keeps and returns in the HTTP response; `FAASBOX_MAX_LOG_OUTPUT` bounds the copy written to `faasbox_logs`. Setting the log limit above the capture limit is not an error, it just means no log record is ever trimmed.

`FAASBOX_MAX_LOG_OUTPUT` and `FAASBOX_MAX_LOG_PAYLOAD` can be changed on an existing database, in either direction. The `faasbox_logs` collection declares the size of the fields each one caps — `stdout` and `stderr` for the first, `requestPayload` for the second — from those values, and realigns all three at every start, so a raised limit is in force before the first log record is written against it. Lowering either is just as safe: the records already stored keep their full content, only what is written afterwards is trimmed.
