# 05 - Triggers

A function runs when something asks it to. An HTTP call is one way — see [09 - API Reference](09-api-reference.md#1-invoke-a-function). A **trigger** is the other: the server fires the function itself, on a deadline you declare, and nobody is waiting on the other end.

A trigger comes in three kinds. A **cron** trigger carries a five-field expression and fires on schedule. A **startup** trigger carries no expression and fires once when the server comes up, after a delay you choose. A **public route** fires nothing on its own: it **publishes** the function, so that anyone can call it without a key — see [Public Route](#public-route). Everything below applies to the first two unless it says otherwise — see [Running at Startup](#running-at-startup).

## How it Works

Triggers live in the `faasbox_triggers` collection. FaaSBox reads it at startup and whenever a record changes: cron triggers are handed to PocketBase's internal scheduler, and startup triggers get a timer of their own. A public route is read at every request instead, so switching one on or off takes effect on the next visit.

## Adding a Trigger from the Editor

The easiest way to manage triggers is directly from the FaaSBox Editor:

1. Open your function in the Editor.
2. Switch to the **Triggers** tab.
3. Click **Add trigger**, at the top of the tab. The new trigger appears right under it, with an empty name for you to fill — nothing is written yet, and a trigger cannot be saved without a name.
4. Pick what the trigger is: **Schedule**, **At startup** or **Public route**. For a schedule, configure the expression (click an example in the **Cron syntax** fold, or type your own), the **Timezone** it is read in, the payload, and the active state. **At startup** replaces the schedule field with a delay; **Public route** replaces everything with the public URL of the function.
5. Open the **Advanced** fold if you need to cap concurrency — see **Max queue** below.
6. Click the trigger's own **Save**.

You can toggle triggers on/off, edit their schedule, payload and max queue, or delete them — all from this tab. Once saved, the scheduler picks the changes up in real time, no restart needed.

### The Function Knows Which Trigger Fired

A scheduled run hands the function an envelope naming the trigger that woke it:

```json
{ "trigger": "cron", "triggerName": "nightly at 3", "body": "{\"full\":true}" }
```

`triggerName` is the trigger's own **Name** field, as stored. It is what lets one function serve two schedules and behave differently on each — a full pass at three in the morning and a quick one every hour, say — without giving them deliberately different payloads to tell them apart:

```typescript
const req = JSON.parse(await Bun.stdin.text());
if (req.triggerName === "nightly at 3") { /* the full pass */ }
```

`trigger` reads `startup` instead of `cron` on a [startup trigger](#running-at-startup), and `body` is the payload as a **string** — `"{}"` when the trigger carries none. See [The Input Envelope](03-writing-functions.md#the-input-envelope) for the whole contract.

### A Trigger Follows Its Function

A trigger points at the function itself, not at its name. Two consequences, both of them things you no longer have to think about:

- **Renaming a function leaves its triggers running.** They keep firing on schedule, and the log entries they write carry the new name. Nothing to re-point, nothing to re-save.
- **Deleting a function deletes its triggers.** They go with it, in the same operation. There is no such thing as a leftover schedule firing into the void.

### Each Trigger Is Saved on Its Own

Nothing is written as you type. A trigger you add or edit shows **Save** and **Cancel** on its own line, next to its name: **Save** writes that trigger and only that one, **Cancel** puts back what is stored — or removes a trigger that was never saved. The other triggers are left as they are, saved or not.

**Save** first checks what every trigger needs: a **name**, and for a schedule a **cron expression**. A field left empty is outlined in red and named on the trigger, and nothing is sent until it is filled; an invalid JSON payload is refused the same way, before anything is sent. The server can still refuse what only it can weigh — a cron expression that does not parse, a second public route. Either way, the reason shows on that trigger, in plain words, and the trigger keeps what you typed so you can fix it and click **Save** again.

**Deleting is immediate.** The bin icon asks for confirmation, then deletes the trigger at once; there is no undo. A trigger never saved just leaves the screen.

Switching to another function while a trigger is added or edited and not saved asks you to confirm first — it is dropped when the tab reloads for the function you picked.

### The Cron Syntax Fold

Under the schedule field, the **Cron syntax** fold — closed by default — spells out the five columns and lists ready-made expressions. Click one and it fills the field.

### Timezone

Under the schedule field, a **Timezone** picker says which clock those five columns are read in. `0 3 * * *` set on `Europe/Paris` fires at three in the morning in Paris — in winter and in summer alike, since the zone carries its own daylight-saving rules. Change the zone and the same expression fires at a different absolute moment; the expression itself never has to be rewritten.

A new trigger starts on **your browser's timezone**, which is almost always what you meant. A trigger that carries no zone at all — one written before this field existed, or straight from the Admin UI — reads as **UTC**, which is what it has always done.

The list offers the IANA zone names your browser knows. Anything the server cannot resolve is refused when you save, naming the value.

Three names are refused even though the server *can* resolve them, because none of them names a place:

- **`Local`** is a special value meaning "the timezone of the process", read from `TZ` or `/etc/localtime`.
- **`localtime`** is that same file under another name — some systems put a link to it inside the zone database itself.
- **`posixrules`** is whichever zone the operating system happened to pin there; it is absent from the zone database FaaSBox ships.

The consequence is the same for all three, and it is why they are refused rather than merely discouraged: your trigger would fire on the clock of **the machine**, not on the clock of a place. The same trigger would mean three in the morning in Paris on your laptop and three in the morning UTC on the deployed instance — and it would change again the day the instance moves to another host, silently, with the trigger still reading exactly as you left it. Name the place you mean and the trigger keeps meaning it everywhere.

The zone is ignored on a **startup trigger** — a delay counted from boot has no wall clock — so ticking **Startup trigger** leaves it alone rather than clearing it.

### Max queue

Every trigger carries a **Max queue** setting. It sits behind the **Advanced** fold, closed by default, because most schedules never need it.

It caps how many executions of that trigger may exist at the same time — waiting plus running. Once the cap is reached, further triggers are skipped and a warning is written to the server log.

This matters when a function can take longer to finish than the gap between two triggers. Without a cap, the runs pile up and eat the shared concurrency slots, starving your other functions. With a max queue of `1`, a run still going when the next one is due simply gives up its turn.

Set it to `0` — the default — for no limit. Empty and negative values are read as `0`.

A skipped run is not the same as a missed run: skipping is the behaviour you asked for, while a missed run means the trigger never fired at all because the server was down (see below).

## From the Admin UI (optional)

You never need this — the Triggers tab covers everything below. It is here for when you are already in the collections, or scripting against them:

1.  Open the **PocketBase Admin UI**.
2.  Go to the **faasbox_triggers** collection.
3.  Create a new record with the following fields:
    - **Name**: A descriptive name (e.g., "Daily Cleanup").
    - **Schedule**: A standard cron expression (see below).
    - **Function**: the function to execute, picked from the `faasbox_functions` collection. It is a relation and it is required — a trigger with nothing to fire has no reason to exist.
    - **Payload**: A JSON string. It reaches the function as the `body` field of the envelope, as a string.
    - **Timezone** *(optional)*: an IANA zone name, `Europe/Paris` for instance, saying which clock the schedule is read in. Same setting as **Timezone** in the Editor, described above. Leave it empty for UTC. An unknown zone is refused, and so are `Local`, `localtime` and `posixrules`: each names the clock of the machine rather than a place, so the trigger would change meaning when the instance moves — see [Timezone](#timezone).
    - **Active**: Toggle this to `true` to enable the task.
    - **MaxQueue** *(optional)*: Maximum number of simultaneous executions (waiting + running) allowed for this trigger. Same setting as **Max queue** in the Editor, described above. Set to `0` or leave empty for no limit (default).

The collection also carries a **LastRunAt** field. It is written by the server after each run and used to detect missed runs (see below) — leave it alone.

## Cron Syntax

FaaSBox uses the standard 5-column cron syntax. The five columns are read in the trigger's own **Timezone** — see [Timezone](#timezone) — which is UTC for a trigger that names none:

```text
┌───────────── minute (0 - 59)
│ ┌───────────── hour (0 - 23)
│ │ ┌───────────── day of the month (1 - 31)
│ │ │ ┌───────────── month (1 - 12)
│ │ │ │ ┌───────────── day of the week (0 - 6) (Sunday to Saturday)
│ │ │ │ │
│ │ │ │ │
* * * * *
```

### Common Examples:
- `* * * * *`: Every minute.
- `*/5 * * * *`: Every 5 minutes.
- `0 * * * *`: Every hour (at the start of the hour).
- `0 0 * * *`: Every day at midnight.
- `0 0 * * 1`: Every Monday at midnight.

## Live Updates
The cron scheduler is "hot-reloaded". You don't need to restart the server when you add, modify, or delete a cron trigger in the database. Startup triggers are the exception — see [Running at Startup](#running-at-startup). 
- **Creating/Enabling**: The task starts immediately according to the schedule.
- **Modifying**: The old schedule is canceled and the new one is applied instantly.
- **Deleting/Disabling**: The task is removed from the scheduler immediately.

## Running at Startup

A cron expression cannot say "when the server comes up". A `0 3 * * *` fires at three in the morning whether the box was restarted at noon or never; and a schedule that runs every minute to test a marker burns 1440 runs a day for an event that happens once per redeployment.

A **startup trigger** is that event. Tick **Startup trigger** on a trigger row and the schedule field is replaced by **Run this long after startup**: two fields, hours and minutes. The function then runs once, that long after the server has come up, and again at every restart.

The delay matters as much as the event. A box comes up before the rest of your infrastructure necessarily does, so a function that calls a third-party service, warms a cache from another host, or checks external state should let things settle first. Leave the delay at `0h00` to fire as soon as the server is up.

At most **23h59**. Past a day it is no longer a startup trigger but a schedule, and cron carries that better.

Three things to know:

- **A startup trigger is not hot-reloaded.** Creating one, editing it or switching it on while the server is running fires nothing. It is armed at boot and only at boot, so it waits for the next start. That is the nature of the deadline, not a limitation — the cron triggers next to it are still picked up in real time.
- **The same holds the other way round: switching one off does not disarm it.** A trigger already armed and still counting down its delay fires anyway, even if you untick it or delete it in the meantime — what was armed at boot runs for that boot. Deleting the **function** does stop it, since a run resolves its function when it fires. To be sure a startup trigger will not run, untick it and restart.
- **It fires again at every restart**, including every redeployment. That is the point, and it is also the trap: a startup function that brings the box down will run again the moment it comes back up, and again after that. Nothing on the server side breaks that loop — write the function so a failure is survivable, and test it before ticking the box.
- **Several startup triggers at `0h00` all queue at once** on the shared concurrency slots. That is the normal behaviour for a trigger nobody is waiting on — the run waits its turn rather than being refused — but **Max queue** applies here too, and staggering the delays is usually simpler.

A startup run is a run like any other: it writes an entry to `faasbox_logs` with `trigger` set to `startup`, it stamps `lastRunAt` on the trigger record, and the envelope it hands the function carries `"trigger": "startup"` next to the same `triggerName`.

## Public Route

A cron or startup trigger runs the function for nobody. A **public route** does the opposite: it lets **anyone** run it, without a key and without a session, at

```
https://<pages host>/f/<name-or-id>/
```

The same route publishes the function's `public/` folder: every file in it is served at that address followed by its path, without running anything, and `public/index.html` answers at the address itself. There is no second switch — **everything in `public/` is readable by anyone as soon as the route is active**. See [Serving a Site from `public/`](03-writing-functions.md#serving-a-site-from-public).

The address gives the same answer with or without its trailing slash. Prefer the slash, as the Editor shows it: when `public/index.html` exists, the address without it only redirects there.

That is what a page for a browser needs, and a webhook from a sender that cannot be told to set `X-API-Key` (Stripe, for one), and a link that redirects. Pick **Public route** on a trigger row and the panel shows the public URL, clickable, under a warning saying exactly that: the function answers whoever has the address, and the files of its `public/` folder can be read by them. Once the route is active and saved, the same address also shows under the function's name, below `POST /invoke/<name>`.

- **What the function receives** is the HTTP envelope, with `"trigger": "route"` and the method the visitor used — `GET`, `HEAD`, `POST`, `PUT`, `PATCH` or `DELETE`. The four headers that carry credentials are stripped as on every other path.
- **The page wins over the script.** A `GET` shows `public/index.html` when it exists, and runs the function otherwise. The other methods always reach the function, so a form posting back to its own page works. A script that must answer a `GET` — an OAuth callback, the check of a webhook address — therefore belongs in a function without `public/index.html`; the Editor reminds you of it on the trigger and in the Files tab. Below that address there are only files: a path that names none answers `404`, and the function does not run.
- **What it must print** is a response envelope — status, headers, body — and not a free result: see [Serving a Public Page](03-writing-functions.md#serving-a-public-page).
- **Switching it off or deleting it unpublishes the function and its files** at the next request: `/f/` then answers `404`, exactly as for a function that does not exist.
- **A function has one public route at most.** Once a trigger is the route, saved or not, the **Public route** option is closed on the others and says so; the server refuses a second one too, whoever writes it. To move the route to another trigger, change the first one **and save it** before picking the route on the second.
- **It follows the function** like any trigger: a rename moves the page to the new name — the id keeps working — and deleting the function deletes the route.
- A route carries no schedule (the server refuses one), and its payload, max queue, delay and timezone are ignored: what the function is handed is the request.

The pages are served on a host of their own, declared by `FAASBOX_PAGES_URL`, and never next to the Editor. On an instance where that variable is not set, the option is greyed out and says why, and a public route already saved is shown as **not served**: `/f/` answers `404`, and the route is kept and starts serving once the pages are turned on. See [10 - Deployment](10-deployment.md#serving-public-pages). A [demo instance](15-demo-mode.md) serves its pages too, on `GET` and `HEAD` only, and records none of their runs; its routes show their address, and nothing in them can be edited.

A function run by a public route takes one of the same execution slots as everything else. A visitor who keeps them busy makes `/invoke` answer `429` and makes scheduled runs wait; there is no separate quota for `/f/` and no rate limit on it. A file of `public/` takes no slot: it is served even when they are all busy.

### Protecting the Page with Accounts

A public page answers whoever has its address. To keep one for a few people — an internal page, a dashboard, a tool for a client — give it **accounts**: a username and a password each. As soon as a function carries one, its page **and every file of its `public/` folder** ask every visitor to sign in (HTTP Basic authentication), and the browser shows its own login prompt. With no account, the page is open to anyone again.

The **Page access** section sits in the banner under the function's name, right below its public address, whatever tab is open. It shows up as soon as an active public route is saved, or once the function already carries an account — pages served or not. It says whether the page is **open to anyone who has the address** or **protected**, and by how many accounts. The accounts themselves stay folded until you ask: **Protect with accounts (Basic Auth)** on an open page, **Manage accounts** on a protected one, and **Hide accounts** folds them again.

- **Add** takes a username and a password. **Change password** sets a new one for that name; writing a name that already exists does the same.
- **Delete** asks first. Deleting the **last** account says so: the page becomes open to anyone who has its address.
- **Accounts are saved at once**, each gesture on its own; no Save button covers them.
- **A password is never shown again**, not even to you: the server keeps a hash of it and nothing else. Lost, it is replaced, never read back.
- A username cannot be empty, contain `:` or a control character, or be longer than 255 bytes. A password cannot be empty or longer than 72 bytes. Anything else is yours to choose: there is no minimum length.

The function learns who signed in: its envelope carries the name in `"user"` ([The Input Envelope](03-writing-functions.md#the-input-envelope)). The password never reaches it, nor the execution log.

A visitor who cannot sign in — no credentials, a wrong password, an unknown name — gets the same `401`, and the function does not run: nothing is written to the execution log, and no execution slot is taken. A file that does not exist in `public/` answers that same `401`: nothing tells a visitor who is not signed in which files are there. A page that does not exist still answers `404`, accounts or not; so someone trying names can tell that a protected page exists, without seeing anything of it.

What to know before relying on it:

- **There is no sign-out.** Basic authentication has none: the browser keeps the credentials until it is closed.
- **Each page asks for its own credentials.** The browser keeps them per page, so a visitor signed in to one page is asked again on the next.
- **Serve the pages over HTTPS.** The password travels with every request; over plain `http://`, anyone on the network can read it. FaaSBox does not check this: it is the job of whatever serves the pages host.
- **A password that was accepted is remembered for five minutes**, in memory and in a form nobody can read it back from, so that a page made of many files does not pay the slow comparison for each of them. Changing a password or deleting an account still takes effect at the next request.
- **Nothing limits how many attempts a visitor makes.** Every wrong password costs the server a hash comparison, and nothing locks an account. Choose passwords that are not guessable.
- **The panel does not follow changes made elsewhere live.** An account added by an agent or through the API appears when the function is reloaded.

Accounts can also be managed with a management API key ([09 - API Reference](09-api-reference.md#16-protect-a-public-page)) and by an AI agent ([13 - AI Agents](13-ai-agents.md#what-the-agent-gets)).

## Monitoring Triggers
Every time a trigger fires, it creates an entry in the **faasbox_logs** collection with the `trigger` set to `cron` or `startup` — and every request on a public route writes one with `route`. You can see the success/failure status and the output of the run there.

Each run also stamps the `lastRunAt` field of the trigger record, whatever the outcome — a failed or timed-out run still counts as a run, because what the stamp records is that the trigger fired.

## When the Server Is Down

The scheduler lives inside the FaaSBox process. While the server is stopped — redeployment, maintenance, crash, host restart — **no cron trigger fires, and nothing is queued for later**. Triggers due during that window are simply lost.

This is about cron triggers only: a startup trigger cannot be missed, since the event it waits for is the server coming back. It never produces a `missed` entry.

FaaSBox does not replay them, but it does tell you about them. On every startup, each active cron trigger is checked against the period since its `lastRunAt` (or since its creation date, for one that never ran):

- a warning is written to the application log;
- a single entry with `status: "missed"` and `trigger: "cron"` is added to `faasbox_logs`, carrying the number of occurrences and the period concerned.

The occurrences are counted in the trigger's own timezone, so the number matches the schedule you actually wrote. The two dates in the entry, however, are in **UTC**: what they bound is a period during which the server was down, which is one absolute stretch of time whatever clock you read it from.

You get **one entry per trigger and per startup**, never one per lost occurrence — a trigger scheduled every minute over a two-day outage would otherwise write thousands of rows and flush the rest of your logs.

The count looks back **30 days** at most. Past that bound the entry reports how many runs were missed inside that window, states that older occurrences were not counted, and still tells you when the trigger last ran — so you get both "how bad since the cap" and "silent since when".

One consequence of that bound: a schedule whose period is as long as the window or longer — monthly, yearly, or February 29th — may report **nothing at all** after a very long outage, because none of its occurrences fall inside the window that is actually walked. FaaSBox stays silent rather than claiming a miss it never observed. Anything **weekly or more frequent** is always reported, since its period is shorter than the window.

Because the missed runs are never replayed, a trigger whose work must not be skipped should be written to catch up on its own — for instance by processing everything pending since the last successful run rather than only the current period.

## Best Practices for Triggered Functions
1.  **Timeout Awareness**: A triggered run has the same 30-second timeout as an HTTP invocation. If your task takes longer, consider breaking it into smaller chunks or optimizing it.
2.  **Idempotency**: Ensure your function can be run multiple times without causing side effects if a previous run failed or was interrupted.
3.  **Logging**: Use `console.error` generously in triggered functions so you can debug issues via the execution logs.
