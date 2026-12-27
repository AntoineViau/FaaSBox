package main

import "unicode/utf16"

// This file holds what an agent is taught about writing a FaaSBox function,
// whatever way it reaches the instance. Two readers compose it: the MCP server,
// which hands it to a session at initialization (mcpInstructionsFor, mcp.go),
// and the guide served at /llms.txt, which an agent holding nothing but a key
// reads before its first call (llmsTxt, llms.go). Written once, so the two never
// teach different contracts.
//
// Distilled from docs/ — 03-writing-functions.md for the execution contract, the
// naming rule, the caps and the folder each function writes into, 05-triggers.md
// for the triggers, and 09-api-reference.md for what a write replaces. It lives
// in the code rather than in a file on disk so what an agent receives follows
// the version of the server serving it.
//
// Six points, and it stays at six. The first five are the contract and are
// shared. The sixth, what a write replaces, depends on the transport — a tool
// that merges for the agent and a PUT that does not are two different warnings —
// so each reader appends its own. Everything else belongs to whoever owns it:
// the description of the tool it concerns on MCP, the API section of the guide
// over HTTP.
//
// Two shared texts and not one, because a client cuts what it is handed at
// connection: Claude Code keeps the first 4,096 characters of a server's
// instructions, and the agent never sees the rest. writingContract is what every
// function needs and has to fit there, with the sixth point and the address of
// the pages. routeContract is what only a published function
// needs: over MCP it travels with the two tools that write a trigger, each
// under a limit of its own, and the guide, which nothing cuts, prints it after
// the contract. A sentence added to writingContract takes the place of another:
// TestMCPInstructionsFitTheClientLimit counts them.
//
// Two paragraphs sit around the contract and are not points of it, because they
// are facts about this server: what its operator wants an agent to know
// (operatorParagraph), and where its public pages are (pagesParagraph).

// clientLength counts a text the way Claude Code does when it cuts one, in
// UTF-16 units.
func clientLength(s string) int {
	return len(utf16.Encode([]rune(s)))
}

// writingContract is the opening paragraph and the first five points, and
// nothing that names a transport: no tool, no route, no verb of the agent's own
// calls.
//
// The opening paragraph carries the disk, because an agent that had only "a
// separate subprocess" read it as "stateless", and refused its user a database
// FaaSBox can hold. Its snippet concatenates rather than using a template
// literal: this is a Go raw string, and a single backtick would close it.
const writingContract = `FaaSBox runs short TypeScript/JavaScript functions on Bun. Each invocation is a
separate subprocess, but not a stateless one: every function has a folder of its
own on the server's disk, and what it writes there is still there on its next
invocation — enough for a local database, bun:sqlite ships with Bun:

    import { Database } from "bun:sqlite";
    const db = new Database(import.meta.dir + "/data.sqlite", { create: true });

Build paths from import.meta.dir: the working directory is the root of all
functions. Concurrent invocations are concurrent processes: let SQLite do the
locking. Files can also be put in that folder from outside. It is deleted with
the function, lives on this disk only, and nothing backs it up.

Before writing one:

1. Execution contract. stdin carries an **envelope** describing the call, the
   result is JSON on stdout, and stderr is captured as diagnostics:

       const req = JSON.parse(await Bun.stdin.text());
       const data = JSON.parse(req.body || "{}");
       console.error("diagnostics go to stderr");
       console.log(JSON.stringify({ ok: true, data }));

   "body" is always a **string**, byte for byte what was sent, never a parsed
   object. The rest of the envelope follows the trigger:
   - HTTP: {"trigger":"http","method","path","query","headers","body"}, header
     names lowercased, a repeated header or parameter joined by ", ";
   - public route: the same with "trigger":"route", plus "user", the name the
     visitor signed in with, when accounts protect the page;
   - schedule or start: {"trigger":"cron"|"startup","triggerName","body"};
   - made over MCP: {"trigger":"mcp","body"}.
   x-api-key, authorization, cookie and proxy-authorization never reach it.

2. Naming. Letters, digits and hyphens, starting and ending with a letter or a
   digit, 64 characters at most. Any other name is refused with a 400.

3. Size. "script" and "packageJson" are capped at 1048576 characters each, the
   secrets of one function at roughly 75 KB of plaintext.

4. Dependencies install in the background, after the write returns: read the
   function again to follow "depsStatus", or invoke it, which waits for a pending
   install. A failed one leaves no dependencies until "packageJson" is fixed.

5. A trigger points at the function itself, so renaming it keeps it firing.
   "cron" carries a schedule of five fields, minute hour day-of-month month
   day-of-week, read in its "timezone": an IANA name such as "Europe/Paris", UTC
   when omitted. "startup" fires once when the server comes up,
   "startupDelayMinutes" after it, 0 to 1439; creating or changing one does not
   fire it, it waits for the next start. "route" **publishes** the function and
   every file of its public/ folder: anyone, without a key, reaches them at
   /f/{idOrName} on the instance's pages host. Add one only when the user asked
   for a public endpoint, and follow "What a route publishes": stdout must then
   be a response envelope, or the caller gets a 502.`

// routeContract is what a "route" trigger publishes and what the function has
// to answer there: the methods, the response envelope, the public/ folder.
//
// Point 5 of the contract names it by its opening words, "What a route
// publishes", which is how an agent finds it from either reader. It names no
// transport either: every method in it is a visitor's, on the public page.
const routeContract = `What a route publishes. A "route" trigger lets anyone call the function at
/f/{idOrName}, with GET, HEAD, POST, PUT, PATCH or DELETE, and the function reads
the method in its envelope. OPTIONS never reaches it: the server answers a
preflight itself. On that route stdout must be a response envelope and nothing
else — {"status","headers","body","bodyEncoding"} — or the caller gets a 502.
"body" is a string and required; "status" an integer from 200 to 599, 200 when
left out; "headers" a flat object of strings, text/plain when it names no
content-type. Bytes that are not text, such as an image or a PDF, go
base64-encoded in "body", with "bodyEncoding": "base64". A function has one route
at most; a second is refused.

The same trigger publishes the function's public/ folder: each file answers at
/f/{idOrName}/ followed by its path, without running the function, and
public/index.html answers at /f/{idOrName}/ itself. A site that runs no code is
declared with "scriptDisabled": true and needs no script; an empty script is
refused while the script is enabled. When public/index.html exists, GET and HEAD
get that page, with or without the trailing slash, and the script only answers
the other methods: do not add that file to a function whose script must answer a
GET, such as an OAuth callback. With the script disabled, those other methods
answer 404: such a site takes no write. Everything under public/ is readable by
anyone: never put a secret, a database or a source file there. Link between files
with relative paths — a path starting with "/" leaves the site. Names starting
with a dot are not served, and a path that names no file is a 404, never a run.`

// operatorParagraph is what the operator of this instance wants an agent to
// know, announced as theirs so it is not read as a rule of the contract. Without
// a note there is no paragraph, not even an empty one.
//
// Both readers put it ahead of the contract, so it is read before the first
// call. operatorNoteFromEnv guarantees the note holds on its line.
func operatorParagraph(note string) string {
	if note == "" {
		return ""
	}
	return "Note from the operator of this instance: " + note + "\n\n"
}

// pagesParagraph is where this instance serves its public pages, which both
// readers close on.
//
// It is not a seventh point. Like the instance's name in the MCP identity, it is
// a fact about this server rather than a rule of the contract: an agent that
// publishes a function has to be able to tell the user where the page is, and
// nothing else it can reach says so — the API hands back /invoke paths, and the
// instance route is not something an agent is told to read. Without pages it
// says that too, so the agent does not hand out an address that answers 404 —
// without naming a cause: an empty origin covers an absent variable and a
// refused one alike, and only the startup line knows which.
//
// The origin is named once: it can be as long as maxPagesHostLen allows, and it
// counts against the limit the instructions have to fit.
func pagesParagraph(pages pagesConfig) string {
	if pages.Origin == "" {
		return `This instance serves no public page: the operator has public pages off, and
the startup log of the server says why. A "route" trigger is stored but
publishes nothing, and /f/ answers 404, until they are turned on. Say so rather
than handing out an address.`
	}
	return `What a "route" trigger publishes on this instance answers at
` + pages.Origin + `/f/{idOrName}/, site and function alike. Give the
user that address, trailing slash included, once you have published one.`
}
