# 02 - Getting Started

This guide will help you get your first function running on FaaSBox.

## Prerequisites

- **Docker** (recommended)
- Or **Go 1.25+** and **Bun** (for local development)

## 1. Quick Start with Docker

The fastest way to start is the published image. There is nothing to clone and
nothing to build:

```bash
docker run -d -p 8080:8080 \
  -e SUPERUSER_EMAIL=admin@example.com \
  -e SUPERUSER_PASSWORD=yourpassword \
  -e FAASBOX_ENCRYPTION_KEY=$(openssl rand -hex 32) \
  -v faasbox-data:/app/data/pb_data \
  ghcr.io/antoineviau/faasbox:latest
```

`latest` follows the newest release, and is the tag to run. Fixed version tags
exist too. The image is built for `linux/amd64` only; see
[10 - Deployment](10-deployment.md#2-docker-the-simple-path) for that, for the
tags, and for how to check where the image came from before you run it.

### Environment Variables:

- `SUPERUSER_EMAIL`: The email for your admin account, created on first start; change it afterwards from the editor header (see **Account** below).
- `SUPERUSER_PASSWORD`: Used to create your admin account on first start (min 8 chars); change it afterwards from the editor header (see **Account** below). Editing the variable later changes nothing — see [12 - Lost Password](12-lost-password.md) to impose it again.
- `FAASBOX_ENCRYPTION_KEY`: A 64-character hex string. It encrypts the whole database at rest — your function code, its triggers, its execution history and its secrets. The server refuses to start without it, and an existing database cannot be read without the key it was written with. **Keep this safe, and keep a copy somewhere other than the machine that runs FaaSBox.**
- `-v faasbox-data:/app/data/pb_data`: Mounts a volume to persist your data.

## 2. Local Development (without Docker)

Requires **Go 1.25+**, **Bun**, and **Node.js 22+** (for the Angular build).

The quickest way is the all-in-one dev script:

```bash
bash infra/dev/dev.sh
```

You can optionally pass superuser credentials to skip the manual creation step:

```bash
SUPERUSER_EMAIL=admin@example.com SUPERUSER_PASSWORD=changeme bash infra/dev/dev.sh
```

Or step by step:

```bash
# Build the Angular editor
cd ui && npm install && npm run build && cd ..

# Start the server (generates an encryption key if not set)
export FAASBOX_ENCRYPTION_KEY=$(openssl rand -hex 32)
cd server && go run . serve --http=127.0.0.1:8080 --dir=../data/pb_data
```

If you started the server without superuser credentials, open `http://localhost:8080/_/` once to create the account. Both the Docker command above and `dev.sh` with `SUPERUSER_EMAIL` and `SUPERUSER_PASSWORD` already create it for you — sign in with those.

A link to the sign-in page can fill in the email for you: `http://localhost:8080/login?email=you@example.com` opens with the field already typed, and only the password is left. A value that is not an email address is ignored and the field stays empty. Encode the address when you build the link — a bare `+` reads as a space in a URL, so `you+tag@example.com` must be written `you%2Btag@example.com`. The password is never taken from the URL. If you are already signed in, the link skips the form and takes you straight to the editor. On a [demo instance](15-demo-mode.md), the demo account fills the form and the link's email is ignored.

A link can also hand over a session, so that a portal showing your instance — in a frame, say — signs the user in without asking for a password: `http://localhost:8080/login?email=you@example.com#token=<token>`. The token is a superuser auth token of this instance, typically minted by a superuser with PocketBase's `POST /api/collections/_superusers/impersonate/{id}`, which issues a non-refreshable token for the lifetime you ask (`{"duration": 28800}`, in seconds). The page checks it with the server, removes it from the address bar, and takes you to the editor, or to `returnUrl` if the link carries one. An accepted token **replaces** whatever session that browser had open. A refused token — expired, from another instance, malformed — is dropped silently and the form shows as usual, which is why the link should keep its `?email=`. Only `/login` reads it, and only when the page loads: pointing a frame that already shows `/login?email=you@example.com` at the same address plus a new `#token=` does not reload it, so change something else in the address or reload the frame.

The token sits in the fragment, after the `#`, which a browser sends neither to the server nor in a `Referer`. That holds on `/login` only: put the token on any other page and it is not read, and the redirect to the sign-in page carries it into `?returnUrl=`, where it does reach the server — always build the link on `/login`. It may still land in the browser's history if the link is opened outside a frame, and **whoever holds the link holds the session until the token expires**: treat it like a password, and keep it short-lived. A non-refreshable token cannot be revoked on its own — changing the account's password or email ends every session it has. The editor never renews such a token: when it expires, you are back at the sign-in form.

## 3. The Two Interfaces

### FaaS Editor (`/`) — where you work

`http://localhost:8080/` is the interface you will spend your time in. It covers everything you need to run functions:

- **Write and test.** Six tabs per function — **Script**, **package.json**, **Triggers**, **Environment**, **Files** and **Logs**, its execution history — plus a **Runner** to invoke a function on demand. The Runner sits below the tabs, and the arrow at the right of its bar folds it away or brings it back.
- **Schedule.** Cron triggers are created and edited in the **Triggers** tab, with ready-made expressions and a free field. See [05 - Triggers](05-triggers.md).
- **See what runs on its own.** In the left sidebar, small labels under a function's name say what its active triggers do: **scheduled** for a cron trigger, **startup** for a startup trigger, **public** for a [public route](05-triggers.md#public-route). A function with none shows none. On an instance that serves no public page, **public** is struck through, and the **?** next to it says why: the route is kept but reaches no one.
- **Secrets.** Encrypted environment variables are edited as key/value pairs in the **Environment** tab. See [04 - Environment Variables](04-environment-variables.md).
- **Look at the disk.** The **Files** tab browses the function's own folder as it exists on the server — `index.ts`, `package.json`, `bun.lock`, `node_modules` and whatever else is in there — and takes files of your own at its root, for the function to read, or under `public/`, for a [site](03-writing-functions.md#serving-a-site-from-public). A function whose script is disabled — **Disable script**, at the top of the **Script** tab — opens on `public/`. The list refreshes by itself when you open the tab and when the function is saved, here or elsewhere; while the tab stays open, a file your function writes, or one sent by an agent or the API, shows up when you press **Refresh**. Those files live on the server's disk only. See [03 - Writing Functions](03-writing-functions.md#putting-files-there).
- **API keys.** A dedicated page, reached from **API keys** at the top of the left sidebar, creates, scopes, disables and deletes keys. See [06 - API Keys and Security](06-api-keys-and-security.md).
- **Plug in an AI agent.** The **AI Agent** page, just under **API keys**, carries the ready-made snippet for each client — or a prompt for an agent with no MCP client — and lists the agents you have authorized, with a **Revoke** button for each. See [13 - AI Agents](13-ai-agents.md).
- **Version.** The small grey number beside **FaaSBox**, at the top left of the editor, says which build answers — `0.7.2` on a release, `dev` on anything built by hand. It shows once you are signed in, never on the sign-in page.
- **Theme.** The sun/moon button in the header switches between light and dark. Your choice is remembered by the browser; without one, the editor follows your system preference.
- **Account.** The person button in the header, next to the theme switch, changes your email address, your password, or both — from the editor, the **API keys** page or the **AI Agent** page. The dialog opens with your current address; leave the new password empty to keep the one you have. Any change asks for your current password, in the last field. The tab you are in stays signed in and keeps whatever you had not saved; every other session — other browsers, the PocketBase admin — is signed out. The change holds across restarts; see [12 - Lost Password](12-lost-password.md) for what only `SUPERUSER_RESET` undoes. If you change the address and `SUPERUSER_EMAIL` is set on the server, set it to the new address too: until then, a line at startup says that no superuser has the old one.
- **On a phone.** The editor works on any screen at least 360 pixels wide. Below 768 pixels, the left sidebar folds away: the button at the far left of the header opens it, and picking or creating a function closes it again. The header buttons, and the function's **Run** and **Save**, show their icon only, and what sits side by side on a desktop — the Runner's headers and body, the **Files** listing and the file it shows — stacks instead. With the **Runner** open, scroll the page down to reach it.

#### Keyboard shortcuts

These work in the **Script** and **package.json** code panels. On macOS, use `Cmd` wherever the table says `Ctrl` — except for `Ctrl+Space`, which is `Ctrl` on every platform, and for the row that names its own macOS key.

| Shortcut                          | What it does                                                                    |
| --------------------------------- | ------------------------------------------------------------------------------- |
| `Tab` / `Shift+Tab`               | Indent or unindent the current line or selection, by two spaces.                |
| `Tab` (completion open)           | Accept the highlighted proposal instead of indenting.                           |
| `Ctrl+Space`                      | Open the completion popup.                                                      |
| `Ctrl+/`                          | Comment or uncomment every line of the selection.                               |
| `Shift+Alt+A`                     | Wrap the selection in a block comment. See the macOS note below.                |
| `Ctrl+F`                          | Open the search panel.                                                          |
| `Ctrl+Shift+M`                    | Open the diagnostics panel — where a `package.json` error is spelled out.       |
| `Ctrl+S`                          | Save the function.                                                              |
| `Ctrl+M` (`Shift+Alt+M` on macOS) | Hand `Tab` back to keyboard navigation. Press it again to get indentation back. |

That last one is not a curiosity. Because `Tab` indents, it no longer moves focus out of the code panel — so if you navigate with the keyboard, `Ctrl+M` is how you leave the editor. It toggles: the setting stays until you press it again.

**Block comments on macOS.** `Shift+Alt+A` does not reach the editor there. `Option` composes characters on macOS, so the browser reports `Å` instead of `A` and the binding never matches — CodeMirror skips its usual fallback for `Alt` combinations on that platform, on purpose. Use `Cmd+/` over the selected lines instead; it comments the same block, one `//` per line.

### PocketBase Admin (`/_/`) — the collections underneath

`http://localhost:8080/_/` is the standard PocketBase dashboard. You no longer need it for day-to-day work; it is there when you want the raw data:

- Browse and query the collections directly: `faasbox_functions`, `faasbox_triggers`, `faasbox_logs` and `faasbox_api_keys`, plus `faasbox_oauth_clients` and `faasbox_oauth_grants` on an instance where `FAASBOX_PUBLIC_URL` is set — those last two are created the first time the OAuth endpoints go up.
- Read a field in its raw form rather than through the editor's rendering — `depsStatus` and `depsError`, for instance, which the **package.json** tab already shows you.
- Manage the instance itself: superuser accounts, backups, server settings, and the rate limiter rules.

One thing it cannot do: **creating an API key record by hand gives you no usable key**, because only a hash is stored. Use the editor or the API — see step 5.

## 4. Create Your First Function

1.  Open the **FaaS Editor**.
2.  Click the **+** button next to *Functions* in the left sidebar. A function created, changed or deleted elsewhere — from the [management API](09-api-reference.md), by an [AI agent](13-ai-agents.md), from the PocketBase admin UI or in another tab — shows up on its own, and the function and tab you have open stay where they are. What you typed and have not saved is never overwritten: if the same part was changed on both sides, a banner says so and offers **Reload**, to show the server's version, or **Keep mine**, which your next save writes over it. If the function you have open is deleted elsewhere, the editor goes back to its empty state and says so. The reload button beside the **+** re-reads everything on demand, the **Files** tab and the logs included; if you have unsaved changes, it asks before discarding them — say no and only the list is reloaded, your changes left as they are.
3.  Name it `hello-world`, in the dialog that opens. It recalls the [naming rules](03-writing-functions.md#naming-rules); a name the server refuses is said under the field, and what you typed stays there to be corrected. **Create** opens the new function on its **Script** tab.
4.  In the **Script** tab, write the following:

```typescript
// Read the envelope from stdin, then the body it carries — always a string
const req = JSON.parse(await Bun.stdin.text());
const data = JSON.parse(req.body || "{}");

// Perform logic
const name = data.name || "World";

// Return output via stdout
console.log(
  JSON.stringify({
    message: `Hello, ${name}!`,
    timestamp: new Date().toISOString(),
  }),
);
```

`stdin` carries an **envelope** describing the call — how the function was reached, not just what it was sent — and `req.body` is the payload inside it, as a string you parse yourself. See [The Input Envelope](03-writing-functions.md#the-input-envelope).

## 5. Invoke Your Function

### Step 1: Create an API Key

The quickest way is the editor: click **API keys** at the top of the left sidebar and fill the creation form — the raw key is revealed once, with a copy button. See [06 - API Keys and Security](06-api-keys-and-security.md).

By hand, use the API — not the PocketBase Admin UI, for the reason given in step 3: only a hash of the key is stored, so a record you fill in yourself matches no key you can present.

```bash
# Get a superuser token first
TOKEN=$(curl -s -X POST http://localhost:8080/api/collections/_superusers/auth-with-password \
  -H 'Content-Type: application/json' \
  -d '{"identity":"admin@example.com","password":"yourpassword"}' | jq -r '.token')

# Create the key
curl -s -X POST http://localhost:8080/api/faasbox/keys \
  -H "Authorization: $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"Dev Key"}'
```

The response will contain the `key` (starting with `fbx_`). Copy it.

### Step 2: Call via Curl

```bash
curl -X POST http://localhost:8080/invoke/hello-world \
  -H "X-API-Key: YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "Developer"}'
```

You should receive a JSON response:

```json
{
  "function": "hello-world",
  "result": {
    "message": "Hello, Developer!",
    "timestamp": "2026-03-01T..."
  },
  "duration_ms": 15
}
```

## Next Steps

- Learn how to [manage dependencies](03-writing-functions.md).
- Secure your function with [encrypted environment variables](04-environment-variables.md).
- Fire your function on a schedule or at startup with [Triggers](05-triggers.md).
