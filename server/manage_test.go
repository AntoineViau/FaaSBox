package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

// manageApp prepares an app with the four collections, the hooks main.go binds
// on them, and one function named "echo" carrying a lockfile and two secrets.
//
// The lockfile and the secrets are there for the same reason: they are what the
// contract must never publish, and what a replacement must never lose by
// accident.
func manageApp(t testing.TB) (*tests.TestApp, string, *core.Record) {
	t.Helper()
	withEncryptionKey(t)

	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Cleanup)

	setupFaaSCollections(t, app)
	bindEnvHook(app)
	bindFunctionNameHook(app)
	bindFunctionSizeHook(app)
	bindFunctionScriptHook(app)
	bindTriggerHook(app)

	functionsDir, functions := setupTestFunctions(t, app, map[string]string{"echo": ""})
	record := functions["echo"]
	record.Set("packageJson", `{"dependencies":{}}`)
	record.Set("bunLock", `{"lockfileVersion":1}`)
	record.Set("plainEnv", map[string]string{"TOKEN": "s3cr3t"})
	if err := app.Save(record); err != nil {
		t.Fatalf("failed to prepare the echo fixture: %v", err)
	}

	return app, functionsDir, record
}

// manageScenario wires a scenario onto an already prepared app.
func manageScenario(app *tests.TestApp, functionsDir string, s tests.ApiScenario) tests.ApiScenario {
	return manageScenarioNamed(app, functionsDir, "", s)
}

// manageScenarioNamed is manageScenario on an instance that carries a name, so
// what the MCP server announces can be pinned over the wire and not only on the
// function that composes it.
func manageScenarioNamed(app *tests.TestApp, functionsDir, instanceName string, s tests.ApiScenario) tests.ApiScenario {
	s.TestAppFactory = func(t testing.TB) *tests.TestApp { return app }
	s.DisableTestAppCleanup = true
	s.BeforeTestFunc = func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
		registerFaaSRoutesFor(app, e, functionsDir, apiKeysOnly, instanceName, "", noPages)
	}
	return s
}

// manageKeyHeader is the header a key with the management flag presents.
func manageKeyHeader(t testing.TB, app core.App, name string, scope []string) map[string]string {
	t.Helper()
	return map[string]string{"X-API-Key": createTestManageKey(t, app, name, scope, true)}
}

// secretsOf reads back the decrypted environment of a function.
func secretsOf(t testing.TB, app core.App, recordId string) map[string]string {
	t.Helper()
	record, err := app.FindRecordById(faasboxFunctionsCollection, recordId)
	if err != nil {
		t.Fatalf("function %q not found: %v", recordId, err)
	}
	env, err := decryptFunctionEnv(record)
	if err != nil {
		t.Fatalf("failed to decrypt the env of %q: %v", recordId, err)
	}
	return env
}

// triggersOf returns the trigger records of a function, keyed by name.
func triggersOf(t testing.TB, app core.App, functionId string) map[string]*core.Record {
	t.Helper()
	records, err := app.FindAllRecords(faasboxTriggersCollection, dbx.HashExp{"function": functionId})
	if err != nil {
		t.Fatalf("failed to read the triggers of %q: %v", functionId, err)
	}
	byName := make(map[string]*core.Record, len(records))
	for _, record := range records {
		byName[record.GetString("name")] = record
	}
	return byName
}

// --- Create ---

func TestCreateFunctionHandler(t *testing.T) {
	t.Run("creates and answers 201 with the contract", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:    "create",
			Method:  http.MethodPost,
			URL:     "/api/faasbox/functions",
			Body:    strings.NewReader(`{"name":"greet","script":"console.log('{}')","packageJson":"{}"}`),
			Headers: manageKeyHeader(t, app, "manager", nil),
			// The contract, and nothing of the mechanics behind it.
			ExpectedStatus: 201,
			ExpectedContent: []string{
				`"name":"greet"`,
				`"packageJson":"{}"`,
				`"depsStatus":""`,
				`"triggers":[]`,
				`"id":"`,
			},
			NotExpectedContent: []string{`"env"`, `"bunLock"`, `"plainEnv"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if _, err := app.FindFirstRecordByData(faasboxFunctionsCollection, "nameHash", blindIndex("greet")); err != nil {
					t.Fatalf("the function was not persisted: %v", err)
				}
			},
		})
		s.Test(t)
	})

	t.Run("creates the triggers carried by the body", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "create with triggers",
			Method: http.MethodPost,
			URL:    "/api/faasbox/functions",
			Body: strings.NewReader(`{"name":"nightly-job","script":"console.log('{}')",
				"triggers":[{"name":"nightly","schedule":"0 3 * * *","payload":{"a":1},"maxQueue":2}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"name":"nightly"`, `"schedule":"0 3 * * *"`, `"maxQueue":2`, `"active":true`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				fn, err := app.FindFirstRecordByData(faasboxFunctionsCollection, "nameHash", blindIndex("nightly-job"))
				if err != nil {
					t.Fatalf("the function was not persisted: %v", err)
				}
				triggers := triggersOf(t, app, fn.Id)
				if len(triggers) != 1 {
					t.Fatalf("got %d triggers, want 1", len(triggers))
				}
				// An omitted "active" means the trigger fires: declaring one is
				// asking for it, and the zero value would answer the opposite.
				if !triggers["nightly"].GetBool("active") {
					t.Error("the trigger was created inactive")
				}
				if got := triggers["nightly"].GetString("function"); got != fn.Id {
					t.Errorf("trigger relation = %q, want the function id %q", got, fn.Id)
				}
			},
		})
		s.Test(t)
	})

	t.Run("conflicts on a name already taken", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "duplicate name",
			Method:          http.MethodPost,
			URL:             "/api/faasbox/functions",
			Body:            strings.NewReader(`{"name":"echo","script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  409,
			ExpectedContent: []string{`already carries this name`},
		})
		s.Test(t)
	})

	t.Run("refuses a name validName rejects", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:           "invalid name",
			Method:         http.MethodPost,
			URL:            "/api/faasbox/functions",
			Body:           strings.NewReader(`{"name":"../escape","script":"console.log('{}')"}`),
			Headers:        manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus: 400,
			// The refusal reaches this route through the hook, so what is checked
			// here is that classifyManageFailure hands the wording back intact.
			ExpectedContent: []string{
				`Invalid function name \"../escape\"`,
				`letters, digits and hyphens only`,
			},
		})
		s.Test(t)
	})

	t.Run("refuses a body that is not JSON", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "invalid JSON",
			Method:          http.MethodPost,
			URL:             "/api/faasbox/functions",
			Body:            strings.NewReader(`not json`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`Invalid JSON body`},
		})
		s.Test(t)
	})

	t.Run("refuses a key whose scope names precise functions", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "restricted scope cannot create",
			Method:          http.MethodPost,
			URL:             "/api/faasbox/functions",
			Body:            strings.NewReader(`{"name":"greet","script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "scoped", []string{fn.Id}),
			ExpectedStatus:  403,
			ExpectedContent: []string{`restricted scope cannot create`},
		})
		s.Test(t)
	})

	t.Run("lets a superuser through without a key", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "superuser create",
			Method:          http.MethodPost,
			URL:             "/api/faasbox/functions",
			Body:            strings.NewReader(`{"name":"greet","script":"console.log('{}')"}`),
			Headers:         map[string]string{"Authorization": superuserToken},
			ExpectedStatus:  201,
			ExpectedContent: []string{`"name":"greet"`},
		})
		s.Test(t)
	})
}

// --- The two guards, on all four routes ---

func TestManageRoutesGuards(t *testing.T) {
	routes := []struct {
		method string
		url    string
		body   string
	}{
		{http.MethodPost, "/api/faasbox/functions", `{"name":"greet"}`},
		{http.MethodGet, "/api/faasbox/functions/echo", ""},
		{http.MethodPut, "/api/faasbox/functions/echo", `{}`},
		{http.MethodDelete, "/api/faasbox/functions/echo", ""},
	}

	for _, route := range routes {
		t.Run(route.method+" without an API key", func(t *testing.T) {
			app, dir, _ := manageApp(t)
			s := manageScenario(app, dir, tests.ApiScenario{
				Name:            "no header",
				Method:          route.method,
				URL:             route.url,
				Body:            strings.NewReader(route.body),
				ExpectedStatus:  401,
				ExpectedContent: []string{`Missing X-API-Key header`},
			})
			s.Test(t)
		})

		t.Run(route.method+" with an invoke-only key", func(t *testing.T) {
			app, dir, _ := manageApp(t)
			s := manageScenario(app, dir, tests.ApiScenario{
				Name:            "no canManage",
				Method:          route.method,
				URL:             route.url,
				Body:            strings.NewReader(route.body),
				Headers:         map[string]string{"X-API-Key": createTestAPIKey(t, app, "invoke-only", nil)},
				ExpectedStatus:  403,
				ExpectedContent: []string{`not authorized to manage functions`},
			})
			s.Test(t)
		})
	}
}

// --- Read ---

func TestGetFunctionHandler(t *testing.T) {
	t.Run("answers 200 with the contract and nothing else", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "read",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/echo",
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"echo"`, `"packageJson":"{\"dependencies\":{}}"`, `"triggers":[]`},
			// The encrypted env and the lockfile are on the record and must not
			// reach the caller: they are mechanics, not contract.
			NotExpectedContent: []string{`"env"`, `"bunLock"`, `lockfileVersion`},
		})
		s.Test(t)
	})

	t.Run("reads by id as well as by name", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "read by id",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/" + fn.Id,
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"echo"`},
		})
		s.Test(t)
	})

	t.Run("answers 404 for a segment designating nothing", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "unknown function",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/nope",
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  404,
			ExpectedContent: []string{`Function not found`},
		})
		s.Test(t)
	})

	t.Run("lets a superuser through without a key", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "superuser read",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/echo",
			Headers:         map[string]string{"Authorization": superuserToken},
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"echo"`},
		})
		s.Test(t)
	})

	t.Run("a scoped key reaches the function it names", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "scoped read allowed",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/echo",
			Headers:         manageKeyHeader(t, app, "scoped", []string{fn.Id}),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"echo"`},
		})
		s.Test(t)
	})

	t.Run("a scoped key is refused elsewhere", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		other := saveTestFunction(t, app, dir, "other-func", defaultTestScript, "")
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "scoped read refused",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/echo",
			Headers:         manageKeyHeader(t, app, "scoped-elsewhere", []string{other.Id}),
			ExpectedStatus:  403,
			ExpectedContent: []string{`API key is not authorized for function`},
		})
		s.Test(t)
	})
}

// --- Replace ---

func TestReplaceFunctionHandler(t *testing.T) {
	t.Run("replaces the script and the package.json", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "replace",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('replaced')","packageJson":"{\"name\":\"x\"}"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`console.log('replaced')`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				record, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id)
				if err != nil {
					t.Fatal(err)
				}
				if got := record.GetString("script"); got != `console.log('replaced')` {
					t.Errorf("script = %q, want the replacement", got)
				}
				if got := record.GetString("packageJson"); got != `{"name":"x"}` {
					t.Errorf("packageJson = %q, want the replacement", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("answers 404 and creates nothing", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "replace unknown",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/nope",
			Body:            strings.NewReader(`{"script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  404,
			ExpectedContent: []string{`Function not found`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if _, err := app.FindFirstRecordByData(faasboxFunctionsCollection, "nameHash", blindIndex("nope")); err == nil {
					t.Error("PUT created a function instead of refusing")
				}
			},
		})
		s.Test(t)
	})

	t.Run("refuses a name that designates another function", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "rename attempt",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"name":"echo-v2","script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`never renames`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if _, err := app.FindFirstRecordByData(faasboxFunctionsCollection, "nameHash", blindIndex("echo")); err != nil {
					t.Error("the function was renamed despite the refusal")
				}
			},
		})
		s.Test(t)
	})

	t.Run("accepts the id as the name in the body", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "round trip by id",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/" + fn.Id,
			Body:            strings.NewReader(`{"name":"` + fn.Id + `","script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"echo"`},
		})
		s.Test(t)
	})

	t.Run("leaves the secrets alone when the body says nothing", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "secrets preserved",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('{}')","packageJson":"{\"dependencies\":{}}"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"echo"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := secretsOf(t, app, fn.Id); got["TOKEN"] != "s3cr3t" {
					t.Errorf("secrets = %v, want TOKEN preserved", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("erases every secret on an empty plainEnv", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:               "secrets erased",
			Method:             http.MethodPut,
			URL:                "/api/faasbox/functions/echo",
			Body:               strings.NewReader(`{"script":"console.log('{}')","plainEnv":{}}`),
			Headers:            manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:     200,
			ExpectedContent:    []string{`"name":"echo"`},
			NotExpectedContent: []string{`plainEnv`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := secretsOf(t, app, fn.Id); len(got) != 0 {
					t.Errorf("secrets = %v, want none left", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("replaces every secret on a non-empty plainEnv", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:               "secrets replaced",
			Method:             http.MethodPut,
			URL:                "/api/faasbox/functions/echo",
			Body:               strings.NewReader(`{"script":"console.log('{}')","plainEnv":{"OTHER":"v"}}`),
			Headers:            manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:     200,
			ExpectedContent:    []string{`"name":"echo"`},
			NotExpectedContent: []string{`plainEnv`, `OTHER`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				got := secretsOf(t, app, fn.Id)
				if len(got) != 1 || got["OTHER"] != "v" {
					t.Errorf("secrets = %v, want only OTHER", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("stores a secret far past the old default cap", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		// 50 KB of plaintext is roughly 67 KB once encrypted and base64-encoded,
		// well past the 5000 runes an undeclared field allowed and well inside
		// maxEnvSize. A single long private key used to be enough to be refused.
		secret := strings.Repeat("k", 50_000)
		body, err := json.Marshal(map[string]any{
			"script":   "console.log('{}')",
			"plainEnv": map[string]string{"BIG_KEY": secret},
		})
		if err != nil {
			t.Fatal(err)
		}
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:               "large secret",
			Method:             http.MethodPut,
			URL:                "/api/faasbox/functions/echo",
			Body:               strings.NewReader(string(body)),
			Headers:            manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:     200,
			ExpectedContent:    []string{`"name":"echo"`},
			NotExpectedContent: []string{`BIG_KEY`, `"env"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := secretsOf(t, app, fn.Id)["BIG_KEY"]; got != secret {
					t.Errorf("the stored secret is %d characters, want %d", len(got), len(secret))
				}
			},
		})
		s.Test(t)
	})

	t.Run("refuses a secret past the cap, and says plainEnv rather than env", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		// Base64 costs a third, so this lands past maxEnvSize once encrypted.
		body, err := json.Marshal(map[string]any{
			"script":   "console.log('{}')",
			"plainEnv": map[string]string{"HUGE": strings.Repeat("k", 90_000)},
		})
		if err != nil {
			t.Fatal(err)
		}
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:           "oversized secret",
			Method:         http.MethodPut,
			URL:            "/api/faasbox/functions/echo",
			Body:           strings.NewReader(string(body)),
			Headers:        manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus: 400,
			// The caller sent plainEnv and never heard of env, which is exactly
			// the column this contract hides.
			ExpectedContent:    []string{`"plainEnv"`},
			NotExpectedContent: []string{`"env"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := secretsOf(t, app, fn.Id); got["TOKEN"] != "s3cr3t" {
					t.Errorf("secrets = %v, want the refusal to have changed nothing", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("refuses a plainEnv that is not an object of strings", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "malformed plainEnv",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('{}')","plainEnv":["A"]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`plainEnv`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := secretsOf(t, app, fn.Id); got["TOKEN"] != "s3cr3t" {
					t.Errorf("secrets = %v, want TOKEN untouched by the refusal", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("a scoped key replaces the function it names, and no other", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		other := saveTestFunction(t, app, dir, "other-func", defaultTestScript, "")
		key := manageKeyHeader(t, app, "scoped", []string{fn.Id})

		allowed := manageScenario(app, dir, tests.ApiScenario{
			Name:            "scoped replace allowed",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('scoped')"}`),
			Headers:         key,
			ExpectedStatus:  200,
			ExpectedContent: []string{`console.log('scoped')`},
		})
		allowed.Test(t)

		refused := manageScenario(app, dir, tests.ApiScenario{
			Name:            "scoped replace refused",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/" + other.Id,
			Body:            strings.NewReader(`{"script":"console.log('nope')"}`),
			Headers:         key,
			ExpectedStatus:  403,
			ExpectedContent: []string{`API key is not authorized for function`},
		})
		refused.Test(t)
	})

	t.Run("accepts a script far past the old default cap", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		// The undeclared-Max default was 5000 runes, short enough to turn away an
		// ordinary function. This is what the raise is for.
		script := "// " + strings.Repeat("x", 200_000)
		body, err := json.Marshal(map[string]string{"script": script})
		if err != nil {
			t.Fatal(err)
		}
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "large script",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(string(body)),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"echo"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				record, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id)
				if err != nil {
					t.Fatal(err)
				}
				if got := len(record.GetString("script")); got != len(script) {
					t.Errorf("stored script is %d characters, want %d", got, len(script))
				}
			},
		})
		s.Test(t)
	})

	t.Run("names the field when the record is refused", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		// Past maxSourceSize the record is refused, and that refusal belongs to
		// the caller's body rather than to the server: it answers 400 and says
		// which field it is about. The column no longer holds the limit — it
		// measures the sealed value — so what refuses is validateFunctionSizeHook,
		// and it says so in words rather than in a field map.
		oversized, err := json.Marshal(map[string]string{"script": strings.Repeat("x", maxSourceSize+1)})
		if err != nil {
			t.Fatal(err)
		}
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "oversized script",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(string(oversized)),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`script`, `limited to`},
		})
		s.Test(t)
	})

	t.Run("leaves bunLock alone", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:               "lockfile preserved",
			Method:             http.MethodPut,
			URL:                "/api/faasbox/functions/echo",
			Body:               strings.NewReader(`{"script":"console.log('{}')","packageJson":"{\"dependencies\":{}}"}`),
			Headers:            manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:     200,
			ExpectedContent:    []string{`"name":"echo"`},
			NotExpectedContent: []string{`bunLock`, `lockfileVersion`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				record, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id)
				if err != nil {
					t.Fatal(err)
				}
				if got := record.GetString("bunLock"); got != `{"lockfileVersion":1}` {
					t.Errorf("bunLock = %q, want it untouched", got)
				}
			},
		})
		s.Test(t)
	})
}

// --- Replace: the triggers ---

func TestReplaceFunctionHandler_Crons(t *testing.T) {
	t.Run("an absent triggers key leaves the triggers in place", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		createTestTrigger(t, app, "nightly", "0 3 * * *", fn.Id, true)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "triggers preserved",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"nightly"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := triggersOf(t, app, fn.Id); len(got) != 1 {
					t.Errorf("got %d triggers, want the existing one preserved", len(got))
				}
			},
		})
		s.Test(t)
	})

	t.Run("an empty list removes every trigger", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		createTestTrigger(t, app, "nightly", "0 3 * * *", fn.Id, true)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "triggers cleared",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('{}')","triggers":[]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"triggers":[]`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := triggersOf(t, app, fn.Id); len(got) != 0 {
					t.Errorf("got %d triggers, want none left", len(got))
				}
			},
		})
		s.Test(t)
	})

	t.Run("a non-empty list replaces the whole set", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		createTestTrigger(t, app, "nightly", "0 3 * * *", fn.Id, true)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "triggers replaced",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			Body: strings.NewReader(`{"script":"console.log('{}')",
				"triggers":[{"name":"hourly","schedule":"0 * * * *","active":false,"maxQueue":3}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"hourly"`, `"active":false`, `"maxQueue":3`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				triggers := triggersOf(t, app, fn.Id)
				if len(triggers) != 1 || triggers["hourly"] == nil {
					t.Fatalf("triggers = %v, want only hourly", triggers)
				}
				if triggers["hourly"].GetBool("active") {
					t.Error("active:false was not honoured")
				}
			},
		})
		s.Test(t)
	})

	t.Run("a startup trigger travels both ways", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "kind and delay written and rendered",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			Body: strings.NewReader(`{"script":"console.log('{}')",
				"triggers":[{"name":"boot","kind":"startup","startupDelayMinutes":5}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"kind":"startup"`, `"startupDelayMinutes":5`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				triggers := triggersOf(t, app, fn.Id)
				if triggers["boot"] == nil {
					t.Fatalf("triggers = %v, want boot", triggers)
				}
				if got := triggers["boot"].GetString("kind"); got != "startup" {
					t.Errorf("stored kind = %q, want \"startup\"", got)
				}
				if got := int(triggers["boot"].GetFloat("startupDelayMinutes")); got != 5 {
					t.Errorf("stored startupDelayMinutes = %d, want 5", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("an absent kind writes an empty column and reads back as cron", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "no default is posed on the way in",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			Body: strings.NewReader(`{"script":"console.log('{}')",
				"triggers":[{"name":"nightly","schedule":"0 3 * * *"}]}`),
			Headers:        manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus: 200,
			// The response is normalised, because it is read through the accessor.
			ExpectedContent: []string{`"kind":"cron"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				triggers := triggersOf(t, app, fn.Id)
				if triggers["nightly"] == nil {
					t.Fatalf("triggers = %v, want nightly", triggers)
				}
				// The column itself stays empty: normalising here as well would
				// be a second place for the same default to drift.
				if got := triggers["nightly"].GetString("kind"); got != "" {
					t.Errorf("stored kind = %q, want the column left empty", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("a timezone travels both ways, and an absent one reads back as UTC", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "written as received, rendered normalised",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			Body: strings.NewReader(`{"script":"console.log('{}')",
				"triggers":[{"name":"kolkata","schedule":"0 3 * * *","timezone":"Asia/Kolkata"},
				            {"name":"implicit","schedule":"0 4 * * *"}]}`),
			Headers:        manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus: 200,
			// The response always carries a filled zone, exactly like kind.
			ExpectedContent: []string{`"timezone":"Asia/Kolkata"`, `"timezone":"UTC"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				triggers := triggersOf(t, app, fn.Id)
				if triggers["kolkata"] == nil || triggers["implicit"] == nil {
					t.Fatalf("triggers = %v, want kolkata and implicit", triggers)
				}
				if got := triggers["kolkata"].GetString("timezone"); got != "Asia/Kolkata" {
					t.Errorf("stored timezone = %q, want \"Asia/Kolkata\"", got)
				}
				// The column itself stays empty: normalising here as well would
				// be a second place for the same default to drift.
				if got := triggers["implicit"].GetString("timezone"); got != "" {
					t.Errorf("stored timezone = %q, want the column left empty", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("a refused timezone answers a message and no fields object", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		// The shape is what is under test, not merely the status: docs/09-api-
		// reference.md publishes this exact body. A rule that depends on the
		// value rather than on a single field has no field to blame, so it
		// answers like the kind rules — a message naming the trigger, and no
		// "fields" object a client could read instead.
		app.OnRecordCreate(faasboxTriggersCollection).BindFunc(validateTriggerHook)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "unknown zone",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			Body: strings.NewReader(`{"script":"console.log('{}')",
				"triggers":[{"name":"nightly","schedule":"0 3 * * *","timezone":"Europe/Nulle-Part"}]}`),
			Headers:        manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus: 400,
			ExpectedContent: []string{
				`Trigger \"nightly\" was refused`, // the trigger is named
				`Unknown timezone`,
				`Europe/Nulle-Part`, // and so is the value
			},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				body, err := io.ReadAll(res.Body)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(body), `"fields"`) {
					t.Errorf("the response carries a fields object: %s", body)
				}
				if len(triggersOf(t, app, fn.Id)) != 0 {
					t.Error("the refused write left a trigger behind")
				}
			},
		})
		s.Test(t)
	})

	t.Run("a timezone naming the host clock is refused the same way", func(t *testing.T) {
		// The three names time.LoadLocation resolves to a clock rather than a
		// place. "Local" it accepts outright; the other two it finds in the
		// host's zoneinfo directory when the tzdata package puts them there.
		// Either way the record must not be written — cf. hostClockNames.
		for _, name := range []string{"Local", "localtime", "posixrules"} {
			app, dir, _ := manageApp(t)
			app.OnRecordCreate(faasboxTriggersCollection).BindFunc(validateTriggerHook)
			s := manageScenario(app, dir, tests.ApiScenario{
				Name:   "host clock name " + name,
				Method: http.MethodPut,
				URL:    "/api/faasbox/functions/echo",
				Body: strings.NewReader(`{"script":"console.log('{}')",
					"triggers":[{"name":"nightly","schedule":"0 3 * * *","timezone":"` + name + `"}]}`),
				Headers:         manageKeyHeader(t, app, "manager", nil),
				ExpectedStatus:  400,
				ExpectedContent: []string{`Unknown timezone`, name},
			})
			s.Test(t)
		}
	})

	t.Run("a refused schedule rolls the whole write back", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		// The validation hook main.go binds is what refuses the expression; the
		// transaction is what keeps the refusal from being destructive — and it
		// has to cover the function record too, not only the triggers.
		app.OnRecordCreate(faasboxTriggersCollection).BindFunc(validateTriggerHook)
		createTestTrigger(t, app, "nightly", "0 3 * * *", fn.Id, true)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "invalid schedule rolls back",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			Body: strings.NewReader(`{"script":"console.log('replaced')","plainEnv":{},
				"triggers":[{"name":"broken","schedule":"not a cron"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`Invalid cron expression`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				triggers := triggersOf(t, app, fn.Id)
				if len(triggers) != 1 || triggers["nightly"] == nil {
					t.Fatalf("triggers = %v, want the existing one still there", triggers)
				}
				record, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id)
				if err != nil {
					t.Fatal(err)
				}
				if got := record.GetString("script"); got != defaultTestScript {
					t.Errorf("script = %q, want the refusal to have rolled it back", got)
				}
				// The destructive half: "plainEnv": {} erases every secret, and it
				// must not survive a request the caller was told had failed.
				if got := secretsOf(t, app, fn.Id); got["TOKEN"] != "s3cr3t" {
					t.Errorf("secrets = %v, want TOKEN rolled back with the rest", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("a refused schedule creates no function at all", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		app.OnRecordCreate(faasboxTriggersCollection).BindFunc(validateTriggerHook)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "create rolls back",
			Method: http.MethodPost,
			URL:    "/api/faasbox/functions",
			Body: strings.NewReader(`{"name":"greet","script":"console.log('{}')",
				"triggers":[{"name":"broken","schedule":"not a cron"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`Invalid cron expression`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				// Left behind, the function would turn the corrected retry into a
				// 409 — the caller reads 400 and cannot recover.
				if _, err := app.FindFirstRecordByData(faasboxFunctionsCollection, "nameHash", blindIndex("greet")); err == nil {
					t.Error("the refused create left a function behind")
				}
			},
		})
		s.Test(t)
	})

	t.Run("a rolled back create fires no after-success hook", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		app.OnRecordCreate(faasboxTriggersCollection).BindFunc(validateTriggerHook)

		// syncRecordToDisk and scheduleDepsInstall both hang off this hook. If it
		// fired for a record the transaction rolled back, a refused POST would
		// leave a directory on disk and schedule an install for a function that
		// does not exist. PocketBase defers the hook to the end of the
		// transaction and triggers the *Error* variant when it failed — this
		// pins the consequence rather than the mechanism.
		fired := false
		app.OnRecordAfterCreateSuccess(faasboxFunctionsCollection).BindFunc(func(e *core.RecordEvent) error {
			fired = true
			return e.Next()
		})

		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "no after-success on rollback",
			Method: http.MethodPost,
			URL:    "/api/faasbox/functions",
			Body: strings.NewReader(`{"name":"greet","script":"console.log('{}')",
				"triggers":[{"name":"broken","schedule":"not a cron"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`Invalid cron expression`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if fired {
					t.Error("the after-success hook ran for a record the transaction rolled back")
				}
			},
		})
		s.Test(t)
	})

	t.Run("names the trigger when one of its fields is refused", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		// No schedule at all: validateTriggerHook refuses it, the field being
		// no longer Required — a startup trigger legitimately carries none. The
		// refusal is an ApiError, so the answer carries a message and no
		// "fields" object; it still names the trigger it is about.
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "trigger missing its schedule",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('{}')","triggers":[{"name":"no-schedule"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`Trigger \"no-schedule\" was refused`, `needs a schedule`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if got := triggersOf(t, app, fn.Id); len(got) != 0 {
					t.Errorf("triggers = %v, want none written", got)
				}
				record, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id)
				if err != nil {
					t.Fatal(err)
				}
				if got := record.GetString("script"); got != defaultTestScript {
					t.Errorf("script = %q, want the refusal to have rolled it back", got)
				}
			},
		})
		s.Test(t)
	})

	t.Run("falls back to the position when the name is what is missing", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		// `Trigger ""` names nothing, and a body may carry several triggers.
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "trigger missing its name",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			Body: strings.NewReader(`{"script":"console.log('{}')","triggers":[
				{"name":"first","schedule":"0 3 * * *"},
				{"schedule":"0 4 * * *"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`Trigger #2 was refused`, `name`},
		})
		s.Test(t)
	})
}

// --- Delete ---

func TestDeleteFunctionHandler(t *testing.T) {
	t.Run("deletes and answers 204, triggers included", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		createTestTrigger(t, app, "nightly", "0 3 * * *", fn.Id, true)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:           "delete",
			Method:         http.MethodDelete,
			URL:            "/api/faasbox/functions/echo",
			Headers:        manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus: 204,
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if _, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id); err == nil {
					t.Error("the function record survived the delete")
				}
				// No cleanup code of ours: the relation carries CascadeDelete.
				if got := triggersOf(t, app, fn.Id); len(got) != 0 {
					t.Errorf("got %d triggers, want them gone with the function", len(got))
				}
			},
		})
		s.Test(t)
	})

	t.Run("a scoped key deletes the function it names", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:           "scoped delete allowed",
			Method:         http.MethodDelete,
			URL:            "/api/faasbox/functions/echo",
			Headers:        manageKeyHeader(t, app, "scoped", []string{fn.Id}),
			ExpectedStatus: 204,
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if _, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id); err == nil {
					t.Error("the function record survived the delete")
				}
			},
		})
		s.Test(t)
	})

	t.Run("answers 404 for a segment designating nothing", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "delete unknown",
			Method:          http.MethodDelete,
			URL:             "/api/faasbox/functions/nope",
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  404,
			ExpectedContent: []string{`Function not found`},
		})
		s.Test(t)
	})

	t.Run("a scoped key deletes what it names and nothing else", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		other := saveTestFunction(t, app, dir, "other-func", defaultTestScript, "")
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "scoped delete refused",
			Method:          http.MethodDelete,
			URL:             "/api/faasbox/functions/other-func",
			Headers:         manageKeyHeader(t, app, "scoped", []string{fn.Id}),
			ExpectedStatus:  403,
			ExpectedContent: []string{`API key is not authorized for function`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if _, err := app.FindRecordById(faasboxFunctionsCollection, other.Id); err != nil {
					t.Error("the refused delete went through anyway")
				}
			},
		})
		s.Test(t)
	})

	t.Run("lets a superuser through without a key", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:           "superuser delete",
			Method:         http.MethodDelete,
			URL:            "/api/faasbox/functions/echo",
			Headers:        map[string]string{"Authorization": superuserToken},
			ExpectedStatus: 204,
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if _, err := app.FindRecordById(faasboxFunctionsCollection, fn.Id); err == nil {
					t.Error("the function record survived the delete")
				}
			},
		})
		s.Test(t)
	})
}

// --- The key flag itself ---

func TestCreateKeyHandler_CanManage(t *testing.T) {
	scenarios := []tests.ApiScenario{
		{
			Name:    "flag written when the body carries it",
			Method:  http.MethodPost,
			URL:     "/api/faasbox/keys",
			Body:    strings.NewReader(`{"name":"managing","canManage":true}`),
			Headers: map[string]string{"Authorization": superuserToken},
			BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
				setupFaaSCollections(t, app)
				registerFaaSRoutes(app, e, t.TempDir())
			},
			ExpectedStatus:  200,
			ExpectedContent: []string{`"key":"fbx_`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				record, err := app.FindFirstRecordByData(faasboxAPIKeysCollection, "name", "managing")
				if err != nil {
					t.Fatalf("key record not found: %v", err)
				}
				if !record.GetBool("canManage") {
					t.Error("canManage was not persisted")
				}
			},
		},
		{
			Name:    "absent flag means invoke-only",
			Method:  http.MethodPost,
			URL:     "/api/faasbox/keys",
			Body:    strings.NewReader(`{"name":"plain"}`),
			Headers: map[string]string{"Authorization": superuserToken},
			BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
				setupFaaSCollections(t, app)
				registerFaaSRoutes(app, e, t.TempDir())
			},
			ExpectedStatus:  200,
			ExpectedContent: []string{`"name":"plain"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				record, err := app.FindFirstRecordByData(faasboxAPIKeysCollection, "name", "plain")
				if err != nil {
					t.Fatalf("key record not found: %v", err)
				}
				if record.GetBool("canManage") {
					t.Error("an absent canManage produced a management key")
				}
			},
		},
	}

	for _, s := range scenarios {
		s.Test(t)
	}
}

func TestEnsureAPIKeysCollection_CanManageField(t *testing.T) {
	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	if err := ensureAPIKeysCollection(app); err != nil {
		t.Fatal(err)
	}
	col, err := app.FindCollectionByNameOrId(faasboxAPIKeysCollection)
	if err != nil {
		t.Fatal(err)
	}
	if col.Fields.GetByName("canManage") == nil {
		t.Error("the canManage field is missing from a freshly created collection")
	}
}

// TestManageScriptDisabled covers the switch on the management contract: a site
// is declared by it, and an empty enabled script is refused on every write.
func TestManageScriptDisabled(t *testing.T) {
	t.Run("a function created without the switch runs its script", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "create without scriptDisabled",
			Method:          http.MethodPost,
			URL:             "/api/faasbox/functions",
			Body:            strings.NewReader(`{"name":"greet","script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"scriptDisabled":false`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				// What the save hook does on a running server.
				record := functionByName(t, app, "greet")
				if err := syncRecordToDisk(app, record, dir); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(dir, record.Id, "index.ts")); err != nil {
					t.Errorf("index.ts not written for an enabled script: %v", err)
				}
			},
		})
		s.Test(t)
	})

	for label, script := range map[string]string{"empty": "", "blank": "\\n  \\t\\n"} {
		t.Run("an "+label+" enabled script is refused, naming the switch", func(t *testing.T) {
			app, dir, _ := manageApp(t)
			s := manageScenario(app, dir, tests.ApiScenario{
				Name:            "create with an " + label + " script",
				Method:          http.MethodPost,
				URL:             "/api/faasbox/functions",
				Body:            strings.NewReader(`{"name":"site","script":"` + script + `"}`),
				Headers:         manageKeyHeader(t, app, "manager", nil),
				ExpectedStatus:  400,
				ExpectedContent: []string{`The script is empty`, `scriptDisabled`},
				AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
					if _, err := app.FindFirstRecordByData(faasboxFunctionsCollection, "nameHash", blindIndex("site")); err == nil {
						t.Error("the function was written despite the refusal")
					}
				},
			})
			s.Test(t)
		})
	}

	t.Run("a site needs no script, and reads back as one", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		key := manageKeyHeader(t, app, "manager", nil)
		create := manageScenario(app, dir, tests.ApiScenario{
			Name:            "create a site",
			Method:          http.MethodPost,
			URL:             "/api/faasbox/functions",
			Body:            strings.NewReader(`{"name":"site","script":"","scriptDisabled":true}`),
			Headers:         key,
			ExpectedStatus:  201,
			ExpectedContent: []string{`"scriptDisabled":true`},
		})
		create.Test(t)

		read := manageScenario(app, dir, tests.ApiScenario{
			Name:            "read the site",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/site",
			Headers:         key,
			ExpectedStatus:  200,
			ExpectedContent: []string{`"scriptDisabled":true`},
		})
		read.Test(t)
	})

	// A replacement is whole: the switch left out is the switch off, and the
	// empty script of the site is then refused rather than written as a broken
	// function.
	t.Run("a PUT that leaves out the switch enables the script", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		saveTestSite(t, app, dir, "site")
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "replace a site without the switch",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/site",
			Body:            strings.NewReader(`{"script":""}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{`scriptDisabled`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				if !functionByName(t, app, "site").GetBool("scriptDisabled") {
					t.Error("the refused replacement enabled the script anyway")
				}
			},
		})
		s.Test(t)
	})
}

// TestManageContractShape pins the exact set of keys the contract publishes.
// A field added to the record must not appear here by accident: the whole point
// of the contract is that the schema can move without breaking a caller.
func TestManageContractShape(t *testing.T) {
	app, dir, _ := manageApp(t)
	s := manageScenario(app, dir, tests.ApiScenario{
		Name:               "contract keys",
		Method:             http.MethodGet,
		URL:                "/api/faasbox/functions/echo",
		Headers:            manageKeyHeader(t, app, "manager", nil),
		ExpectedStatus:     200,
		NotExpectedContent: []string{`"env"`, `"bunLock"`},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
			var body map[string]json.RawMessage
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatalf("failed to decode the response: %v", err)
			}
			want := []string{"id", "name", "script", "scriptDisabled", "packageJson", "sampleBody", "sampleHeaders", "depsStatus", "depsError", "triggers"}
			if len(body) != len(want) {
				t.Errorf("the contract carries %d keys (%v), want %d", len(body), body, len(want))
			}
			for _, key := range want {
				if _, ok := body[key]; !ok {
					t.Errorf("the contract is missing %q", key)
				}
			}
		},
	})
	s.Test(t)
}

// contractOf decodes a management response into the contract it publishes.
func contractOf(t testing.TB, res *http.Response) functionContract {
	t.Helper()
	var contract functionContract
	if err := json.NewDecoder(res.Body).Decode(&contract); err != nil {
		t.Fatalf("failed to decode the response: %v", err)
	}
	return contract
}

// functionByName finds a stored function through its fingerprint, the column
// holding a ciphertext no search on the name would ever match.
func functionByName(t testing.TB, app core.App, name string) *core.Record {
	t.Helper()
	record, err := app.FindFirstRecordByData(faasboxFunctionsCollection, "nameHash", blindIndex(name))
	if err != nil {
		t.Fatalf("the function %q was not persisted: %v", name, err)
	}
	return record
}

// TestManageFunctionSample covers the sample call on the management contract.
//
// The sample used to be an object of the editor, which left an instance seeded
// through this API showing an empty Runner panel — precisely where the call the
// function expects is what a reader needs to see.
func TestManageFunctionSample(t *testing.T) {
	t.Run("writes both fields and reads them back in order", func(t *testing.T) {
		app, dir, _ := manageApp(t)

		create := manageScenario(app, dir, tests.ApiScenario{
			Name:   "create with a sample",
			Method: http.MethodPost,
			URL:    "/api/faasbox/functions",
			Body: strings.NewReader(`{"name":"signed","script":"console.log('{}')",
				"sampleBody":"{\"n\":1}",
				"sampleHeaders":[{"name":"Stripe-Signature","value":"t=1,v1=abc"},{"name":"Content-Type","value":"application/json"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"name":"signed"`, `"Stripe-Signature"`},
		})
		create.Test(t)

		read := manageScenario(app, dir, tests.ApiScenario{
			Name:            "read the sample back",
			Method:          http.MethodGet,
			URL:             "/api/faasbox/functions/signed",
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"sampleBody"`, `"sampleHeaders"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				contract := contractOf(t, res)
				if contract.SampleBody != `{"n":1}` {
					t.Errorf("sampleBody = %q, want the one just written", contract.SampleBody)
				}
				// The order is the author's, and it is the only thing that says
				// which header the function is meant to read first.
				want := []sampleHeader{
					{Name: "Stripe-Signature", Value: "t=1,v1=abc"},
					{Name: "Content-Type", Value: "application/json"},
				}
				if len(contract.SampleHeaders) != len(want) {
					t.Fatalf("sampleHeaders = %+v, want %d rows", contract.SampleHeaders, len(want))
				}
				for i, row := range want {
					if contract.SampleHeaders[i] != row {
						t.Errorf("sampleHeaders[%d] = %+v, want %+v", i, contract.SampleHeaders[i], row)
					}
				}
			},
		})
		read.Test(t)
	})

	t.Run("a replacement that does not carry the sample clears it", func(t *testing.T) {
		app, dir, fn := manageApp(t)
		fn.Set("sampleBody", `{"n":1}`)
		fn.Set("sampleHeaders", `[{"name":"X-Token","value":"abc"}]`)
		if err := app.Save(fn); err != nil {
			t.Fatalf("failed to prepare the sample: %v", err)
		}

		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "replace without the sample",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('{}')"}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"sampleBody":""`, `"sampleHeaders":[]`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				contract := contractOf(t, res)
				if contract.SampleBody != "" || len(contract.SampleHeaders) != 0 {
					t.Errorf("the sample survived a replacement that did not carry it: %+v", contract)
				}
			},
		})
		s.Test(t)
	})

	t.Run("a function without a sample answers an empty body and an empty list", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:           "no sample",
			Method:         http.MethodGet,
			URL:            "/api/faasbox/functions/echo",
			Headers:        manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus: 200,
			// A list, never null: an agent reads one shape rather than two.
			ExpectedContent: []string{`"sampleBody":""`, `"sampleHeaders":[]`},
		})
		s.Test(t)
	})

	t.Run("the stored string is the one the editor writes", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "html-escapable values",
			Method: http.MethodPost,
			URL:    "/api/faasbox/functions",
			Body: strings.NewReader(`{"name":"escaped","script":"console.log('{}')",
				"sampleHeaders":[{"name":"X-Sig","value":"a&b<c>d"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"name":"escaped"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				// What serializeHeaders (ui/src/app/editor/request-headers.ts)
				// writes for the same row. encoding/json with its HTML escaping
				// left on would store the three characters as unicode escapes,
				// and the same list would then have two stored forms.
				const want = `[{"name":"X-Sig","value":"a&b<c>d"}]`
				got := functionSampleHeaders(app, functionByName(t, app, "escaped"))
				if got != want {
					t.Errorf("stored sampleHeaders = %q, want %q", got, want)
				}
			},
		})
		s.Test(t)
	})

	t.Run("refuses a sample over the cap", func(t *testing.T) {
		oversized := []struct {
			label string
			field string
			body  string
		}{
			{"body", "sampleBody", `{"sampleBody":"` + strings.Repeat("x", maxSampleSize+1) + `"}`},
			{"headers", "sampleHeaders", `{"sampleHeaders":[{"name":"X-Big","value":"` + strings.Repeat("x", maxSampleSize) + `"}]}`},
		}
		for _, tc := range oversized {
			t.Run(tc.label, func(t *testing.T) {
				app, dir, _ := manageApp(t)
				s := manageScenario(app, dir, tests.ApiScenario{
					Name:            "oversized " + tc.field,
					Method:          http.MethodPut,
					URL:             "/api/faasbox/functions/echo",
					Body:            strings.NewReader(tc.body),
					Headers:         manageKeyHeader(t, app, "manager", nil),
					ExpectedStatus:  400,
					ExpectedContent: []string{tc.field, "limited to"},
				})
				s.Test(t)
			})
		}
	})

	t.Run("stores what only the editor warns about", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:   "denied name and empty name",
			Method: http.MethodPut,
			URL:    "/api/faasbox/functions/echo",
			// A denied header shows a call that will not arrive as written, and
			// saying so is the editor's job — the server drops it from the
			// envelope whatever the sample says. An empty row is what the editor
			// itself stores for a line someone added and has not filled.
			Body: strings.NewReader(`{"script":"console.log('{}')",
				"sampleHeaders":[{"name":"Authorization","value":"Bearer x"},{"name":"","value":""}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"Authorization"`},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				contract := contractOf(t, res)
				if len(contract.SampleHeaders) != 2 {
					t.Fatalf("sampleHeaders = %+v, want both rows stored", contract.SampleHeaders)
				}
				if contract.SampleHeaders[0].Name != "Authorization" {
					t.Errorf("the denied header was not stored: %+v", contract.SampleHeaders)
				}
			},
		})
		s.Test(t)
	})

	t.Run("refuses a header entry that is not two strings", func(t *testing.T) {
		app, dir, _ := manageApp(t)
		s := manageScenario(app, dir, tests.ApiScenario{
			Name:            "numeric header name",
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/echo",
			Body:            strings.NewReader(`{"script":"console.log('{}')","sampleHeaders":[{"name":5,"value":"x"}]}`),
			Headers:         manageKeyHeader(t, app, "manager", nil),
			ExpectedStatus:  400,
			ExpectedContent: []string{"Invalid JSON body"},
		})
		s.Test(t)
	})
}
