package main

import (
	"encoding/json"
	"net/http"

	"github.com/pocketbase/pocketbase/core"
)

// This file carries the accounts of a public page over HTTP: list, add or
// replace, delete. Transport only, in the sense manage.go is — read the segment,
// the body or the query, read the scope, call the operation of pageaccounts.go,
// turn what comes back into a status. The three routes live in the management
// group: a key carrying canManage reaches them within its scope, and a superuser
// session goes through as it does on every management route.
//
// The username travels in the body (PUT) or in the query (DELETE), never in the
// path: a free name has no business surviving the escaping of a segment.

// pageAccountRequest is the body PUT accepts.
type pageAccountRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// pageAccountsHandler answers GET /api/faasbox/functions/{idOrName}/page-accounts.
func pageAccountsHandler(e *core.RequestEvent) error {
	allowed, err := requestKeyScope(e)
	if err != nil {
		return answerFunctionLookup(e, err)
	}

	accounts, err := listPageAccounts(e.App, allowed, e.Request.PathValue("name"))
	if err != nil {
		return answerManageFailure(e, err, "cannot read the accounts")
	}
	return e.JSON(http.StatusOK, map[string]any{"accounts": accounts, "count": len(accounts)})
}

// setPageAccountHandler answers PUT
// /api/faasbox/functions/{idOrName}/page-accounts: 201 for a new account, 200
// for a password replaced.
func setPageAccountHandler(e *core.RequestEvent) error {
	allowed, err := requestKeyScope(e)
	if err != nil {
		return answerFunctionLookup(e, err)
	}

	var body pageAccountRequest
	if err := json.NewDecoder(e.Request.Body).Decode(&body); err != nil {
		return e.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid JSON body"})
	}

	account, created, err := setPageAccount(e.App, allowed, e.Request.PathValue("name"), body.Username, body.Password)
	if err != nil {
		return answerManageFailure(e, err, "cannot save the account")
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return e.JSON(status, account)
}

// deletePageAccountHandler answers DELETE
// /api/faasbox/functions/{idOrName}/page-accounts?username=<name>.
func deletePageAccountHandler(e *core.RequestEvent) error {
	allowed, err := requestKeyScope(e)
	if err != nil {
		return answerFunctionLookup(e, err)
	}

	if err := deletePageAccount(e.App, allowed, e.Request.PathValue("name"),
		e.Request.URL.Query().Get("username")); err != nil {
		return answerManageFailure(e, err, "cannot delete the account")
	}
	return e.NoContent(http.StatusNoContent)
}
