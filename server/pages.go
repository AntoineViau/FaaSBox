package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
)

// The one road into a function that asks for no key: /f/{idOrName}, opened per
// function by a trigger of kind "route", and served on a host of its own. The
// same trigger publishes the files of the function's public/ folder, under
// /f/{idOrName}/: serving them is pagestatic.go's, and runs nothing.
//
// **Why a second host.** The editor keeps the superuser token in localStorage,
// which any script served from the same origin can read. A page written by a
// function and served beside the editor would only need one reflected XSS to
// hand over the whole instance. So the pages live on a host declared by
// FAASBOX_PAGES_URL, and a gate on the root router keeps the two apart in both
// directions: nothing but /f/ answers on the pages host, and /f/ answers
// nowhere else. Without the variable the feature does not exist — the same model
// as FAASBOX_PUBLIC_URL for OAuth, except that /f/ still answers 404 rather
// than the editor.
//
// The gate is what holds, more than the comparison with FAASBOX_PUBLIC_URL made
// at startup: a browser derives an origin from the host it asked for, and the
// gate decides on that same host. No origin can therefore be served both the
// editor and a page, whatever the operator configured.
//
// This file holds what is decided before a request is answered: which patterns
// exist, which host each belongs to, and which function a route opens. Answering
// — the check of the visitor, the run, the failures — is pagehandler.go.
//
// Where the pages are served — reading FAASBOX_PAGES_URL and saying so at
// startup — is in pagesconfig.go: a configuration read once, apart from what
// answers a request.

// The three patterns /f/ is registered on, and what the gate recognises.
//
// The root of the site answers the same with and without its trailing slash, and
// splits on the method: GET and HEAD read public/index.html — through a redirect
// when the slash is missing — and fall back to the function, while a write always
// reaches the function, so a form in either page posts back to the same address.
// Below the root nothing ever runs: each robot asking for a path that does not
// exist would take an execution slot.
const (
	pageRoute      = "/f/{name}"           // GET and HEAD: to the slash when there is a site; else the function
	pageRootRoute  = "/f/{name}/{$}"       // POST, PUT, PATCH, DELETE: the function
	pageFilesRoute = "/f/{name}/{path...}" // GET and HEAD: public/, then the function at the root
)

// mountPages poses the host gate and, when the pages are configured, registers
// /f/{idOrName} and what is under it.
//
// The gate is posed **either way**. Without pages it is what answers 404 under
// /f/: left alone, a GET there would reach the SPA catch-all and show the
// editor to whoever followed a link to a page that is no longer served.
//
// It goes on the root router, like refuseWrites, so it covers PocketBase's own
// routes — /api/, the admin at /_/ — and the SPA catch-all as well as ours.
//
// The methods are registered one by one: Any("/f/{name}") panics at startup
// against the GET /{path...} catch-all, which ServeMux finds both more and less
// specific. GET covers HEAD. OPTIONS never reaches the function: PocketBase's
// CORS middleware answers a preflight before any route.
//
// **A showcase serves the pages too, and records none of their runs.** A GET on
// /f/ runs code, and on an ordinary instance it writes a log entry carrying the
// visitor's envelope. refuseWrites cannot close that by method — its list of
// writing GETs names exact pairs, and /f/ is a family of paths — so the write
// is removed instead: the run is unrecorded, and the GET writes nothing. The
// four other methods are registered all the same; refuseWrites, posed first,
// answers them 403 like any other write.
func mountPages(e *core.ServeEvent, cfg pagesConfig, functionsDir string, showcase bool) {
	e.Router.BindFunc(pagesHostGate(cfg.Host))
	if cfg == noPages {
		return
	}
	path := routedInvocation
	path.unrecorded = showcase
	run := func(re *core.RequestEvent) error {
		return pageHandler(re, functionsDir, path)
	}
	e.Router.GET(pageRoute, run)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		e.Router.Route(method, pageRoute, run)
		e.Router.Route(method, pageRootRoute, run)
	}
	e.Router.GET(pageFilesRoute, func(re *core.RequestEvent) error {
		return pageFilesHandler(re, functionsDir, path)
	})
}

// pagesHostGate keeps the pages and everything else on two hosts. One rule, two
// directions: on the pages host only /f/ answers — not the editor, not
// auth-with-password, whose session would land in the localStorage of the
// exposed origin — and anywhere else /f/ is closed, or a link to the main host
// would be all an attacker needs. An empty pagesHost — no pages — leaves the
// second direction alone: /f/ answers 404 everywhere.
//
// **The decision rests on the route ServeMux matched** (Request.Pattern), not
// on a reading of the path. The two disagree on encoded paths: ServeMux splits
// the escaped path on its literal slashes and unescapes each segment after, so
// /f%2Fx is one segment that only the SPA catch-all matches, while /%66/x is
// /f/{name} itself, and /%66/x/y a file under it. Reading URL.Path would let the
// first serve the editor on the pages host and the second run a function on the
// main one. The decoded prefix is still refused off the pages host, which is
// what keeps /f/... from falling through to the SPA when no /f/ route is
// registered at all.
//
// The Host header is compared as received. X-Forwarded-Host is not read, for
// the reason the OAuth issuer ignores it: what this server is called must not be
// whatever a proxy feels like saying.
func pagesHostGate(pagesHost string) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		onPages := pagesHost != "" && strings.EqualFold(e.Request.Host, pagesHost)
		page := isPagePattern(e.Request.Pattern)

		allowed := page
		if !onPages {
			allowed = !page && !strings.HasPrefix(e.Request.URL.Path, "/f/")
		}
		if !allowed {
			return e.JSON(http.StatusNotFound, map[string]string{"error": "not found"})
		}
		return e.Next()
	}
}

// isPagePattern reports whether a matched pattern — "METHOD path", as PocketBase
// registers them — is one of the three of /f/.
func isPagePattern(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return path == pageRoute || path == pageRootRoute || path == pageFilesRoute
}

// routedInvocation is the path /f/ takes: only a function a route opened is
// reachable, and stdout must be a response envelope.
var routedInvocation = invocationPath{
	resolve: routedFunction,
	decode: func(stdout string, truncated bool) (any, error) {
		return decodeResponseEnvelope(stdout, truncated)
	},
}

// routedFunction resolves a segment to a function that its active route trigger
// opens. A function without one is answered exactly as an absent function is:
// whether it exists is not the visitor's business.
//
// The three columns queried are left in the clear (cf. ensureTriggersCollection),
// so the filter runs in SQL. A function carries one route at most
// (refuseSecondRoute), and the filter would take the first all the same.
func routedFunction(app core.App, idOrName string) (*core.Record, error) {
	fn, err := resolveFunction(app, idOrName)
	if err != nil {
		return nil, err
	}
	_, err = app.FindFirstRecordByFilter(faasboxTriggersCollection,
		"function = {:id} && kind = 'route' && active = true",
		dbx.Params{"id": fn.Id})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &errNotFound{Name: idOrName}
	}
	if err != nil {
		return nil, err
	}
	return fn, nil
}

// refuseSecondRoute holds a function to one route trigger, active or not. The
// page has one address and one set of accounts, so a second route would only be
// a second switch for the same thing, and the editor could not say which one
// publishes it. Called by validateTriggerHook on every write of a route, so the
// rule holds for the editor, the management API, MCP and the admin alike.
//
// The record under save is left out of the lookup, so rewriting a route — a
// rename, a toggle — is not refused by itself. replaceTriggers deletes before it
// creates, inside the same transaction, so a PUT moving the route from one
// trigger to another passes; two routes in one body do not.
func refuseSecondRoute(app core.App, record *core.Record) error {
	_, err := app.FindFirstRecordByFilter(faasboxTriggersCollection,
		"function = {:function} && kind = 'route' && id != {:id}",
		dbx.Params{"function": record.GetString("function"), "id": record.Id})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return apis.NewBadRequestError(
		"A function has one public route at most, and this one already has it. Change that route, or delete it first.",
		nil)
}
