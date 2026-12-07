package main

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
	"golang.org/x/crypto/bcrypt"
)

// The accounts that protect the public page of a function: a username and a
// password, Basic Auth (RFC 7617). A function that carries at least one asks a
// visitor of /f/ for valid credentials; a function that carries none serves its
// page to anyone, as it always did.
//
// **They live in a collection of their own, one account per row**, and neither
// on the route trigger nor in a JSON field of the function. replaceTriggers
// deletes and recreates every trigger of a function at each write through the
// management API, so accounts carried by a trigger would vanish with any PUT
// that did not send them back — and a password cannot be read back, so nobody
// could. A whole list written in one go would rebuild the plainEnv trap, where
// a body naming one secret erases the others. Here every gesture is per
// account: add or replace one, delete one. Nothing replaces the set.
//
// The operations follow manageops.go: callable without a request, the scope
// passed in. pageaccountshttp.go and mcppageaccounts.go are their transports,
// pageauth.go checks a visitor. The password is never stored, logged or
// answered: only its bcrypt hash is kept, and no response carries the hash.

const faasboxPageAccountsCollection = "faasbox_page_accounts"

// The two bounds a credential is held to, and nothing for comfort: the user is
// responsible for what they choose. 72 is bcrypt's own limit — it refuses past
// it on hashing, truncates silently on comparing — and saying so beats both.
const (
	maxUsernameBytes = 255
	maxPasswordBytes = 72
)

// The refusals of the accounts of a page. The wording is the HTTP body and what
// an agent reads over MCP.
var (
	errInvalidUsername = errors.New("invalid username")
	errInvalidPassword = errors.New("invalid password")
	errMissingUsername = errors.New("missing username")
	errAccountNotFound = errors.New("account not found")
)

// classifyPageAccountFailure gives the refusals above their status.
// classifyManageFailure consults it first, so they stay in the one enumeration
// both transports read — and none of them is mistaken for a fault of ours,
// which mcpFailure would hide from the agent.
//
// None of them is a 401 or a 403: the editor reads those two as a dead session
// and signs the user out.
func classifyPageAccountFailure(err error) *manageRefusal {
	switch {
	case errors.Is(err, errInvalidUsername), errors.Is(err, errInvalidPassword),
		errors.Is(err, errMissingUsername):
		return &manageRefusal{status: http.StatusBadRequest, message: err.Error()}
	case errors.Is(err, errAccountNotFound):
		return &manageRefusal{status: http.StatusNotFound, message: errAccountNotFound.Error()}
	}
	return nil
}

// ensurePageAccountsCollection creates faasbox_page_accounts if it does not
// exist.
//
// The function is a relation, as on the triggers: the id is the handle, so a
// rename breaks nothing, and CascadeDelete takes the accounts with the function
// without cleanup code of ours. It therefore requires faasbox_functions to
// exist already: OnServe creates that collection first.
//
// The username is sealed at rest (encryptedTextFields). The hash is not, and
// must not be: a hash is never encrypted (cryptofields.go). Hidden, with
// hidePasswordHashHook for a superuser session, keeps it out of every
// collections API response, realtime messages included.
//
// No access rule: PocketBase reserves the collection to a superuser.
//
// The uniqueness of a name per function cannot be an index: the name is sealed,
// and two nonces never collide. setPageAccount holds it in a transaction.
func ensurePageAccountsCollection(app core.App) error {
	if _, err := app.FindCollectionByNameOrId(faasboxPageAccountsCollection); err == nil {
		return nil
	}

	functions, err := app.FindCollectionByNameOrId(faasboxFunctionsCollection)
	if err != nil {
		return fmt.Errorf("collection %s not found: %w", faasboxFunctionsCollection, err)
	}

	col := core.NewBaseCollection(faasboxPageAccountsCollection)
	col.Fields.Add(
		&core.RelationField{
			Name:          "function",
			Required:      true,
			MaxSelect:     1,
			CascadeDelete: true,
			CollectionId:  functions.Id,
		},
		&core.TextField{Name: "username", Required: true},
		&core.TextField{Name: "passwordHash", Required: true, Hidden: true},
		&core.AutodateField{Name: "created", OnCreate: true},
		&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
	)
	return app.Save(col)
}

// hidePasswordHashHook is the OnRecordEnrich hook that keeps the hash of an
// account out of a serialised response, whoever asked.
//
// Hidden is not enough: PocketBase unhides every field for a superuser session
// — the editor is one — at the innermost end of the enrich chain, on the record
// routes and on expanded relations. So the field is hidden again once e.Next()
// has returned: a hash a session could read, a stolen one could take offline.
func hidePasswordHashHook(e *core.RecordEnrichEvent) error {
	if err := e.Next(); err != nil {
		return err
	}
	e.Record.Hide("passwordHash")
	return nil
}

// pageAccountUsername is the only way to read the sealed username of an account.
func pageAccountUsername(app core.App, record *core.Record) string {
	return decryptedText(app, record, "username")
}

// pageAccount is what the accounts of a page publish: the name and the dates,
// never the password nor its hash.
type pageAccount struct {
	Username string `json:"username"`
	Created  string `json:"created"`
	Updated  string `json:"updated"`
}

// pageAccountOf renders one account. The dates go out as RFC3339 UTC, like every
// date of this API.
func pageAccountOf(app core.App, record *core.Record) pageAccount {
	return pageAccount{
		Username: pageAccountUsername(app, record),
		Created:  rfc3339(record.GetDateTime("created")),
		Updated:  rfc3339(record.GetDateTime("updated")),
	}
}

func rfc3339(date types.DateTime) string {
	return date.Time().UTC().Format(time.RFC3339)
}

// checkUsername holds a name to what RFC 7617 imposes. Not empty. No colon: the
// client splits user-pass on the first one, so a name carrying one could never
// sign in. No control character, which the RFC forbids. Valid UTF-8, which the
// charset the challenge announces promises. 255 bytes at most. A space, an
// accent or an @ are the user's.
func checkUsername(username string) error {
	if username == "" || len(username) > maxUsernameBytes || !utf8.ValidString(username) ||
		strings.ContainsRune(username, ':') || strings.ContainsFunc(username, unicode.IsControl) {
		return errInvalidUsername
	}
	return nil
}

// checkPassword holds a password to bcrypt's limit and to not being empty. No
// minimum length: the user is responsible for what they choose.
func checkPassword(password string) error {
	if password == "" || len(password) > maxPasswordBytes {
		return errInvalidPassword
	}
	return nil
}

// functionPageAccounts returns the accounts of a function. The relation is in
// the clear, so the filter runs in SQL; the names are not, and are compared by
// whoever reads them.
func functionPageAccounts(app core.App, functionId string) ([]*core.Record, error) {
	return app.FindAllRecords(faasboxPageAccountsCollection, dbx.HashExp{"function": functionId})
}

// findPageAccount returns the account of a function under that name, or nil.
func findPageAccount(app core.App, functionId, username string) (*core.Record, error) {
	records, err := functionPageAccounts(app, functionId)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if pageAccountUsername(app, record) == username {
			return record, nil
		}
	}
	return nil, nil
}

// listPageAccounts returns the accounts of the function a caller designates,
// sorted by name. An empty list is a page open to anyone.
func listPageAccounts(app core.App, allowed []string, idOrName string) ([]pageAccount, error) {
	fn, err := scopedFunction(app, allowed, idOrName)
	if err != nil {
		return nil, err
	}

	records, err := functionPageAccounts(app, fn.Id)
	if err != nil {
		return nil, err
	}
	accounts := make([]pageAccount, 0, len(records))
	for _, record := range records {
		accounts = append(accounts, pageAccountOf(app, record))
	}
	slices.SortFunc(accounts, func(a, b pageAccount) int { return strings.Compare(a.Username, b.Username) })
	return accounts, nil
}

// setPageAccount adds an account to the page of a function, or replaces the
// password of the account of that name. created says which.
//
// The hash is computed before the transaction — bcrypt is slow by design, and
// the write lock has no reason to wait on it. The lookup and the write share one
// transaction: the name is sealed, no index can hold it unique, so two writes of
// the same name must not both see it absent.
func setPageAccount(app core.App, allowed []string, idOrName, username, password string) (pageAccount, bool, error) {
	fn, err := scopedFunction(app, allowed, idOrName)
	if err != nil {
		return pageAccount{}, false, err
	}
	if err := checkUsername(username); err != nil {
		return pageAccount{}, false, err
	}
	if err := checkPassword(password); err != nil {
		return pageAccount{}, false, err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		// The length was checked above: what is left is ours, and the error
		// carries no part of the password.
		return pageAccount{}, false, err
	}

	var saved *core.Record
	created := false
	err = app.RunInTransaction(func(txApp core.App) error {
		record, err := findPageAccount(txApp, fn.Id, username)
		if err != nil {
			return err
		}
		if record == nil {
			col, err := txApp.FindCollectionByNameOrId(faasboxPageAccountsCollection)
			if err != nil {
				return err
			}
			record = core.NewRecord(col)
			record.Set("function", fn.Id)
			record.Set("username", username)
			created = true
		}
		record.Set("passwordHash", string(hash))
		saved = record
		return txApp.Save(record)
	})
	if err != nil {
		return pageAccount{}, false, err
	}
	return pageAccountOf(app, saved), created, nil
}

// deletePageAccount removes the account of that name from the page of a
// function. Removing the last one opens the page to anyone: the caller is told
// so where it decides — the editor's confirmation, the tool description.
func deletePageAccount(app core.App, allowed []string, idOrName, username string) error {
	fn, err := scopedFunction(app, allowed, idOrName)
	if err != nil {
		return err
	}
	if username == "" {
		return errMissingUsername
	}

	return app.RunInTransaction(func(txApp core.App) error {
		record, err := findPageAccount(txApp, fn.Id, username)
		if err != nil {
			return err
		}
		if record == nil {
			return errAccountNotFound
		}
		return txApp.Delete(record)
	})
}
