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
// function by a trigger of kind "route", and served on a host of its own.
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
// What a function answers is decoded by responseenvelope.go; running it is the
// shared verb of invokeops.go, with the decisions that are this route's own:
// how a segment resolves (routedFunction), what stdout must be, and — on a
// showcase — that the run is not recorded.
//
// "Without a key" is not always "anyone": a function that carries accounts
// (pageaccounts.go) asks a visitor for Basic Auth credentials, and only one who
// signs in reaches it (pageauth.go).
//
// Where the pages are served — reading FAASBOX_PAGES_URL and saying so at
// startup — is in pagesconfig.go: a configuration read once, apart from what
// answers a request.

// pageRoute is the pattern /f/ is registered on, and what the gate recognises.
const pageRoute = "/f/{name}"

// mountPages poses the host gate and, when the pages are configured, registers
// /f/{idOrName}.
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
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		e.Router.Route(method, pageRoute, func(re *core.RequestEvent) error {
			return pageHandler(re, functionsDir, path)
		})
	}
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
// /f/{name} itself. Reading URL.Path would let the first serve the editor on the
// pages host and the second run a function on the main one. The decoded prefix
// is still refused off the pages host, which is what keeps /f/... from falling
// through to the SPA when no /f/ route is registered at all.
//
// The Host header is compared as received. X-Forwarded-Host is not read, for
// the reason the OAuth issuer ignores it: what this server is called must not be
// whatever a proxy feels like saying.
func pagesHostGate(pagesHost string) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		onPages := pagesHost != "" && strings.EqualFold(e.Request.Host, pagesHost)
		page := strings.HasSuffix(e.Request.Pattern, " "+pageRoute)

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

// pageHandler answers /f/{idOrName}: transport only, like invokeHandler. path is
// routedInvocation, recorded or not as mountPages decided.
//
// **The page is resolved and the visitor checked first**, before the body is
// read and a slot taken: an absent page answers 404, a protected one a fixed
// 401 to whoever cannot sign in — nothing run, recorded or logged. The function
// is then invoked by its **id**: the page signed in to is the one that runs,
// even if a rename hands the segment to another function in between. A route
// turned off in between answers 404, from the second resolution, as intended.
func pageHandler(e *core.RequestEvent, functionsDir string, path invocationPath) error {
	segment := e.Request.PathValue("name")
	page, err := resolvePage(e.App, path, segment)
	if err != nil {
		return answerPageFailure(e, invokeOutcome{}, err)
	}

	user, pass, ok := e.Request.BasicAuth()
	visitor, err := authenticatePageVisitor(e.App, page.Id, user, pass, ok)
	if errors.Is(err, errPageAuthRequired) {
		// realm is the segment as asked — a validName needs no escaping — and
		// one per page keeps a browser's credentials of two pages apart.
		e.Response.Header().Set("WWW-Authenticate", `Basic realm="`+segment+`", charset="UTF-8"`)
		return e.JSON(http.StatusUnauthorized, map[string]string{"error": errPageAuthRequired.Error()})
	}
	if err != nil {
		e.App.Logger().Error("faasbox route: failed to read the accounts of a page",
			"functionId", page.Id, "error", err)
		return answerPageFailure(e, invokeOutcome{}, errResolveFailed)
	}

	body, refused := readInvocationBody(e.Request)
	if refused != nil {
		return e.JSON(refused.status, map[string]string{"error": refused.message})
	}

	outcome, err := invokeFunction(e.Request.Context(), e.App, functionsDir, path,
		page.Id, newHTTPInput(e.Request, body, triggerRoute, visitor))
	if err != nil {
		return answerPageFailure(e, outcome, err)
	}

	response, ok := outcome.Result.(*pageResponse)
	if !ok {
		// decodeResponseEnvelope is the only decoder of this path; reaching here
		// means the wiring above changed, and the visitor is owed a blank 500.
		e.App.Logger().Error("faasbox route: decoded result is not a page", "function", outcome.Function)
		return e.JSON(http.StatusInternalServerError, map[string]string{"error": "function failed"})
	}
	return writePageResponse(e.Response, response)
}

// resolvePage is pageHandler's first resolution, by the path's own rule: a
// malformed segment or an absent page (both 404), or a failure of ours, logged.
func resolvePage(app core.App, path invocationPath, segment string) (*core.Record, error) {
	if !validName.MatchString(segment) || len(segment) > 64 {
		return nil, errInvalidFunctionName
	}
	page, err := path.resolve(app, segment)
	var notFound *errNotFound
	if err != nil && !errors.As(err, &notFound) {
		app.Logger().Error("faasbox route: failed to resolve the page", "segment", segment, "error", err)
		return nil, errResolveFailed
	}
	return page, err
}

// answerPageFailure turns a refused or failed /f/ request into its response.
//
// Every body is fixed or comes from one of our error types — never stdout,
// never stderr, never the raw execution error: the caller is anyone at all.
// The detail is in faasbox_logs, and in the server log — except on a showcase,
// which keeps neither: its author debugs the page with the demo mode off.
func answerPageFailure(e *core.RequestEvent, outcome invokeOutcome, err error) error {
	var notFound *errNotFound
	switch {
	// A malformed segment designates nothing either, and a 400 would tell a
	// visitor more than the absence does.
	case errors.Is(err, errInvalidFunctionName), errors.As(err, &notFound):
		return e.JSON(http.StatusNotFound, map[string]string{"error": "not found"})
	case errors.Is(err, errTooBusy):
		return e.JSON(http.StatusTooManyRequests, map[string]string{"error": err.Error()})
	case errors.Is(err, errResolveFailed):
		return e.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	case errors.Is(err, errExecTimedOut):
		return e.JSON(http.StatusGatewayTimeout, map[string]string{"error": "function timed out"})
	}

	var refused *errResponseRefused
	if errors.As(err, &refused) {
		// Where the author of the function looks for why the page broke: the
		// reason, the function, and the field or header at fault when there is
		// one — that name came out of stdout, so it stays here.
		e.App.Logger().Warn("faasbox route: response envelope refused",
			"function", outcome.Function, "reason", refused.reason, "subject", refused.subject)
		return e.JSON(http.StatusBadGateway, map[string]string{"error": err.Error()})
	}
	var unusable *errOutputUnusable
	if errors.As(err, &unusable) {
		return e.JSON(http.StatusBadGateway, map[string]string{"error": err.Error()})
	}

	return e.JSON(http.StatusInternalServerError, map[string]string{"error": "function failed"})
}
