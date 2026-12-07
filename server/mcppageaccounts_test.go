package main

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The three page account tools, over a real MCP session: they write, list and
// delete through the operations, refuse out of scope, and their descriptions
// say what an agent must know before it calls.

func TestMCPPageAccounts(t *testing.T) {
	app, functionsDir, fn := manageApp(t)
	session := mcpSession(t, app, functionsDir, unrestricted)

	t.Run("set creates, then replaces", func(t *testing.T) {
		var set struct {
			Account pageAccount `json:"account"`
			Created bool        `json:"created"`
		}
		args := map[string]any{"idOrName": "echo", "username": "alice", "password": "first"}
		callToolOK(t, session, "set_page_account", args, &set)
		if set.Account.Username != "alice" || !set.Created || set.Account.Created == "" || set.Account.Updated == "" {
			t.Errorf("first write = %+v, want alice created, with both dates", set)
		}

		args["password"] = "second"
		callToolOK(t, session, "set_page_account", args, &set)
		if set.Created {
			t.Errorf("second write = %+v, want a replacement", set)
		}
		if user, err := authenticatePageVisitor(app, fn.Id, "alice", "second", true); err != nil || user != "alice" {
			t.Errorf("the replaced password does not sign in: %q, %v", user, err)
		}
	})

	t.Run("list names the accounts and nothing else", func(t *testing.T) {
		res, text := callTool(t, session, "list_page_accounts", map[string]any{"idOrName": "echo"})
		if res.IsError {
			t.Fatalf("list_page_accounts reported an error: %s", text)
		}
		if !strings.Contains(text, `"username":"alice"`) || !strings.Contains(text, `"count":1`) {
			t.Errorf("list = %s, want alice", text)
		}
		for _, leak := range []string{"second", "password", "$2a$"} {
			if strings.Contains(text, leak) {
				t.Errorf("list carries %q: %s", leak, text)
			}
		}
	})

	t.Run("a refusal is read as such", func(t *testing.T) {
		text := callToolErr(t, session, "set_page_account",
			map[string]any{"idOrName": "echo", "username": "ali:ce", "password": "x"})
		if !strings.Contains(text, "invalid username") {
			t.Errorf("refusal = %q, want the operation's wording", text)
		}
	})

	t.Run("delete removes the account", func(t *testing.T) {
		var deleted map[string]string
		callToolOK(t, session, "delete_page_account", map[string]any{"idOrName": "echo", "username": "alice"}, &deleted)
		if deleted["deleted"] != "alice" {
			t.Errorf("delete = %v, want alice", deleted)
		}
		if records := pageAccountRecords(t, app, fn.Id); len(records) != 0 {
			t.Errorf("%d accounts left after the delete", len(records))
		}
		if text := callToolErr(t, session, "delete_page_account",
			map[string]any{"idOrName": "echo", "username": "alice"}); !strings.Contains(text, "account not found") {
			t.Errorf("second delete = %q, want account not found", text)
		}
	})
}

// TestMCPPageAccounts_RefuseOutOfScope covers the scope each tool hands to its
// operation: a session restricted to another function reaches none of the three.
func TestMCPPageAccounts_RefuseOutOfScope(t *testing.T) {
	app, functionsDir, fn := manageApp(t)
	mustSetPageAccount(t, app, fn.Id, "alice", "a")
	session := mcpSession(t, app, functionsDir, []string{"someotherfnid00"})

	calls := map[string]map[string]any{
		"list_page_accounts":  {"idOrName": "echo"},
		"set_page_account":    {"idOrName": "echo", "username": "bob", "password": "b"},
		"delete_page_account": {"idOrName": "echo", "username": "alice"},
	}
	for name, args := range calls {
		if text := callToolErr(t, session, name, args); !strings.Contains(text, "not authorized") {
			t.Errorf("%s = %q, want the scope refusal", name, text)
		}
	}
	if records := pageAccountRecords(t, app, fn.Id); len(records) != 1 {
		t.Errorf("accounts = %d after refused calls, want the 1 there was", len(records))
	}
}

// TestMCPPageAccounts_Descriptions covers what the agent reads before it calls:
// the password is not read back and a generated one goes to the user, a name
// written twice is replaced, the function reads "user", and the last deletion
// opens the page.
func TestMCPPageAccounts_Descriptions(t *testing.T) {
	app, functionsDir, _ := manageApp(t)
	session := mcpSession(t, app, functionsDir, unrestricted)

	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		tools[tool.Name] = tool
	}

	set := tools["set_page_account"].Description
	for _, phrase := range []string{"never read back", "give it to the user", "replaces its password", `"user"`, "401"} {
		if !strings.Contains(set, phrase) {
			t.Errorf("set_page_account does not say %q: %s", phrase, set)
		}
	}
	if del := tools["delete_page_account"].Description; !strings.Contains(del, "last account opens the page") {
		t.Errorf("delete_page_account does not say the last deletion opens the page: %s", del)
	}
	if list := tools["list_page_accounts"].Description; !strings.Contains(list, "empty list means the page is open") {
		t.Errorf("list_page_accounts does not say what an empty list means: %s", list)
	}
	if a := tools["delete_page_account"].Annotations; a == nil || a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Error("delete_page_account is not marked destructive")
	}
	if a := tools["list_page_accounts"].Annotations; a == nil || !a.ReadOnlyHint {
		t.Error("list_page_accounts is not marked read-only")
	}
}
