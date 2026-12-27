package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The file tools are exercised through a real MCP session, like the others
// (mcp_test.go): what an agent sends, how it is decoded, and what it reads back
// when a call is refused.

func TestMCPFileTools(t *testing.T) {
	t.Run("list_function_files lists the folder, writable marked", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		var listing fileListing
		callToolOK(t, session, "list_function_files", map[string]any{"idOrName": "app"}, &listing)
		found := map[string]fileEntry{}
		for _, entry := range listing.Entries {
			found[entry.Name] = entry
		}
		if !found["big.txt"].Writable || found["index.ts"].Writable {
			t.Errorf("writable flags are wrong: %+v", listing.Entries)
		}
	})

	t.Run("read_function_file reads a text file", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		var view fileView
		callToolOK(t, session, "read_function_file", map[string]any{"idOrName": "app", "path": "index.ts"}, &view)
		if !strings.Contains(view.Content, "console.log") {
			t.Errorf("content = %q", view.Content)
		}
	})

	t.Run("a binary file is refused, with where to go instead", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		got := callToolErr(t, session, "read_function_file", map[string]any{"idOrName": "app", "path": "binary.bin"})
		for _, want := range []string{"binary", "write a function", "bun:sqlite", "download=1", "API key"} {
			if !strings.Contains(got, want) {
				t.Errorf("the refusal does not say %q: %s", want, got)
			}
		}
	})

	t.Run("a file past the view cap is refused, with the download", func(t *testing.T) {
		w := newFilesWorld(t)
		withMaxFileView(t, 1024)
		session := mcpSession(t, w.app, w.root, unrestricted)
		got := callToolErr(t, session, "read_function_file", map[string]any{"idOrName": "app", "path": "big.txt"})
		for _, want := range []string{"too large", "8192", "download=1"} {
			if !strings.Contains(got, want) {
				t.Errorf("the refusal does not say %q: %s", want, got)
			}
		}
	})

	t.Run("write_function_file writes text as it is", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		var written fileWritten
		callToolOK(t, session, "write_function_file", map[string]any{
			"idOrName": "app", "name": "data.csv", "content": "a,b\n1,2\n",
		}, &written)
		if written.Replaced || written.Size != 8 {
			t.Errorf("written = %+v", written)
		}
		if got := w.read(t, "data.csv"); got != "a,b\n1,2\n" {
			t.Errorf("content = %q", got)
		}
	})

	t.Run("write_function_file decodes base64", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		raw := "SQLite format 3\x00\x01\x02\xff"
		callToolOK(t, session, "write_function_file", map[string]any{
			"idOrName": "app", "name": "seed.db", "encoding": "base64",
			"content": base64.StdEncoding.EncodeToString([]byte(raw)),
		}, nil)
		if got := w.read(t, "seed.db"); got != raw {
			t.Errorf("content = %q, want the decoded bytes", got)
		}
	})

	t.Run("invalid base64 is refused, and leaves nothing behind", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		got := callToolErr(t, session, "write_function_file", map[string]any{
			"idOrName": "app", "name": "seed.db", "encoding": "base64", "content": "not base64 at all!",
		})
		if !strings.Contains(got, "invalid base64") {
			t.Errorf("refusal = %q", got)
		}
		if _, err := os.Stat(filepath.Join(w.dir, "seed.db")); !os.IsNotExist(err) {
			t.Errorf("a refused write left its file")
		}
		w.assertNoTemporary(t)
	})

	t.Run("an existing name without overwrite is refused", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		got := callToolErr(t, session, "write_function_file", map[string]any{
			"idOrName": "app", "name": "big.txt", "content": "x",
		})
		if !strings.Contains(got, "exists") {
			t.Errorf("refusal = %q", got)
		}
	})

	t.Run("delete_function_file deletes", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		callToolOK(t, session, "delete_function_file", map[string]any{"idOrName": "app", "name": "big.txt"}, nil)
		if _, err := os.Stat(filepath.Join(w.dir, "big.txt")); !os.IsNotExist(err) {
			t.Errorf("big.txt is still there")
		}
	})

	t.Run("a file of the site is written, then deleted", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		var written fileWritten
		callToolOK(t, session, "write_function_file", map[string]any{
			"idOrName": "app", "name": "public/css/site.css", "content": "body {}",
		}, &written)
		if written.Path != "public/css/site.css" || w.read(t, "public/css/site.css") != "body {}" {
			t.Errorf("written = %+v", written)
		}
		callToolOK(t, session, "delete_function_file", map[string]any{"idOrName": "app", "name": "public/css/site.css"}, nil)
		if _, err := os.Stat(filepath.Join(w.dir, "public", "css", "site.css")); !os.IsNotExist(err) {
			t.Errorf("site.css is still there")
		}
		got := callToolErr(t, session, "write_function_file", map[string]any{
			"idOrName": "app", "name": "assets/site.css", "content": "x",
		})
		if !strings.Contains(got, "only supported under public/") {
			t.Errorf("refusal = %q, want it to name public/", got)
		}
	})

	t.Run("each tool refuses a function out of scope", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, []string{"someotherfunct1"})
		for name, args := range map[string]map[string]any{
			"list_function_files":  {"idOrName": "app"},
			"read_function_file":   {"idOrName": "app", "path": "index.ts"},
			"write_function_file":  {"idOrName": "app", "name": "data.csv", "content": "a"},
			"delete_function_file": {"idOrName": "app", "name": "big.txt"},
		} {
			if got := callToolErr(t, session, name, args); !strings.Contains(got, "not authorized") {
				t.Errorf("%s: refusal = %q", name, got)
			}
		}
		if _, err := os.Stat(filepath.Join(w.dir, "big.txt")); err != nil {
			t.Errorf("an out-of-scope deletion deleted: %v", err)
		}
	})

	// What the agent reads before it decides to call: the description carries
	// the rules the code applies and the ones only the agent can.
	t.Run("write_function_file says what an agent must know", func(t *testing.T) {
		w := newFilesWorld(t)
		session := mcpSession(t, w.app, w.root, unrestricted)
		res, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		descriptions, parameters := map[string]string{}, map[string]string{}
		for _, tool := range res.Tools {
			descriptions[tool.Name] = tool.Description
			schema, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			parameters[tool.Name] = string(schema)
		}
		// Where a file may go, in the description and on the parameter itself:
		// an agent that read only one of them must not be sent to the root alone.
		for _, name := range []string{"write_function_file", "delete_function_file"} {
			if d := descriptions[name]; !strings.Contains(d, "root") || !strings.Contains(d, "public/") {
				t.Errorf("%s description does not name the root and public/: %q", name, d)
			}
		}
		for _, name := range []string{"list_function_files", "write_function_file", "delete_function_file"} {
			if p := parameters[name]; !strings.Contains(p, "root") || !strings.Contains(p, "under public/") {
				t.Errorf("%s parameters do not name the root and public/: %s", name, p)
			}
		}
		for _, want := range []string{
			"root", "import.meta.dir", "disk only", "nothing backs it up",
			"anyone can read it", "never put a secret",
			// what writing a file of a site breaks, on a function already published
			"relative paths", "takes GET and HEAD from the function's script", "OAuth callback", "starting with a dot are not served",
			"24 MB", "over HTTP", "ask the user before replacing", "index.ts", "node_modules",
		} {
			if !strings.Contains(descriptions["write_function_file"], want) {
				t.Errorf("write_function_file does not say %q", want)
			}
		}
		if d := descriptions["delete_function_file"]; !strings.Contains(d, "no undo") || !strings.Contains(d, "ask the user") {
			t.Errorf("delete_function_file description: %q", d)
		}
	})
}
