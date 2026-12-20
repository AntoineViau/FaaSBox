# 10 - Deployment Guide

FaaSBox is one binary plus the Bun runtime, and one directory that has to
survive a restart. This page starts with what the application needs, whatever
you run it on, then shows the two ways to give it that: a container, which is
the simple path and comes ready-made, or a server you set up yourself.

> **In a hurry?** Jump to [2. Docker](#2-docker-the-simple-path). It is the
> fastest and easiest way to get an instance running — a published image
> already provides everything section 1 describes, and one `docker run` is the
> whole deployment. Section 1 is worth reading afterwards, when you want to
> know what that container is actually doing.

## 1. What FaaSBox needs

### The runtime

Two executables have to be on the host:

- **The FaaSBox binary**, built from `server/` — a single static Go binary, no
  system libraries to install.
- **[Bun](https://bun.sh/)**, which runs your functions. The server spawns
  `bun run` for every invocation and resolves it through **its own `PATH`**, so
  Bun has to be reachable by the account the server runs under.

Your functions themselves see a **rebuilt environment**, never the server's:
`PATH=/usr/local/bin:/usr/bin:/bin`, plus `HOME`, `NODE_ENV` and
`FUNCTION_NAME`, plus that function's own secrets. A command a function shells
out to has to live in one of those three directories, and a variable set on the
server process is invisible to it — that is deliberate, and it is what keeps
`FAASBOX_ENCRYPTION_KEY` and your S3 credentials out of reach of the code you
run.

Nothing else is required. There is no database server, no message broker, no
sidecar.

### The directories

| Directory | What it holds | Must it survive a restart? |
|---|---|---|
| `pb_data/` | The SQLite database: functions, schedules, secrets, keys, logs. | **Yes.** This is the whole instance. |
| `pb_public/` | The built Angular editor, served at `/`. | No — rebuilt from source. |
| `functions/` | One folder per function on disk, plus its `node_modules`, and the files your functions wrote or you uploaded there. | **Yes, if you keep files there.** The code comes back from the database; those files do not. |

`pb_public/` is derived, and so is most of `functions/`: the database is the
source of truth for the code, and the server rewrites each function's
`index.ts`, `package.json` and `bun.lock` from it on every boot. What it does
not hold is the rest of each folder — the files your functions wrote there, a
[local database](03-writing-functions.md#writing-to-it-yourself) included, and
the files you [uploaded](03-writing-functions.md#putting-files-there). Those
live on the disk and nowhere else: lose the directory and they are gone, along
with one dependency install's worth of time. A
[site in `public/`](03-writing-functions.md#serving-a-site-from-public) is made
of such files.

Where they live:

- `pb_data/` follows the standard PocketBase `--dir` flag.
- `pb_public/` is **not** configurable: the server derives it as a sibling of
  the data directory. `--dir=/app/data/pb_data` means the editor is served from
  `/app/data/pb_public`.
- `functions/` follows `--functionsDir`, which defaults to `./functions`,
  relative to the working directory the server was started in.

### The port

One HTTP port, and nothing else listens.

- Started without `--http`, PocketBase binds **`127.0.0.1:8090`** — loopback
  only, which is what you want behind a reverse proxy on the same host.
- The container image forces **`0.0.0.0:8080`** and declares `EXPOSE 8080`.
- Pass `--http=<address>:<port>` to choose. Everything is served from it: the
  editor at `/`, the PocketBase admin at `/_/`, `/invoke/{name}`, `/functions`
  and the public `/health`.

### Behind a reverse proxy

FaaSBox runs the rate limiter described in
[06 - API Keys & Security](06-api-keys-and-security.md#5-rate-limiting), and it
counts requests **per client IP**. The IP it sees is the one on the TCP
connection. Put a proxy in front — nginx, Caddy, a platform router — and every
request arrives from the proxy, so the limits stop being per-caller and become
global to the instance. On a single-owner instance that difference is mostly
academic; the limit on sign-in attempts still does its job. On one several
people reach, one busy caller spends everybody's budget.

The setting that fixes it is PocketBase's **trusted proxy**, in the admin at
`/_/`: you name the header your proxy writes the real client IP into
(`X-Forwarded-For`, `CF-Connecting-IP`, …).

FaaSBox leaves it empty and offers no environment variable for it, on purpose.
Only you know what your proxy actually rewrites, and naming a header it does
*not* overwrite is **worse than naming none**: callers can then send that header
themselves, pick whatever IP they like, and walk past the limiter entirely. An
empty setting is merely coarse; a wrong one is an open door.

### The environment variables

Only one is genuinely required, and only for a feature you may not use:

| Variable | Status | Without it |
|---|---|---|
| `FAASBOX_ENCRYPTION_KEY` | **Required, always.** 64 hex characters — `openssl rand -hex 32`. | **The server does not start.** Absent, malformed or the wrong length are all fatal, on purpose: the database is encrypted at rest, so an instance without the key can neither write nor read its own content. |
| `SUPERUSER_EMAIL` / `SUPERUSER_PASSWORD` | Recommended for a container. They create the superuser on the first start of an instance that has none, and are left alone afterwards: a password or an address changed from the editor header or in `/_/` survives every restart. | The step is skipped; create the account at `/_/` on first boot instead. |
| `SUPERUSER_RESET` | Optional, the way back in after a lost password, see [12 - Lost Password](12-lost-password.md). Imposes the two variables above again at every start. Remove it once signed in; a value that is not a boolean stops the server. | The two variables only seed the account. |
| `FAASBOX_PUBLIC_URL` | **Required to authorize an agent by OAuth.** The address this instance answers on, as a bare origin, scheme included. | The OAuth endpoints are not mounted and a line at startup says why; `/mcp` keeps authenticating by API key. |
| `FAASBOX_PAGES_URL` | **Required to publish a function.** A second address of this instance, as a bare origin, on which [public routes](05-triggers.md#public-route) are served — see [Serving public pages](#serving-public-pages). | No page is served: `/f/` answers `404` on every host, a line at startup says why, and the Editor greys the option out. |
| `FAASBOX_DEMOMODE` (+ `_EMAIL`, `_PASSWORD`) | Optional, see [15 - Demo Mode](15-demo-mode.md). Turns the instance into a read-only showcase. | A normal instance: everything runs and everything can be written. |
| `LITESTREAM_*` | Optional, see [14 - Litestream Replication](14-litestream-replication.md). | No replication; the database stays local. |
| `FAASBOX_MAX_*` | Optional sizing, see below. | Defaults apply. |

> ⛔ `FAASBOX_ENCRYPTION_KEY` is the instance. It encrypts function code,
> triggers, execution history and secrets alike, so losing it does not cost you
> the secrets — it costs you the database, permanently, backups included. Change
> it and everything written under the old key becomes unreadable in the same way.
>
> Store it where you store the credentials of the machine, not on the machine.
> Restoring a Litestream replica onto a new host without it gives you a server
> that will not start.

#### Telling the instance its own address

`FAASBOX_PUBLIC_URL` is the only place FaaSBox learns what it is called from
outside, and it never guesses. An OAuth authorization server has to publish its
own issuer and the URL of the resource it protects, and a value derived from a
proxy header or from a database setting would put whatever the proxy said — or
`http://localhost:8090` — in a document clients trust.

It has to be a **bare origin**: scheme and host, an optional port, nothing else.
A trailing slash is dropped; a path, a query, a fragment, credentials or an
empty port (`https://faasbox.example.com:`) are refused.

**The scheme is part of the value, not an optional prefix.** `http://` or
`https://` has to be written out: a host on its own, `faasbox.example.com`, is
not an absolute URL and is refused like any other malformed value. `http://` is
accepted on `localhost`, `127.0.0.1` or `::1` only — anywhere else it is what a
reverse proxy wired wrong looks like, and OAuth 2.1 forbids it.

```bash
# Behind a reverse proxy on a domain
FAASBOX_PUBLIC_URL=https://faasbox.example.com

# A droplet reached by its address, TLS terminated in front
FAASBOX_PUBLIC_URL=https://203.0.113.10

# Clever Cloud: the domain of the application, not the internal port it binds
FAASBOX_PUBLIC_URL=https://app-xxxxxxxx.cleverapps.io

# Local development — infra/dev/dev.sh sets this one for you
FAASBOX_PUBLIC_URL=http://127.0.0.1:8080

# Refused: no scheme, so it is not an absolute URL
FAASBOX_PUBLIC_URL=faasbox.example.com
```

Anything wrong with the value takes the OAuth endpoints down and leaves the rest
of the server running: an agent then connects with an API key, as before. The
startup log names the reason.

#### Serving public pages

A function with a [public route](05-triggers.md#public-route) answers anyone,
without a key, at `/f/{idOrName}`, and the files of its `public/` folder are
served under it. Those pages are served on **a host of their
own**, named by `FAASBOX_PAGES_URL`, and nowhere else:

```bash
# The Editor on one name, the pages on another
FAASBOX_PUBLIC_URL=https://faasbox.example.com
FAASBOX_PAGES_URL=https://pages.example.com
```

**Why a second name.** The Editor keeps your session token in the browser's
local storage, which any script served from the same origin can read. A page
written by a function and served beside the Editor would need one unescaped
query parameter to hand that token — and the whole instance — to whoever crafted
the link. So the server keeps the two apart, in both directions: on the pages
host only `/f/` answers — no Editor, no sign-in, no `/api/`, no admin, all `404`
— and on every other host `/f/` answers `404`.

What it takes:

1. **A second DNS name** pointing at the same server: `pages.example.com` next to
   `faasbox.example.com`, or a domain of its own.
2. **A certificate** covering it, on whatever terminates TLS.
3. **The variable**, a bare origin like `FAASBOX_PUBLIC_URL`: scheme and host, an
   optional port, nothing else. The default port of the scheme is dropped.
   `http://` is accepted on any host — the pages are not OAuth — but serve them
   over `https://` in production like everything else.
4. **The `Host` header passed through unchanged.** The server compares the name
   the browser asked for with `FAASBOX_PAGES_URL`, and does not read
   `X-Forwarded-Host`. A proxy that rewrites `Host` to an internal name makes
   every page `404`. On Clever Cloud, add the second domain to the application.

A value whose host is the one of `FAASBOX_PUBLIC_URL` is refused: it would undo
the separation. A value that is absent, malformed or refused takes the pages
down and leaves the rest of the server running, and a line at startup says why:
`/f/` then answers `404` everywhere, so a link to a page no longer served lands
on a plain "not found", never on the Editor. A [demo instance](15-demo-mode.md)
serves its pages too, on `GET` and `HEAD` only, and records none of their runs.

**A subdomain is fine because the Editor never keeps its session in a cookie.**
A page can set a cookie on the parent domain; with nothing of the Editor's
there, it reaches nothing. A domain of its own removes the question entirely.

**Turning the pages off.** Once the variable is removed, `/f/` keeps answering
`404`, but the rest of the pages host — if its DNS name still points at the
server — is no longer kept apart: its root serves the Editor like any other
name. Remove the name or point it elsewhere, and never sign in on it.

In local development, `infra/dev/dev.sh` sets
`FAASBOX_PAGES_URL=http://pages.localhost:8080`: browsers resolve any
`*.localhost` to your own machine. Pass `FAASBOX_PAGES_URL=` (empty) to the
script to try the instance without pages. With `curl`, give the host by hand:

```bash
curl -i -H 'Host: pages.localhost:8080' http://127.0.0.1:8080/f/hello
```

#### Serving a demo instance

`FAASBOX_DEMOMODE=true` turns an instance into a **showcase**: a FaaSBox anyone
can visit, look around, and change nothing in. Its two companions,
`FAASBOX_DEMOMODE_EMAIL` and `FAASBOX_DEMOMODE_PASSWORD`, fill the two fields of
the sign-in form and command nothing.

> ⛔ Those two credentials are **published by a public, unauthenticated route**,
> which is how the form fills itself in. The account they name is therefore open
> to the world, and so is everything the instance holds.

It has a page of its own: see [15 - Demo Mode](15-demo-mode.md) for what the
mode shows and stops, how the read-only rule works, why the credentials are a
separate pair, and how to seed an instance before freezing it.

#### Sizing an instance

Four size bounds are read at startup and hold until the next restart. Their
defaults suit a general-purpose instance; one that serves large exports, or one
that only supervises, will want different ones.

| Variable | Default | Bounds |
|----------|---------|--------|
| `FAASBOX_MAX_OUTPUT_SIZE` | `1048576` | Bytes captured **per output stream** during a run. Worst case per invocation is twice this, `stdout` plus `stderr`. |
| `FAASBOX_MAX_BODY_SIZE` | `1048576` | Bytes accepted in a request body. Beyond it, `413`. |
| `FAASBOX_MAX_LOG_OUTPUT` | `8192` | Bytes of `stdout`/`stderr` kept per log record. |
| `FAASBOX_MAX_LOG_PAYLOAD` | `4096` | Bytes of `requestPayload` kept per log record. |

An invalid, negative or zero value falls back to the default with a message in
the server log; it never blocks startup. See
[04 - Environment Variables](04-environment-variables.md) for the full list.

`.env.example` at the repository root lists everything with its default.

## 2. Docker (the simple path)

Everything above is already wired in an image published for every release. It
is the recommended way to deploy, and the way the project is deployed itself.

```bash
docker run -d -p 8080:8080 \
  -e SUPERUSER_EMAIL=admin@example.com \
  -e SUPERUSER_PASSWORD=your_secure_password \
  -e FAASBOX_ENCRYPTION_KEY=$(openssl rand -hex 32) \
  -v faasbox-data:/app/data/pb_data \
  ghcr.io/antoineviau/faasbox:latest
```

### Which tag to run

Run `:latest`. It follows the newest release, prereleases never take it, and it
is the tag every command in this documentation uses.

Each release also lands under two fixed names on GitHub Container Registry, if
you would rather name one:

| Tag | Follows |
|---|---|
| `:0.17.1` | That exact release, and never moves. |
| `:0.17` | The newest patch of that minor version. |

The difference only shows at the next `docker pull`: `:latest` hands you the
newest release, a fixed tag hands you the same image as before. Neither of them
touches a container that is already running.

### Checking where the image came from

You are being asked to run a binary you did not build, so do not take it on
trust — check it. Every published image carries a **provenance attestation**
signed during the build, which ties it to the commit and the workflow run that
produced it:

```bash
gh attestation verify oci://ghcr.io/antoineviau/faasbox:latest --repo AntoineViau/FaaSBox
```

A successful verification names the repository, the commit and the workflow.
Be clear on what that buys you: it proves the image is what this repository's
public workflow built from that commit — it says nothing about whether the code
at that commit is any good. It answers *"is this really what I can read in the
repository?"*, not *"is this safe?"*.

### One architecture

The published image is **`linux/amd64` only**. The `Dockerfile` downloads a
Litestream release pinned to `linux-x86_64`, so an `arm64` image would carry a
binary it cannot execute and would fail the moment replication was turned on.
That is why the workflow does not build one — and why building the same
`Dockerfile` on an ARM host would not help you either.

On ARM — an Apple Silicon Mac, a Graviton instance — either run the image
emulated (`docker run --platform linux/amd64 …`, at a cost in speed) or follow
[section 4](#4-manual-deployment-linux-server) and provide the runtime
yourself: the Go binary and Bun both build and install natively there.

### What the image does for you

- **Builds both halves** — the Go binary and the Angular editor — in separate
  stages, so the runtime image carries neither toolchain.
- **Ships Bun** as its base (`oven/bun`), so the function runtime is there and
  its version is pinned along with everything else.
- **Runs as a non-privileged `faasbox` user**, with `tini` as PID 1 so the
  subprocess of every invocation is reaped instead of piling up as a zombie.
- **Creates the three directories** and starts the server on `0.0.0.0:8080`
  with `--dir=/app/data/pb_data --functionsDir=/app/functions`.
- **Declares a healthcheck** that polls `/health` every 30 seconds.

### Building it yourself

The `Dockerfile` the release workflow uses is in the repository, so you can run
the same build locally and skip the registry entirely:

```bash
docker build -f infra/production/Dockerfile -t faasbox .
```

Then use `faasbox` in place of the image name in the commands above.

### Persistence

`-v faasbox-data:/app/data/pb_data` is the one flag you cannot omit. It is the
directory from the table above that has to survive: without it, every restart
starts an empty instance — no functions, no keys, no logs.

**Mount `functions/` too as soon as a function keeps files there** — files you
upload through the Files tab, a database the function writes, or a site in
`public/`. The rebuild at startup brings the code back, never those files: **a
site does not survive a new container without this volume**, and its address
then answers `404`.

```bash
docker run -d -p 8080:8080 \
  -e SUPERUSER_EMAIL=admin@example.com \
  -e SUPERUSER_PASSWORD=your_secure_password \
  -e FAASBOX_ENCRYPTION_KEY=... \
  -v faasbox-data:/app/data/pb_data \
  -v faasbox-functions:/app/functions \
  ghcr.io/antoineviau/faasbox:latest
```

Use a **named volume**, as above: Docker fills it from the image the first
time, with the ownership the image sets, so the server can write into it. A
folder of the host mounted instead has to belong to the container's `faasbox`
user, or every upload and every install fails. The volume also keeps
`node_modules`, so a restart has nothing to reinstall.

There is nothing to mount for `pb_public/`.

Persisting the disk is the host's job, not FaaSBox's. A platform that gives a
container a fresh disk at every deployment, with no volume to attach, keeps the
database through [Litestream](14-litestream-replication.md) and loses the
functions' files at each push. Litestream replicates the database and nothing
else: it does not cover a site, nor any other file of `functions/`.

## 3. Litestream replication (optional)

For hosts whose filesystem does not survive a redeploy, the image bundles
[Litestream](https://litestream.io/) to replicate the SQLite file continuously
to any S3-compatible storage, and to put it back before anything reads it on the
next boot.

**It is entirely optional.** Leave the variables unset and FaaSBox starts
normally, from the local file alone, which is what the persistent volume above
is for.

It has a page of its own, because turning it on is five variables and knowing
what it does for you is rather more: see
[14 - Litestream Replication](14-litestream-replication.md) for the variables,
the prefix your data lives under, what happens at every boot, and the one file
that is deliberately not mirrored.

## 4. Manual deployment (Linux server)

If you would rather not use Docker, you are providing by hand what section 1
lists.

1.  Install **Go 1.25+**, **Node.js 22+** (to build the editor) and **Bun**. Bun
    must be on the `PATH` of the account that will run the server.
2.  Clone the repository.
3.  Build the backend:
    ```bash
    cd server && go build -o ../faasbox .
    ```
4.  Build the editor. It writes to `data/pb_public`, which is where the server
    expects it — a sibling of the data directory:
    ```bash
    cd ui && npm ci && npm run build
    ```
5.  Run the server, choosing the port explicitly:
    ```bash
    export FAASBOX_ENCRYPTION_KEY=your_64_char_hex_string
    ./faasbox serve --http=0.0.0.0:8080 --dir=./data/pb_data
    ```

Put it behind a service manager — systemd or equivalent — so the process is
restarted if it dies. Process reaping is not a concern here: `tini` is in the
image because a container's PID 1 has that duty and the shell entrypoint would
not do it, which is not your situation on a normal init system.

## Backup strategy

The instance is in SQLite, so backing it up is backing up a file. The files
kept in the functions' folders are not in it: back up the `functions/`
directory — or its volume — on your side, like any other data on a server.
For the database:

1.  **Snapshot**: copy `data.db` out of `pb_data`. PocketBase can vacuum into a
    backup file.
2.  **PocketBase backups**: the admin UI at `/_/` (`Settings` → `Backups`) zips
    the whole data directory.
3.  **Litestream**: a continuous mirror to S3-compatible storage, always
    current, which is a different guarantee from a periodic dump — there is no
    window during which the last hour is missing. See
    [14 - Litestream Replication](14-litestream-replication.md).

## Updating FaaSBox

1.  Pull the latest code or image.
2.  Rebuild and restart the container or service.
3.  PocketBase applies its own migrations at startup. FaaSBox creates its four
    collections if they are absent — `faasbox_functions`, `faasbox_api_keys`,
    `faasbox_triggers`, `faasbox_logs` — adds missing fields to
    `faasbox_functions`, and resizes the `stdout`, `stderr` and
    `requestPayload` fields of `faasbox_logs` to match the current
    `FAASBOX_MAX_LOG_OUTPUT` and `FAASBOX_MAX_LOG_PAYLOAD`
    (see [04 - Environment Variables](04-environment-variables.md)). It never
    removes or renames a field.

    **The triggers collection was renamed** to `faasbox_triggers`, because it
    holds startup triggers as well as scheduled ones. **No migration is
    provided.** On a database that predates the rename, startup finds no
    `faasbox_triggers` and creates an empty one, leaving the old collection
    untouched beside it: the triggers it holds stop firing and the editor shows
    none. Recreate them, or start from an empty data directory.

    Two more — `faasbox_oauth_clients` and `faasbox_oauth_grants` — are created
    the first time the OAuth endpoints go up, which is to say the first startup
    with a valid `FAASBOX_PUBLIC_URL`. An instance that never sets it never
    carries them.
