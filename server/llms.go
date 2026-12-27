package main

import (
	"net/http"

	"github.com/pocketbase/pocketbase/core"
)

// This file serves /llms.txt: the guide an agent reads when all it holds is an
// API key and the address of this instance — no MCP client, nothing to
// configure. The user pastes one prompt, the agent reads this, then calls the
// management API with the key.
//
// The name follows the llms.txt proposal (llmstxt.org): a Markdown file at the
// root, opening on an H1 and a quoted summary. What follows departs from it on
// purpose — the proposal fills its sections with links to Markdown pages, and
// this instance has none to link to, while the docs on GitHub would describe
// another version than the one answering. So the sections carry the content.
//
// It teaches the same contract as the MCP instructions, read from the same
// source (agentcontract.go), and adds what MCP declares through its tool
// schemas: the routes, the bodies, the traps. The guardrails a tool applies in
// code — update_function merging what the agent left out — do not exist here;
// the sixth point of the contract says so instead, which is weaker, and the
// documentation says that too.
//
// Public, like the convention it follows: an agent fetching a page sends no
// header. That is why two things are left out. The version, which is not public
// (cf. versionHandler). And any origin read off the request: Host and
// X-Forwarded-* are whatever the caller says, and FAASBOX_PUBLIC_URL is absent
// precisely on the instances where a key is the only way in. Paths are relative
// to wherever the file was fetched from; the prompt the AI Agent page hands out
// carries the absolute address.

// llmsTxtHandler answers GET /llms.txt. The guide is composed once, when the
// route is mounted: everything it depends on is read at startup and does not
// move.
func llmsTxtHandler(instanceName, operatorNote string, pages pagesConfig) func(*core.RequestEvent) error {
	body := llmsTxt(instanceName, operatorNote, pages)
	return func(re *core.RequestEvent) error {
		return re.String(http.StatusOK, body)
	}
}

// llmsTxt composes the guide: the title the MCP server announces, the summary,
// the note of the operator when there is one, the HTTP API, the writing contract
// with its sixth point as it holds over HTTP, what a route publishes, and where
// this instance serves its public pages.
//
// The note comes right after the summary because the llms.txt proposal wants the
// title, then the quote, ahead of anything else.
func llmsTxt(instanceName, operatorNote string, pages pagesConfig) string {
	_, title := mcpIdentity(instanceName)
	return "# " + title + "\n\n" +
		llmsSummary + "\n\n" +
		operatorParagraph(operatorNote) +
		llmsHTTPAPI + "\n\n" +
		"## Writing a function\n\n" +
		writingContract + "\n\n" + httpWritesReplace + "\n\n" +
		routeContract + "\n\n" +
		"## Public pages\n\n" +
		pagesParagraph(pages) + "\n"
}

// llmsSummary is the quoted summary the proposal puts right under the title.
// It also points a client that speaks MCP to /mcp, where the same rights come
// with a merge the agent does not have to perform.
const llmsSummary = `> FaaSBox runs short TypeScript functions on Bun, called over HTTP, on a
> schedule, or as public pages. This file is for an agent holding an API key of
> this instance: it is all you need to write, run and inspect functions over
> plain HTTP. A client that speaks MCP should connect to /mcp instead — the same
> rights and the same contract, and its update tool merges for you.`

// llmsHTTPAPI is what MCP declares through its tool schemas and descriptions,
// written for an agent with curl.
//
// Distilled from docs/09-api-reference.md, sections 1 to 4 and those on a
// function's files and on the accounts of its page, and from
// docs/13-ai-agents.md for the traps. Code samples
// are indented rather than fenced: this is a Go raw string, and a backtick would
// close it.
const llmsHTTPAPI = `## Calling this instance

Every path below is relative to the origin you fetched this file from. Send the
key on every request:

    X-API-Key: fbx_...

Writing, reading and deleting functions needs a key carrying the "Can manage
functions" flag (canManage). Creating one also needs an open scope: a key
restricted to some functions changes and deletes those, and creates none.
Bodies are JSON unless said otherwise. Every route under /api/ shares a rate
limit; over it, the answer is 429.

{idOrName} designates a function by its id or its name. The id never changes
and survives a rename: use it once you have it.

## Routes

    GET    /functions                         what the key reaches
    POST   /api/faasbox/functions             create         201, 409 if the name is taken
    GET    /api/faasbox/functions/{idOrName}  read           200, 404
    PUT    /api/faasbox/functions/{idOrName}  replace whole  200, 404: never creates, never renames
    DELETE /api/faasbox/functions/{idOrName}  delete         204
    GET    /api/faasbox/functions/{idOrName}/logs?limit=N    the last runs, newest first
    POST   /invoke/{idOrName}                 run it now
    GET    /api/faasbox/functions/{idOrName}/files?path=DIR           list a folder level
    GET    /api/faasbox/functions/{idOrName}/files/content?path=FILE  read a text file
    PUT    /api/faasbox/functions/{idOrName}/files/content?path=FILE  upload, raw body: root or public/
    DELETE /api/faasbox/functions/{idOrName}/files/content?path=FILE  delete a file: root or public/
    GET    /api/faasbox/functions/{idOrName}/page-accounts            the accounts of its public page
    PUT    /api/faasbox/functions/{idOrName}/page-accounts            add or replace one
    DELETE /api/faasbox/functions/{idOrName}/page-accounts?username=NAME  delete one

GET /functions answers {"functions":[{"id","name","invoke"}],"count"}. A function
whose script is disabled, such as a site served from its public/ folder, is
listed too: invoking it answers 404 while its script is disabled. A 401 means
the key is missing or wrong, a 403 that it lacks canManage, has expired, or does
not reach that function.

## The body of POST and PUT

    {
      "name": "hello",
      "script": "const req = JSON.parse(await Bun.stdin.text());\nconst { name } = JSON.parse(req.body || \"{}\");\nconsole.log(JSON.stringify({ hello: name }));",
      "packageJson": "{\"dependencies\":{}}",
      "sampleBody": "{\"name\":\"Ada\"}",
      "sampleHeaders": [{ "name": "Content-Type", "value": "application/json" }],
      "plainEnv": { "API_TOKEN": "..." },
      "triggers": [
        { "name": "nightly", "kind": "cron", "schedule": "0 3 * * *", "timezone": "Europe/Paris", "payload": {}, "active": true },
        { "name": "boot", "kind": "startup", "startupDelayMinutes": 5, "active": true },
        { "name": "public", "kind": "route", "active": true }
      ]
    }

- "name" is read by POST only. On PUT the path designates the function, and a
  "name" in the body may only repeat it.
- "script" is the source, "packageJson" a package.json as a string.
- "scriptDisabled": true declares a site: the function runs no code and only
  serves the files of its public/ folder, and "script" may be empty. Left out,
  it is false — on PUT too — and an empty "script" is then a 400. A disabled
  script stays stored as long as each PUT sends it back: sending false again
  then runs it.
- "sampleBody" and "sampleHeaders" are the sample call saved with the function:
  the request the editor replays when someone clicks Run. Write the call the
  function expects. Everyone who can read the function reads its sample, so put
  the shape of a signed request there, never a live secret.
- "plainEnv" becomes the function's environment (process.env). It is written
  and never read back: GET does not return it. Real secrets go there. Like
  "triggers", it is the complete set, not a patch: see point 6 below.
- "triggers" is the complete set, not a patch. A cron or startup run reads the
  "name" of its trigger as "triggerName" in the envelope, which tells two
  schedules of one function apart. "kind" left out reads as "cron".
  A "cron" trigger needs a "schedule"; a "startup" or "route" trigger must
  carry none, and a function has one "route" at most. A "payload" reaches a
  cron or startup run as the envelope's "body", as a string.
- The function and its triggers are written together, or not at all.

POST, GET and PUT answer the function: "id", "name", "script", "scriptDisabled",
"packageJson", "sampleBody", "sampleHeaders", "triggers", plus "depsStatus" and
"depsError" for the dependency install. A refusal is a 400 naming what is wrong:
{"error": "...", "fields": {...}}. A rule that depends on the kind of a trigger
answers with "error" alone: read the message.

DELETE removes the function with its triggers and its whole execution history,
and there is no undo. Ask the user before deleting anything.

## Running and reading what ran

POST /invoke/{idOrName} takes any UTF-8 body — JSON, text, XML, a form — up to
1 MB by default, and hands it to the function as the "body" of an HTTP
envelope: a body that is not UTF-8 is a 400, a larger one a 413. Your X-API-Key
never reaches the function. A run that worked answers:

    {"function":"hello","result":{...},"duration_ms":42,"stderr":"","truncated":false}

"result" is what the function printed on stdout, parsed when it is JSON. A run
that failed answers 500 with "error", "stdout" and "stderr": read them to fix
the function. A 500 whose error is about dependencies means the install failed:
fix "packageJson". 504 means the run went past 30 seconds, 429 that every
execution slot is taken. 502 means the output was cut at the capture limit,
1 MB by default, and what is left is not JSON: return less.

GET /api/faasbox/functions/{idOrName}/logs answers the last runs, newest first:
50 by default, "limit" up to 200. It is the only way to see what a cron or
startup run did. Each entry carries "id", "functionName" — the name the
function had when it ran —, "trigger", "status", "durationMs", "stdout",
"stderr", "requestPayload", "exitCode", "truncated" and "created". A stored
entry is cut to fit — 8 KB for each output, 4 KB for the envelope, by default —
and "truncated" says so. "requestPayload" is the envelope the run received: an
object, or an escaped string once it was cut, since it is no longer JSON. It is
null on an entry whose "status" is "missed", which records the runs a cron
trigger missed while the server was down rather than a run.

## Files in a function's folder

A function's folder can hold files of your own. At its root, they are for the
function to read from import.meta.dir — a CSV, a JSON file, a prepared SQLite
database. Under public/, they are the files of a site:

    curl -X PUT -H "X-API-Key: fbx_..." --data-binary @data.csv \
      "/api/faasbox/functions/{idOrName}/files/content?path=data.csv"
    curl -X PUT -H "X-API-Key: fbx_..." --data-binary @site.css \
      "/api/faasbox/functions/{idOrName}/files/content?path=public/css/site.css"

public/ is the only folder you can write into, and its missing folders are
created. As soon as the function has an active "route" trigger, anyone can read
every file under it, at /f/{idOrName}/css/site.css for the one above, and
public/index.html answers at /f/{idOrName}/. Upload a site file by file, and link
between files with relative paths.

The body is the file itself, raw — not JSON, not multipart — up to 32 MB by
default. 201 answers a creation, 200 a replacement. An existing name is a 409
"exists" unless you add &overwrite=1: ask the user before replacing a file. A
name is free — spaces, accents, a leading dot, though a name starting with a dot
is not served from public/ — up to 255 bytes. Any folder but public/ is refused.
Names starting with ".faasbox-" are refused with "reserved name", and so are
"index.ts", "package.json", "bun.lock" and "node_modules" at the root: the
script and the dependencies are written through the function itself. DELETE
answers 204, and there is no undo.

The listing marks "writable": true on what you may replace or delete. Reading a
file answers {"path","size","content"} for a text file up to 256 KB by default;
a binary file is a 415 "binary" and a larger one a 413 "too large": add
&download=1 to fetch the bytes.

These files live on this instance's disk only. They are not in the database,
nothing backs them up, and a host whose disk does not survive a redeployment
loses them.

## Accounts of a public page

A function published by a "route" trigger answers anyone on /f/, and so do the
files of its public/ folder. Give it one account or more and both ask every
visitor for Basic Auth credentials instead, answering 401 to whoever cannot sign
in:

    curl -X PUT -H "X-API-Key: fbx_..." \
      -d '{"username":"alice","password":"..."}' \
      "/api/faasbox/functions/{idOrName}/page-accounts"

201 answers a new account, 200 a password replaced: writing a name that exists
replaces its password. The password is never read back, by you or by anyone —
use one the user gave you, or generate one and give it to the user. A name is
"invalid username" when empty, carrying ":" or a control character, or past 255
bytes; a password is "invalid password" when empty or past 72 bytes. GET
answers {"accounts":[{"username","created","updated"}],"count"}, and an empty
list is a page open to anyone. DELETE answers 204, or 404 "account not found";
deleting the last account opens the page to anyone again, so ask the user
first. The function reads who signed in as "user" in its envelope.

## What this key cannot do

Create API keys, read a secret back, or reach anything but the functions it
designates, their history, their folders and the accounts of their pages.`

// httpWritesReplace is the sixth point of the contract over HTTP.
//
// Nothing merges for the agent here: PUT replaces the function whole, and the
// one protection left is the agent reading this before its first PUT. It names
// the safe gesture — GET, change, PUT the whole object back — which keeps the
// secrets because a GET response carries none.
//
// The trap it has to spell out in full is plainEnv: not only the empty object,
// but a non-empty one, which replaces every secret. An agent "adding a variable"
// sends one, and since it cannot read the others back, it cannot merge them —
// MCP says the same in the schema of update_function.
const httpWritesReplace = `6. Writes replace, they do not patch. PUT replaces the whole function: a field
   the body leaves out becomes empty, so a body carrying only "script" clears
   "packageJson" — and the dependencies with it — and the sample call. GET the
   function, change what you mean to change, and PUT the whole object back: a
   GET response is accepted as is, and carries no "plainEnv", so sending it back
   keeps the secrets. "plainEnv" and "triggers" are the exception, and the trap:
   left out they are preserved, but sent they replace the whole set. A
   "plainEnv" listing one variable deletes every other secret of the function,
   and you cannot read them back to merge: send it only to rewrite all of them,
   with values the user gave you. "plainEnv" sent as an empty object deletes
   every secret, and "triggers" sent as [] deletes every trigger.`
