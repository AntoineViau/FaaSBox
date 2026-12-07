package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
	"golang.org/x/crypto/bcrypt"
)

// The accounts of a public page: the collection, the three operations with the
// scope as a parameter, and the three routes. What a visitor of /f/ meets lives
// in pages_test.go, the tools in mcppageaccounts_test.go.

// pageAccountPassword is distinctive enough to be searched for in everything a
// request leaves behind.
const pageAccountPassword = "pw-7f3a9c-never-shown"

// accountsURL is the route of the accounts of a function.
func accountsURL(idOrName string) string {
	return "/api/faasbox/functions/" + idOrName + "/page-accounts"
}

// superuserHeader is what the editor presents on the management routes.
var superuserHeader = map[string]string{"Authorization": superuserToken}

// accountBody is the JSON body PUT reads.
func accountBody(username, password string) *strings.Reader {
	body, _ := json.Marshal(pageAccountRequest{Username: username, Password: password})
	return strings.NewReader(string(body))
}

// mustSetPageAccount writes an account through the operation, unscoped.
func mustSetPageAccount(t testing.TB, app core.App, idOrName, username, password string) {
	t.Helper()
	if _, _, err := setPageAccount(app, unrestricted, idOrName, username, password); err != nil {
		t.Fatalf("setPageAccount(%q, %q) failed: %v", idOrName, username, err)
	}
}

// pageAccountRecords reads the stored accounts of a function.
func pageAccountRecords(t testing.TB, app core.App, functionId string) []*core.Record {
	t.Helper()
	records, err := functionPageAccounts(app, functionId)
	if err != nil {
		t.Fatalf("failed to read the accounts of %q: %v", functionId, err)
	}
	return records
}

// --- The collection ---

func TestEnsurePageAccountsCollection(t *testing.T) {
	app, _, _ := manageApp(t)

	col, err := app.FindCollectionByNameOrId(faasboxPageAccountsCollection)
	if err != nil {
		t.Fatalf("the collection was not created: %v", err)
	}

	t.Run("replaying it changes nothing", func(t *testing.T) {
		if err := ensurePageAccountsCollection(app); err != nil {
			t.Fatalf("second ensurePageAccountsCollection failed: %v", err)
		}
		again, err := app.FindCollectionByNameOrId(faasboxPageAccountsCollection)
		if err != nil {
			t.Fatal(err)
		}
		if again.Id != col.Id || len(again.Fields) != len(col.Fields) {
			t.Errorf("the collection moved: id %q -> %q, %d -> %d fields", col.Id, again.Id, len(col.Fields), len(again.Fields))
		}
	})

	t.Run("the relation cascades", func(t *testing.T) {
		relation, ok := col.Fields.GetByName("function").(*core.RelationField)
		if !ok {
			t.Fatal("function is not a relation field")
		}
		if !relation.CascadeDelete || !relation.Required || relation.MaxSelect != 1 {
			t.Errorf("function = %+v, want required, single and CascadeDelete", relation)
		}
	})

	t.Run("the hash is hidden", func(t *testing.T) {
		if !col.Fields.GetByName("passwordHash").GetHidden() {
			t.Error("passwordHash is not Hidden")
		}
		if col.Fields.GetByName("username").GetHidden() {
			t.Error("username is Hidden, and the admin would not list it")
		}
	})

	t.Run("it needs the functions collection", func(t *testing.T) {
		bare, err := tests.NewTestApp()
		if err != nil {
			t.Fatal(err)
		}
		defer bare.Cleanup()
		if err := ensurePageAccountsCollection(bare); err == nil {
			t.Error("created without faasbox_functions, want an error")
		}
	})
}

// TestPageAccounts_GoWithTheirFunction covers the cascade: deleting a function
// takes its accounts, and nothing of ours cleans up.
func TestPageAccounts_GoWithTheirFunction(t *testing.T) {
	app, _, fn := manageApp(t)
	mustSetPageAccount(t, app, "echo", "alice", "a")
	mustSetPageAccount(t, app, "echo", "bob", "b")

	if err := app.Delete(fn); err != nil {
		t.Fatalf("failed to delete the function: %v", err)
	}
	if records := pageAccountRecords(t, app, fn.Id); len(records) != 0 {
		t.Errorf("%d accounts survived their function", len(records))
	}
}

// TestPageAccount_StoredSealedAndHashed covers what the database holds: a
// sealed name, and a bcrypt hash that is not the password and is not sealed.
func TestPageAccount_StoredSealedAndHashed(t *testing.T) {
	app, _, fn := manageApp(t)
	setupFieldEncryption(t, app)
	mustSetPageAccount(t, app, "echo", "alice", pageAccountPassword)

	records := pageAccountRecords(t, app, fn.Id)
	if len(records) != 1 {
		t.Fatalf("accounts = %d, want 1", len(records))
	}
	id := records[0].Id

	stored := storedColumn(t, app, faasboxPageAccountsCollection, "username", id)
	if !strings.HasPrefix(stored, cipherPrefix) || strings.Contains(stored, "alice") {
		t.Errorf("stored username = %q, want a ciphertext", stored)
	}
	if got := pageAccountUsername(app, records[0]); got != "alice" {
		t.Errorf("username read back = %q, want %q", got, "alice")
	}

	hash := storedColumn(t, app, faasboxPageAccountsCollection, "passwordHash", id)
	if strings.Contains(hash, pageAccountPassword) || strings.HasPrefix(hash, cipherPrefix) {
		t.Fatalf("stored passwordHash = %q, want a bare bcrypt hash", hash)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != bcrypt.DefaultCost {
		t.Errorf("bcrypt.Cost = %d, %v; want %d", cost, err, bcrypt.DefaultCost)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(pageAccountPassword)); err != nil {
		t.Errorf("the hash does not verify the password: %v", err)
	}
}

// TestPageAccount_HashNeverServed covers the one road a client could read the
// collection by: even a superuser session, for which PocketBase unhides every
// Hidden field, does not get the hash.
func TestPageAccount_HashNeverServed(t *testing.T) {
	app, dir, _ := manageApp(t)
	app.OnRecordEnrich(faasboxPageAccountsCollection).BindFunc(hidePasswordHashHook)
	mustSetPageAccount(t, app, "echo", "alice", pageAccountPassword)

	s := manageScenario(app, dir, tests.ApiScenario{
		Name:               "the collections API lists the account without its hash",
		Method:             http.MethodGet,
		URL:                "/api/collections/" + faasboxPageAccountsCollection + "/records",
		Headers:            superuserHeader,
		ExpectedStatus:     200,
		ExpectedContent:    []string{`"username":"alice"`},
		NotExpectedContent: []string{"passwordHash", "$2a$", pageAccountPassword},
	})
	s.Test(t)
}

// --- The operations ---

// TestPageAccountOperations_RefuseOutOfScope covers the scope as a parameter:
// each operation weighs it itself, with no request in sight.
func TestPageAccountOperations_RefuseOutOfScope(t *testing.T) {
	app, _, fn := manageApp(t)
	other := []string{"someotherfnid00"}

	if _, err := listPageAccounts(app, other, "echo"); !errors.Is(err, errScopeRestricted) {
		t.Errorf("listPageAccounts = %v, want errScopeRestricted", err)
	}
	if _, _, err := setPageAccount(app, other, "echo", "alice", "a"); !errors.Is(err, errScopeRestricted) {
		t.Errorf("setPageAccount = %v, want errScopeRestricted", err)
	}
	if err := deletePageAccount(app, other, "echo", "alice"); !errors.Is(err, errScopeRestricted) {
		t.Errorf("deletePageAccount = %v, want errScopeRestricted", err)
	}
	if records := pageAccountRecords(t, app, fn.Id); len(records) != 0 {
		t.Errorf("a refused write left %d accounts", len(records))
	}

	scoped := []string{fn.Id}
	if _, _, err := setPageAccount(app, scoped, "echo", "alice", "a"); err != nil {
		t.Errorf("setPageAccount within the scope = %v", err)
	}
}

// TestSetPageAccount_ReplacesThePassword covers the second write of a name: the
// same row, a new hash, and only the new password signs in.
func TestSetPageAccount_ReplacesThePassword(t *testing.T) {
	app, _, fn := manageApp(t)

	_, created, err := setPageAccount(app, unrestricted, "echo", "alice", "old")
	if err != nil || !created {
		t.Fatalf("first write: created = %v, err = %v; want a creation", created, err)
	}
	_, created, err = setPageAccount(app, unrestricted, "echo", "alice", "new")
	if err != nil || created {
		t.Fatalf("second write: created = %v, err = %v; want a replacement", created, err)
	}

	if records := pageAccountRecords(t, app, fn.Id); len(records) != 1 {
		t.Fatalf("accounts = %d after a replacement, want 1", len(records))
	}
	if _, err := authenticatePageVisitor(app, fn.Id, "alice", "old", true); !errors.Is(err, errPageAuthRequired) {
		t.Errorf("the old password = %v, want errPageAuthRequired", err)
	}
	if user, err := authenticatePageVisitor(app, fn.Id, "alice", "new", true); err != nil || user != "alice" {
		t.Errorf("the new password = %q, %v; want alice", user, err)
	}
}

// TestCheckUsername covers the rule a name is held to: what RFC 7617 imposes,
// and nothing for comfort. A body decoded from JSON cannot carry invalid UTF-8 —
// the decoder replaces it — so that case is checked here, on the operation.
func TestCheckUsername(t *testing.T) {
	refused := map[string]string{
		"empty":             "",
		"colon":             "ali:ce",
		"control":           "ali\nce",
		"delete":            "ali\x7fce",
		"c1 control":        "ali\u0085ce",
		"not UTF-8":         "ali\xffce",
		"past 255 bytes":    strings.Repeat("é", 128),
		"one byte too many": strings.Repeat("a", maxUsernameBytes+1),
	}
	for label, name := range refused {
		if err := checkUsername(name); !errors.Is(err, errInvalidUsername) {
			t.Errorf("%s (%q) = %v, want errInvalidUsername", label, name, err)
		}
	}

	for _, name := range []string{"Ada Lovelace", "élise", "ada@example.com", "a", strings.Repeat("a", maxUsernameBytes)} {
		if err := checkUsername(name); err != nil {
			t.Errorf("%q refused: %v", name, err)
		}
	}
}

// TestClassifyPageAccountFailure covers the statuses: none is a 401 or a 403,
// which the editor would read as a dead session.
func TestClassifyPageAccountFailure(t *testing.T) {
	cases := map[error]int{
		errInvalidUsername: http.StatusBadRequest,
		errInvalidPassword: http.StatusBadRequest,
		errMissingUsername: http.StatusBadRequest,
		errAccountNotFound: http.StatusNotFound,
	}
	for err, want := range cases {
		refusal := classifyManageFailure(err)
		if refusal == nil || refusal.status != want || refusal.message != err.Error() {
			t.Errorf("classifyManageFailure(%v) = %+v, want %d %q", err, refusal, want, err.Error())
		}
	}
}

// --- The routes ---

func TestPageAccountRoutes(t *testing.T) {
	app, dir, _ := manageApp(t)

	scenarios := []tests.ApiScenario{
		{
			Name:            "PUT a new name creates the account",
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody("bob", "b"),
			Headers:         superuserHeader,
			ExpectedStatus:  201,
			ExpectedContent: []string{`"username":"bob"`, `"created":"`, `"updated":"`},
		},
		{
			Name:            "PUT an existing name replaces its password",
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody("bob", "c"),
			Headers:         superuserHeader,
			ExpectedStatus:  200,
			ExpectedContent: []string{`"username":"bob"`},
		},
		{
			Name:            "a one-character password is accepted",
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody("Ada Lovelace", "x"),
			Headers:         superuserHeader,
			ExpectedStatus:  201,
			ExpectedContent: []string{`"username":"Ada Lovelace"`},
		},
		{
			Name:            "an accent and an @ are accepted",
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody("élise@example.com", pageAccountPassword),
			Headers:         superuserHeader,
			ExpectedStatus:  201,
			ExpectedContent: []string{`"username":"élise@example.com"`},
		},
		{
			Name:           "GET lists the names, sorted, without a password or a hash",
			Method:         http.MethodGet,
			URL:            accountsURL("echo"),
			Headers:        superuserHeader,
			ExpectedStatus: 200,
			ExpectedContent: []string{
				`"count":3`,
				`{"accounts":[{"username":"Ada Lovelace"`,
				`"username":"bob"`, `"username":"élise@example.com"`,
			},
			NotExpectedContent: []string{"password", "$2a$", pageAccountPassword},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				var body struct {
					Accounts []pageAccount `json:"accounts"`
				}
				if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, account := range body.Accounts {
					names = append(names, account.Username)
				}
				if strings.Join(names, ",") != "Ada Lovelace,bob,élise@example.com" {
					t.Errorf("names = %v, want them sorted", names)
				}
			},
		},
		{
			Name:           "DELETE removes the account",
			Method:         http.MethodDelete,
			URL:            accountsURL("echo") + "?username=bob",
			Headers:        superuserHeader,
			ExpectedStatus: 204,
		},
		{
			Name:            "DELETE of an unknown name is a 404",
			Method:          http.MethodDelete,
			URL:             accountsURL("echo") + "?username=bob",
			Headers:         superuserHeader,
			ExpectedStatus:  404,
			ExpectedContent: []string{`{"error":"account not found"}`},
		},
		{
			Name:            "DELETE without a username is a 400",
			Method:          http.MethodDelete,
			URL:             accountsURL("echo"),
			Headers:         superuserHeader,
			ExpectedStatus:  400,
			ExpectedContent: []string{`{"error":"missing username"}`},
		},
		{
			Name:            "an unreadable body is a 400",
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            strings.NewReader(`{"username":`),
			Headers:         superuserHeader,
			ExpectedStatus:  400,
			ExpectedContent: []string{`{"error":"Invalid JSON body"}`},
		},
		{
			Name:            "an unknown function is a 404",
			Method:          http.MethodGet,
			URL:             accountsURL("nope"),
			Headers:         superuserHeader,
			ExpectedStatus:  404,
			ExpectedContent: []string{`{"error":"Function not found"}`},
		},
	}

	for _, name := range []string{"", "ali:ce", "ali\tce", strings.Repeat("a", maxUsernameBytes+1)} {
		scenarios = append(scenarios, tests.ApiScenario{
			Name:            fmt.Sprintf("the name %.12q is refused", name),
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody(name, pageAccountPassword),
			Headers:         superuserHeader,
			ExpectedStatus:  400,
			ExpectedContent: []string{`{"error":"invalid username"}`},
		})
	}
	for _, password := range []string{"", strings.Repeat("p", maxPasswordBytes+1)} {
		scenarios = append(scenarios, tests.ApiScenario{
			Name:            fmt.Sprintf("a password of %d bytes is refused", len(password)),
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody("carol", password),
			Headers:         superuserHeader,
			ExpectedStatus:  400,
			ExpectedContent: []string{`{"error":"invalid password"}`},
		})
	}

	for _, s := range scenarios {
		s := manageScenario(app, dir, s)
		s.Test(t)
	}
}

// TestPageAccountRoutes_KeyRights covers the two dimensions of a key: the
// management flag, then the scope.
func TestPageAccountRoutes_KeyRights(t *testing.T) {
	app, dir, fn := manageApp(t)
	other := saveTestFunction(t, app, dir, "other", "console.log('{}')", "")

	scenarios := []tests.ApiScenario{
		{
			Name:            "a canManage key manages the accounts",
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody("alice", "a"),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"username":"alice"`},
		},
		{
			Name:            "a key without canManage is refused",
			Method:          http.MethodGet,
			URL:             accountsURL("echo"),
			Headers:         map[string]string{"X-API-Key": createTestManageKey(t, app, "invoker", nil, false)},
			ExpectedStatus:  403,
			ExpectedContent: []string{"not authorized to manage functions"},
		},
		{
			Name:            "a key scoped on echo reads the accounts of echo",
			Method:          http.MethodGet,
			URL:             accountsURL("echo"),
			Headers:         manageKeyHeader(t, app, "scoped-read", []string{fn.Id}),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"count":1`},
		},
		{
			Name:            "and is refused on another function",
			Method:          http.MethodPut,
			URL:             accountsURL("other"),
			Body:            accountBody("alice", "a"),
			Headers:         manageKeyHeader(t, app, "scoped-write", []string{fn.Id}),
			ExpectedStatus:  403,
			ExpectedContent: []string{`not authorized for function \"other\"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if records := pageAccountRecords(t, app, other.Id); len(records) != 0 {
					t.Errorf("a refused key wrote %d accounts", len(records))
				}
			},
		},
	}
	for _, s := range scenarios {
		s := manageScenario(app, dir, s)
		s.Test(t)
	}
}

// TestPageAccountRoutes_ThePasswordGoesNowhere sends one distinctive password
// down every road — accepted, refused for its own sake, refused for the name's
// — and looks for it in every answer and in the server log.
func TestPageAccountRoutes_ThePasswordGoesNowhere(t *testing.T) {
	app, dir, _ := manageApp(t)
	enableServerLogs(t, app)

	writes := []struct {
		name, username, password string
		status                   int
	}{
		{"created", "alice", pageAccountPassword, 201},
		{"replaced", "alice", pageAccountPassword, 200},
		{"refused for the name", "ali:ce", pageAccountPassword, 400},
		{"refused for the password", "bob", pageAccountPassword + strings.Repeat("x", maxPasswordBytes), 400},
	}
	for _, w := range writes {
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:               w.name,
			Method:             http.MethodPut,
			URL:                accountsURL("echo"),
			Body:               accountBody(w.username, w.password),
			Headers:            superuserHeader,
			ExpectedStatus:     w.status,
			NotExpectedContent: []string{pageAccountPassword},
		})
		s.Test(t)
	}
	for method, status := range map[string]int{http.MethodGet: 200, http.MethodDelete: 204} {
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:               method + " after the writes",
			Method:             method,
			URL:                accountsURL("echo") + "?username=alice",
			Headers:            superuserHeader,
			ExpectedStatus:     status,
			NotExpectedContent: []string{pageAccountPassword},
		})
		s.Test(t)
	}

	serverLogMessages(t, app) // flushes the batch handler
	logs := []*core.Log{}
	if err := app.LogQuery().All(&logs); err != nil {
		t.Fatal(err)
	}
	for _, entry := range logs {
		data, _ := json.Marshal(entry.Data)
		if strings.Contains(entry.Message+string(data), pageAccountPassword) {
			t.Errorf("the server log carries the password: %s %s", entry.Message, data)
		}
	}
}

// TestPageAccountRoutes_ShowcaseRefusesWrites covers the demo mode: the method
// rule refuses PUT and DELETE before the handler, and reading stays open. No
// code of ours does it — refuseWrites does.
func TestPageAccountRoutes_ShowcaseRefusesWrites(t *testing.T) {
	app := demoApp(t)
	fn := saveTestFunction(t, app, t.TempDir(), "echo", "console.log('{}')", "")
	mustSetPageAccount(t, app, fn.Id, "alice", "a")

	scenarios := []tests.ApiScenario{
		{
			Name:            "PUT is refused",
			Method:          http.MethodPut,
			URL:             accountsURL("echo"),
			Body:            accountBody("bob", "b"),
			Headers:         superuserHeader,
			ExpectedStatus:  403,
			ExpectedContent: []string{refusalBody},
		},
		{
			Name:            "DELETE is refused",
			Method:          http.MethodDelete,
			URL:             accountsURL("echo") + "?username=alice",
			Headers:         superuserHeader,
			ExpectedStatus:  403,
			ExpectedContent: []string{refusalBody},
		},
		{
			Name:            "GET still reads",
			Method:          http.MethodGet,
			URL:             accountsURL("echo"),
			Headers:         superuserHeader,
			ExpectedStatus:  200,
			ExpectedContent: []string{`"count":1`},
		},
	}
	for _, s := range scenarios {
		s := demoScenario(app, demoOn, s)
		s.Test(t)
	}
	if records := pageAccountRecords(t, app, fn.Id); len(records) != 1 {
		t.Errorf("accounts = %d on a showcase, want the 1 seeded", len(records))
	}
}

// TestPageAccountRoutes_DeleteReservedNames covers a name free enough to carry
// what a query string reserves. It travels percent-encoded, as the editor sends
// it, and reaches the operation whole: a raw ";" would make the server drop the
// pair and answer "missing username".
func TestPageAccountRoutes_DeleteReservedNames(t *testing.T) {
	app, dir, fn := manageApp(t)
	names := []string{"a;b", "a&b", "a+b", "a b", "a=b%c"}
	for _, name := range names {
		mustSetPageAccount(t, app, "echo", name, "pw")
	}

	for _, name := range names {
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:           fmt.Sprintf("DELETE %q", name),
			Method:         http.MethodDelete,
			URL:            accountsURL("echo") + "?username=" + url.QueryEscape(name),
			Headers:        superuserHeader,
			ExpectedStatus: 204,
		})
		s.Test(t)
	}
	if records := pageAccountRecords(t, app, fn.Id); len(records) != 0 {
		t.Errorf("%d accounts left, want every reserved name deleted", len(records))
	}
}
