package main

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/pocketbase/core"
)

// The three tools that decide who may open the public page of a function: list
// its accounts, add or replace one, delete one. They call the operations of
// pageaccounts.go with the scope, exactly as the routes of pageaccountshttp.go
// do, and their refusals go through mcpFailure like every other tool's.
//
// They live apart from mcptools.go for the reason the file tools do: another
// domain, with guardrails of its own — a password that is never read back, and
// a last deletion that opens the page to anyone — which only an agent needs to
// be told, in the description it reads before it calls.

// mcpPageAccountsArgs is what list_page_accounts reads.
type mcpPageAccountsArgs struct {
	IdOrName string `json:"idOrName" jsonschema:"the id or the name of the function whose public page the accounts protect"`
}

// mcpSetPageAccountArgs is what set_page_account writes.
type mcpSetPageAccountArgs struct {
	IdOrName string `json:"idOrName" jsonschema:"the id or the name of the function whose public page to protect"`
	Username string `json:"username" jsonschema:"the name the visitor signs in with: not empty, no ':', no control character, 255 bytes at most"`
	Password string `json:"password" jsonschema:"the password: not empty, 72 bytes at most; it is stored hashed and can never be read back"`
}

// mcpDeletePageAccountArgs is what delete_page_account removes.
type mcpDeletePageAccountArgs struct {
	IdOrName string `json:"idOrName" jsonschema:"the id or the name of the function"`
	Username string `json:"username" jsonschema:"the name of the account to delete"`
}

// mcpPageAccountSet is what set_page_account answers: the account, and whether
// it was created rather than its password replaced. The account is nested
// rather than embedded: its own "created" is a date, and the two would collide.
type mcpPageAccountSet struct {
	Account pageAccount `json:"account"`
	Created bool        `json:"created"`
}

// addMCPPageAccountTools registers the three page account tools, with the scope
// of the request.
func addMCPPageAccountTools(s *mcp.Server, app core.App, allowed []string) {
	destructive := true

	mcp.AddTool(s, &mcp.Tool{
		Name:  "list_page_accounts",
		Title: "List the accounts of a public page",
		Description: "List the accounts that protect the public page of a function on /f/: names and dates, never a " +
			"password. An empty list means the page is open to anyone who has its address, as long as a route " +
			"trigger publishes it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpPageAccountsArgs) (*mcp.CallToolResult, any, error) {
		accounts, err := listPageAccounts(app, allowed, in.IdOrName)
		if err != nil {
			return nil, nil, mcpFailure(app, err, "cannot read the accounts")
		}
		return nil, map[string]any{"accounts": accounts, "count": len(accounts)}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:  "set_page_account",
		Title: "Add or replace an account of a public page",
		Description: "Protect the public page of a function with an account. A function whose page carries at least " +
			"one account asks every visitor of /f/ for Basic Auth credentials, and answers 401 to whoever cannot " +
			"sign in; the function receives the name the visitor signed in with in the \"user\" field of its " +
			"envelope. The password is written once and never read back, by you or by anyone: use a password the " +
			"user gave you, or generate one and give it to the user, who has no other way to learn it. Writing a " +
			"name that already exists replaces its password (\"created\": false). Add accounts only when the user " +
			"asked for the page to be protected.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpSetPageAccountArgs) (*mcp.CallToolResult, any, error) {
		account, created, err := setPageAccount(app, allowed, in.IdOrName, in.Username, in.Password)
		if err != nil {
			return nil, nil, mcpFailure(app, err, "cannot save the account")
		}
		return nil, mcpPageAccountSet{Account: account, Created: created}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:  "delete_page_account",
		Title: "Delete an account of a public page",
		Description: "Delete an account of the public page of a function. Deleting the last account opens the page " +
			"to anyone who has its address again: ask the user before deleting, and say so when it is the last one.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpDeletePageAccountArgs) (*mcp.CallToolResult, any, error) {
		if err := deletePageAccount(app, allowed, in.IdOrName, in.Username); err != nil {
			return nil, nil, mcpFailure(app, err, "cannot delete the account")
		}
		return nil, map[string]string{"deleted": in.Username}, nil
	})
}
