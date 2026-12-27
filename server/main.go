package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/hook"
)

func main() {
	initEncryptionKey()

	// Read before the application is built, like the encryption key: this one
	// decides whether every write route of the instance is reachable at all,
	// and a value nobody can parse must not fall back to a mode.
	demo, demoErr := demoSettingsFromEnv()
	if demoErr != nil {
		log.Fatalf("faasbox: %v", demoErr)
	}

	// Same policy for the flag that imposes the superuser again: read wrong, it
	// would either reopen a password nobody meant to reopen or miss the recovery
	// it was set for.
	superusers, superusersErr := superuserSettingsFromEnv()
	if superusersErr != nil {
		log.Fatalf("faasbox: %v", superusersErr)
	}

	// What this instance is called, read once here and handed to its two
	// consumers below: the route the editor reads before its first render, and
	// the MCP server, which announces the name to every agent that connects.
	// A value outside the character set leaves it empty and says so in the log
	// — a label is not worth refusing to start over.
	instanceName := instanceNameFromEnv()

	// What the operator of this instance wants an agent to know, read once here
	// too and handed to the two texts an agent reads: the instructions of the
	// MCP server and the guide at /llms.txt. A refused value leaves it empty and
	// says so in the log, without printing it.
	operatorNote := operatorNoteFromEnv()

	app := pocketbase.New()

	var functionsDir string
	app.RootCmd.PersistentFlags().StringVar(
		&functionsDir,
		"functionsDir",
		defaultFunctionsDir(),
		"the directory containing the TypeScript function folders",
	)

	// Derive pb_public path from DataDir (sibling of pb_data inside data/)
	publicDir := func() string {
		return filepath.Join(filepath.Dir(app.DataDir()), "pb_public")
	}

	// Context cancelled on server shutdown — stops in-flight cron functions and
	// background dependency installs instead of leaving them orphaned.
	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())

	app.OnTerminate().Bind(&hook.Handler[*core.TerminateEvent]{
		Id: "faasboxCancelLifecycleCtx",
		Func: func(e *core.TerminateEvent) error {
			lifecycleCancel()
			return e.Next()
		},
	})

	app.OnServe().Bind(&hook.Handler[*core.ServeEvent]{
		Func: func(e *core.ServeEvent) error {
			// A showcase refuses every write, and the refusal is posed here —
			// on the root router, ahead of any route registration. That is not
			// negotiable: the editor writes *through* /api/collections/..., so
			// a refusal that did not cover PocketBase's own routes and the
			// admin at /_/ would refuse nothing at all.
			if demo.Enabled {
				e.Router.BindFunc(refuseWrites)
			}

			// Ensure collections exist. Functions first: the triggers, the logs
			// and the page accounts carry a relation to it, and a relation field
			// needs the id of the collection it points at.
			if err := ensureFunctionsCollection(e.App); err != nil {
				return fmt.Errorf("failed to create %s collection: %w", faasboxFunctionsCollection, err)
			}
			if err := ensureAPIKeysCollection(e.App); err != nil {
				return fmt.Errorf("failed to create %s collection: %w", faasboxAPIKeysCollection, err)
			}
			if err := ensureTriggersCollection(e.App); err != nil {
				return fmt.Errorf("failed to create %s collection: %w", faasboxTriggersCollection, err)
			}
			if err := ensureLogsCollection(e.App); err != nil {
				return fmt.Errorf("failed to create %s collection: %w", faasboxLogsCollection, err)
			}
			if err := ensurePageAccountsCollection(e.App); err != nil {
				return fmt.Errorf("failed to create %s collection: %w", faasboxPageAccountsCollection, err)
			}

			// Arm PocketBase's own rate limiter, off by default. Same reason
			// the collections are created here: a setting that lives in the
			// database has to be posed by code, or a fresh one comes up
			// without it. A server that starts announcing a limiter it failed
			// to arm is worse than one with none.
			if err := ensureRateLimits(e.App); err != nil {
				return fmt.Errorf("failed to enable the rate limiter: %w", err)
			}

			// A showcase keeps no server log: it would publish the IP and the
			// user agent of every visitor to whoever signs in. After
			// ensureRateLimits and not before — that one saves the settings
			// object this mutates in memory, and would persist the switch.
			// Nothing below may save the settings either.
			if demo.Enabled {
				muteServerLog(e.App)
			}

			// Seed the superuser from the environment, or impose it again
			// under SUPERUSER_RESET. In a showcase too: it needs its account.
			// Synchronous and before e.Next(), so it runs ahead of
			// PocketBase's installer, which only looks for an account once
			// this chain is done. A failure is printed, not fatal.
			ensureSuperuser(e.App, superusers)

			// Restore functions from DB to disk (recreate files after container
			// restart). It runs in a showcase too: it writes to disk and not to
			// the database, and it is what fills the folder the Files tab shows.
			syncDiskFromDB(e.App, functionsDir)

			// The middleware above closes the caller; it says nothing about what
			// the server starts for its own account, and a showcase starts none
			// of it. Each of the five writes to the database on its own, for
			// something no visitor asked for: an install stamps its state, a
			// scheduler would execute code and log the run, the missed-run report
			// files `missed` entries for a scheduler that is not running, a startup
			// trigger would execute code at boot and log that too, and the hourly
			// prune would delete the very history the showcase displays.
			if !demo.Enabled {
				// Reinstall the dependencies the disk lost, from the files just restored.
				// Detached: OnServe runs before the server listens, so anything synchronous
				// here delays the first response — and bun takes its time.
				go installMissingDeps(lifecycleCtx, e.App, functionsDir)

				// Register the schedules of the existing cron triggers
				syncAllCronJobs(e.App, functionsDir, lifecycleCtx)

				// Report the triggers that were due while the server was down
				reportMissedCronRuns(e.App, time.Now())

				// Arm what has to fire because the server just came up. It reads
				// the same records, and comes last so the sequence reads in order:
				// register the schedules, report what was missed, arm what starts
				// now. Every wait and every run inside is detached.
				scheduleStartupRuns(lifecycleCtx, e.App, functionsDir)

				// Internal hourly cron: prunes the logs, and behind them the OAuth
				// registrations and grants that /oauth/register lets anyone create.
				// The OAuth pass returns silently when those collections are absent.
				e.App.Cron().Add("__faasboxLogPrune", "0 * * * *", func() {
					pruneOldLogs(e.App)
					pruneOAuthRecords(e.App)
				})
			}

			// Health check (public, no API key)
			e.Router.GET("/health", func(re *core.RequestEvent) error {
				if _, err := e.App.FindCollectionByNameOrId(faasboxLogsCollection); err != nil {
					return re.JSON(http.StatusServiceUnavailable, map[string]string{
						"status": "unhealthy",
						"error":  "database not accessible",
					})
				}
				return re.JSON(http.StatusOK, map[string]string{"status": "ok"})
			})

			// What this instance is called from outside, read once: it says
			// whether the OAuth authorization server goes up at all, and it is
			// what /mcp is handed so a token opens it and its 401 says where
			// to go and get one. Absent or invalid, the reason is printed and
			// the zero configuration leaves every route on API keys alone.
			oauth, oauthErr := oauthConfigFromEnv()
			if oauthErr != nil {
				reportOAuthDisabled(oauthErr)
				oauth = apiKeysOnly
			}

			// Where the public pages are served, read once and on the same
			// model: absent or invalid, the reason is printed and no /f/ route
			// is registered. A showcase serves them too, unrecorded. What is
			// served under /f/ is a function, and the files of its public/.
			pages, pagesErr := pagesConfigFromEnv()
			if pagesErr != nil {
				reportPagesDisabled(pagesErr)
				pages = noPages
			} else {
				reportPagesEnabled(pages)
			}
			// The host gate goes up either way: without pages it is what
			// answers 404 under /f/ instead of the SPA catch-all. It lands on
			// the root router and covers every route, PocketBase's included,
			// whatever the order they are added in.
			mountPages(e, pages, functionsDir, demo.Enabled)

			// What this instance is (public, both modes): the mode the sign-in
			// form reads to fill itself in on a showcase, the name the editor
			// header shows beside the wordmark, and where the public pages are.
			e.Router.GET("/api/faasbox/instance", instanceHandler(demo, instanceName, pages))

			// The guide an agent reads when all it holds is a key (public,
			// both modes): the operator's note, the writing contract and the
			// HTTP API, closing on where the public pages are. The pages host
			// never serves it — the gate above leaves nothing but /f/ there.
			e.Router.GET("/llms.txt", llmsTxtHandler(instanceName, operatorNote, pages))

			// Routes protected by API key
			faas := e.Router.Group("")
			faas.Bind(requireAPIKey(e.App, apiKeysOnly))
			faas.POST("/invoke/{name}", func(re *core.RequestEvent) error {
				return invokeHandler(re, functionsDir)
			})
			faas.GET("/functions", listFunctionsHandler)

			// Function management. Behind the same key middleware, plus the
			// canManage guard: reaching a function and rewriting it are two
			// different rights, and only the second lets a key decide what this
			// server executes.
			manage := e.Router.Group("/api/faasbox/functions")
			manage.Bind(requireAPIKey(e.App, apiKeysOnly))
			manage.Bind(requireManageKey())
			manage.POST("", createFunctionHandler)
			manage.GET("/{name}", getFunctionHandler)
			manage.PUT("/{name}", replaceFunctionHandler)
			manage.DELETE("/{name}", deleteFunctionHandler)
			// Reading the history needs that same right: a log carries the
			// payload and the output of runs the key holder never triggered.
			manage.GET("/{name}/logs", functionLogsHandler)
			// The directory of a function on disk, read and written. Same right
			// again: it holds the script in clear and what the function wrote,
			// and a file put there can be code the function imports, or one
			// that an active route serves to anyone (public/).
			manage.GET("/{name}/files", func(re *core.RequestEvent) error {
				return functionFilesHandler(re, functionsDir)
			})
			manage.GET("/{name}/files/content", func(re *core.RequestEvent) error {
				return functionFileContentHandler(re, functionsDir)
			})
			// Unbound from PocketBase's body limit: the handler streams the
			// body past the router's in-memory copy, and the upload operation
			// applies FAASBOX_MAX_UPLOAD_SIZE itself.
			manage.PUT("/{name}/files/content", func(re *core.RequestEvent) error {
				return functionFileUploadHandler(re, functionsDir)
			}).Unbind(apis.DefaultBodyLimitMiddlewareId)
			manage.DELETE("/{name}/files/content", func(re *core.RequestEvent) error {
				return functionFileDeleteHandler(re, functionsDir)
			})
			// The accounts that protect the public page of a function, files
			// included. Same right again: they decide who may open it on /f/.
			manage.GET("/{name}/page-accounts", pageAccountsHandler)
			manage.PUT("/{name}/page-accounts", setPageAccountHandler)
			manage.DELETE("/{name}/page-accounts", deletePageAccountHandler)

			// The MCP server, behind the same two middlewares — writing a
			// function through a tool is the same right as writing it through
			// the route — plus exposeKeyScope, which carries the key onto the
			// standard request context the wrapped handler receives.
			//
			// It is the one group handed the OAuth configuration: an access
			// token opens it, and its 401 carries the signpost that starts the
			// flow. Every other route above stays on API keys alone.
			//
			// Mounted through the router rather than beside it: a handler
			// registered outside this group would answer without a key. GET is
			// mounted so a browser hitting /mcp gets the transport's own 405
			// instead of the SPA the catch-all below would serve it.
			mcpRoutes := e.Router.Group("/mcp")
			mcpRoutes.Bind(requireAPIKey(e.App, oauth))
			mcpRoutes.Bind(requireManageKey())
			mcpRoutes.Bind(exposeKeyScope())
			mcpServe := apis.WrapStdHandler(mcpHandler(e.App, functionsDir, instanceName, operatorNote, pages))
			mcpRoutes.POST("", mcpServe)
			mcpRoutes.GET("", mcpServe)

			// The OAuth authorization server, mounted only when
			// FAASBOX_PUBLIC_URL said what this instance is called from
			// outside: a server that cannot name itself cannot publish a
			// discovery document. Absent or invalid, nothing goes up — /mcp
			// keeps answering to an API key, and to nothing else.
			if oauth != apiKeysOnly {
				if err := mountOAuth(e, oauth); err != nil {
					return err
				}
			}

			// Key management (superuser only, no API key needed)
			e.Router.POST("/api/faasbox/keys", func(re *core.RequestEvent) error {
				return createKeyHandler(re)
			}).Bind(apis.RequireSuperuserAuth())

			// Decrypted environment of a function (superuser only)
			e.Router.GET("/api/faasbox/functions/{name}/env", func(re *core.RequestEvent) error {
				return functionEnvHandler(re)
			}).Bind(apis.RequireSuperuserAuth())

			// Which build answers (superuser only)
			e.Router.GET("/api/faasbox/version", versionHandler).Bind(apis.RequireSuperuserAuth())

			// serve static files from pb_public (Angular SPA + assets)
			if !e.Router.HasRoute(http.MethodGet, "/{path...}") {
				e.Router.GET("/{path...}", apis.Static(os.DirFS(publicDir()), true))
			}

			// Print FaaSBox banner after PocketBase's own startup message
			addr := e.Server.Addr
			if addr == "" {
				addr = "http://127.0.0.1:8080"
			}
			fmt.Println("")
			fmt.Println("  ╔══════════════════════════════════════╗")
			fmt.Printf("  ║  FaaSBox is ready at %-16s ║\n", addr)
			fmt.Println("  ╚══════════════════════════════════════╝")
			fmt.Println("")

			return e.Next()
		},
		Priority: -10, // register early so other hooks can override
	})

	// Default active=true for API keys created via admin UI
	app.OnRecordCreate(faasboxAPIKeysCollection).BindFunc(func(e *core.RecordEvent) error {
		if !e.Record.GetBool("active") {
			e.Record.Set("active", true)
		}
		return e.Next()
	})

	// Every validation below runs on what the caller submitted, which is to say
	// on plaintext, and every one of them is therefore bound *before*
	// registerFieldEncryption. A validator handed a sealed value weighs base64 —
	// the cron expression and the function name both.
	//
	// Refusing early also spares an AES pass on a record that will not be
	// written.
	app.OnRecordCreate(faasboxFunctionsCollection).BindFunc(validateFunctionNameHook)
	app.OnRecordUpdate(faasboxFunctionsCollection).BindFunc(validateFunctionNameHook)

	// The source limit the product announces, now that the column measures the
	// ciphertext and no longer holds it.
	app.OnRecordCreate(faasboxFunctionsCollection).BindFunc(validateFunctionSizeHook)
	app.OnRecordUpdate(faasboxFunctionsCollection).BindFunc(validateFunctionSizeHook)

	// An enabled script that is empty: a site disables its script instead.
	app.OnRecordCreate(faasboxFunctionsCollection).BindFunc(validateFunctionScriptHook)
	app.OnRecordUpdate(faasboxFunctionsCollection).BindFunc(validateFunctionScriptHook)

	// Encrypt plainEnv before saving faasbox_functions records
	app.OnRecordCreate(faasboxFunctionsCollection).BindFunc(encryptPlainEnvHook)
	app.OnRecordUpdate(faasboxFunctionsCollection).BindFunc(encryptPlainEnvHook)

	// Validate the trigger against the rules of its kind before saving
	app.OnRecordCreate(faasboxTriggersCollection).BindFunc(validateTriggerHook)
	app.OnRecordUpdate(faasboxTriggersCollection).BindFunc(validateTriggerHook)

	// Stamp the fingerprint of the two columns SQL still has to find. Before the
	// encryption, so the value hashed is the one the caller sent.
	registerBlindIndexes(app)

	// Encrypt the business columns of every collection at rest, and decrypt them
	// for the responses the editor reads. Bound last, for the ordering above.
	registerFieldEncryption(app)

	// Keep the hash of a page account out of every collections API response,
	// the superuser's included: Hidden alone yields to a superuser session.
	app.OnRecordEnrich(faasboxPageAccountsCollection).BindFunc(hidePasswordHashHook)

	// Live-sync the cron scheduler when a trigger record changes
	app.OnRecordAfterCreateSuccess(faasboxTriggersCollection).BindFunc(func(e *core.RecordEvent) error {
		syncAllCronJobs(e.App, functionsDir, lifecycleCtx)
		return e.Next()
	})
	app.OnRecordAfterUpdateSuccess(faasboxTriggersCollection).BindFunc(func(e *core.RecordEvent) error {
		syncAllCronJobs(e.App, functionsDir, lifecycleCtx)
		return e.Next()
	})
	app.OnRecordAfterDeleteSuccess(faasboxTriggersCollection).BindFunc(func(e *core.RecordEvent) error {
		syncAllCronJobs(e.App, functionsDir, lifecycleCtx)
		return e.Next()
	})

	// Live-sync function code to disk and install its dependencies when records change
	// functionsDir is read inside the handler, not when the hook is bound: the
	// flag still holds its default at this point.
	app.OnRecordAfterCreateSuccess(faasboxFunctionsCollection).BindFunc(func(e *core.RecordEvent) error {
		return syncFunctionRecord(lifecycleCtx, e, functionsDir)
	})
	app.OnRecordAfterUpdateSuccess(faasboxFunctionsCollection).BindFunc(func(e *core.RecordEvent) error {
		return syncFunctionRecord(lifecycleCtx, e, functionsDir)
	})
	app.OnRecordAfterDeleteSuccess(faasboxFunctionsCollection).BindFunc(func(e *core.RecordEvent) error {
		if err := deleteRecordFromDisk(e.Record, functionsDir); err != nil {
			e.App.Logger().Error("faasbox: failed to delete function from disk",
				"function", functionName(e.App, e.Record), "error", err)
		}
		return e.Next()
	})

	if err := app.Start(); err != nil {
		log.Fatal(err)
	}
}

func defaultFunctionsDir() string {
	return filepath.Join(".", "functions")
}
