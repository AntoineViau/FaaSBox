package main

import (
	"errors"
	"net/http"

	"github.com/pocketbase/pocketbase/core"
)

// This file answers a request under /f/ with the function behind it: let the
// visitor in, run, write the page or the failure. Transport only, like
// invokeHandler. What a function answers is decoded by responseenvelope.go;
// running it is the shared verb of invokeops.go, with the decisions that are
// this route's own: how a segment resolves (routedFunction, pages.go), what
// stdout must be, and — on a showcase — that the run is not recorded.
//
// "Without a key" is not always "anyone": a function that carries accounts
// (pageaccounts.go) asks a visitor for Basic Auth credentials, and only one who
// signs in reaches it (pageauth.go). The files of its public/ folder go through
// the same door (admitVisitor), then through pagestatic.go.

// pageHandler answers /f/{idOrName}, and the writes on /f/{idOrName}/. path is
// routedInvocation, recorded or not as mountPages decided.
//
// When the function carries a site, a reader is sent to its address, trailing
// slash included (redirectToSite), script or not. The function answers the
// writes, and the readers of a function without public/index.html.
func pageHandler(e *core.RequestEvent, functionsDir string, path invocationPath) error {
	visit, err := admitVisitor(e, path)
	if visit == nil {
		return err
	}
	if sent, err := redirectToSite(e, functionsDir, visit); sent {
		return err
	}
	return runPage(e, functionsDir, path, visit)
}

// pageVisit is a request /f/ let in: the function it designates, and the name
// the visitor signed in with — "" on a page that asks for no account.
type pageVisit struct {
	page *core.Record
	user string
}

// admitVisitor is the one check in front of everything under /f/, the files
// included. It answers the refusal itself, and the visit is then nil.
//
// **The page is resolved and the visitor checked first**, before a body is
// read, a file opened or a slot taken: an absent page answers 404, a protected
// one a fixed 401 to whoever cannot sign in — nothing run, recorded or logged,
// and nothing said of which files exist.
func admitVisitor(e *core.RequestEvent, path invocationPath) (*pageVisit, error) {
	segment := e.Request.PathValue("name")
	page, err := resolvePage(e.App, path, segment)
	if err != nil {
		return nil, answerPageFailure(e, invokeOutcome{}, err)
	}

	user, pass, ok := e.Request.BasicAuth()
	visitor, err := authenticatePageVisitor(e.App, page.Id, user, pass, ok)
	if errors.Is(err, errPageAuthRequired) {
		// realm is the segment as asked — a validName needs no escaping — and
		// one per page keeps a browser's credentials of two pages apart.
		e.Response.Header().Set("WWW-Authenticate", `Basic realm="`+segment+`", charset="UTF-8"`)
		return nil, e.JSON(http.StatusUnauthorized, map[string]string{"error": errPageAuthRequired.Error()})
	}
	if err != nil {
		e.App.Logger().Error("faasbox route: failed to read the accounts of a page",
			"functionId", page.Id, "error", err)
		return nil, answerPageFailure(e, invokeOutcome{}, errResolveFailed)
	}
	return &pageVisit{page: page, user: visitor}, nil
}

// runPage runs the function of an admitted visit and writes its page.
//
// The function is invoked by its **id**: the page signed in to is the one that
// runs, even if a rename hands the segment to another function in between. A
// route turned off in between answers 404, from the second resolution, as
// intended.
func runPage(e *core.RequestEvent, functionsDir string, path invocationPath, visit *pageVisit) error {
	body, refused := readInvocationBody(e.Request)
	if refused != nil {
		return e.JSON(refused.status, map[string]string{"error": refused.message})
	}

	outcome, err := invokeFunction(e.Request.Context(), e.App, functionsDir, path,
		visit.page.Id, newHTTPInput(e.Request, body, triggerRoute, visit.user))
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

// resolvePage is the first resolution of a visit, by the path's own rule: a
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
