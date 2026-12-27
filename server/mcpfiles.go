package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/pocketbase/core"
)

// The four tools that reach the directory of a function on disk: list, read,
// write, delete. They call the operations of files.go and fileswrite.go with the
// scope, exactly as the routes of fileshttp.go do, and their refusals go through
// mcpFailure like every other tool's.
//
// They live apart from mcptools.go, which keeps the inventory of the verbs on
// the function record in one place. The disk is another domain — what is there
// is not in the database, and the guardrails are of another kind — and the four
// handlers plus their descriptions would have taken mcptools.go far past its
// size for no reader's benefit.
//
// What this layer adds over the operations is two things only an agent needs:
// content travels as text or base64 inside JSON, and a file the agent cannot
// read is answered with where to go instead.

// mcpFileListArgs is what list_function_files reads.
type mcpFileListArgs struct {
	IdOrName string `json:"idOrName" jsonschema:"the id or the name of the function whose folder to list"`
	Path     string `json:"path,omitempty" jsonschema:"the folder to list, relative to the function's folder; leave it out for the root; files are written at the root and under public/"`
}

// mcpFileReadArgs is what read_function_file reads.
type mcpFileReadArgs struct {
	IdOrName string `json:"idOrName" jsonschema:"the id or the name of the function"`
	Path     string `json:"path" jsonschema:"the file to read, relative to the function's folder"`
}

// mcpFileWriteArgs is what write_function_file writes.
type mcpFileWriteArgs struct {
	IdOrName  string `json:"idOrName" jsonschema:"the id or the name of the function whose folder receives the file"`
	Name      string `json:"name" jsonschema:"the file to write, relative to the function's folder: a file name at the root, such as data.csv, or a path under public/, such as public/css/site.css, whose missing folders are created; no other folder is accepted. Any name, 255 bytes at most; names starting with .faasbox- are refused, and index.ts, package.json, bun.lock and node_modules are refused at the root"`
	Content   string `json:"content" jsonschema:"the whole content of the file, as text or as base64 depending on encoding"`
	Encoding  string `json:"encoding,omitempty" jsonschema:"text (the default) for UTF-8 content, or base64 for anything else"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"replace an existing file of that name; false by default, and an existing name is then refused with exists"`
}

// mcpFileDeleteArgs is what delete_function_file removes.
type mcpFileDeleteArgs struct {
	IdOrName string `json:"idOrName" jsonschema:"the id or the name of the function"`
	Name     string `json:"name" jsonschema:"the file to delete, relative to the function's folder: a file name at the root, or a path under public/"`
}

// addMCPFileTools registers the four file tools, with the scope of the request.
//
// write_function_file says again three rules routeContract carries (relative
// links, what public/index.html takes from the script, names starting with a
// dot): an agent adding a file to a function already published may load no other
// tool, and those rules are broken by writing a file, not by setting a trigger.
func addMCPFileTools(s *mcp.Server, app core.App, functionsDir string, allowed []string) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	destructive := true

	mcp.AddTool(s, &mcp.Tool{
		Name:  "list_function_files",
		Title: "List a function's folder",
		Description: "List one level of a function's folder on the server's disk: the files FaaSBox writes there " +
			"(index.ts, package.json, bun.lock, node_modules), the files the function wrote itself, and the files " +
			"uploaded with write_function_file. \"writable\": true marks what write_function_file may replace and " +
			"delete_function_file may delete.",
		Annotations: readOnly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpFileListArgs) (*mcp.CallToolResult, any, error) {
		listing, err := listFunctionFiles(app, functionsDir, allowed, in.IdOrName, in.Path)
		if err != nil {
			return nil, nil, mcpFailure(app, err, "cannot read the directory")
		}
		return nil, listing, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:  "read_function_file",
		Title: "Read a file of a function",
		Description: fmt.Sprintf("Read a text file of a function's folder, up to %d bytes. "+
			"A binary file is not sent: to learn what it holds, write a function that opens it and "+
			"returns JSON — bun:sqlite for a database.", maxFileView),
		Annotations: readOnly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpFileReadArgs) (*mcp.CallToolResult, any, error) {
		view, err := readFunctionFile(app, functionsDir, allowed, in.IdOrName, in.Path)
		if err != nil {
			return nil, nil, mcpReadFailure(app, err, in)
		}
		return nil, view, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:  "write_function_file",
		Title: "Write a file into a function's folder",
		Description: fmt.Sprintf("Put a file into a function's folder. At the root — a CSV, a JSON file, a prepared "+
			"SQLite database — it is for the function to read from import.meta.dir (its working directory is the root of "+
			"all functions, not its own folder). Under public/, with the folders you need, it is a file of a site: "+
			"anyone can read it as soon as the function has an active \"route\" trigger, so never put a secret, a "+
			"database or a source file there. Link between the files of a site with relative paths: a path starting "+
			"with \"/\" leaves the site. public/index.html takes GET and HEAD from the function's script: do not add it "+
			"to a function whose script must answer a GET, such as an OAuth callback. Under public/, names starting "+
			"with a dot are not served. The file lives on this instance's disk only: it is not in the "+
			"database, nothing backs it up, and a host whose disk does not survive a redeployment loses it. "+
			"Up to %d bytes once decoded; over MCP the request itself is capped at 32 MB, so base64 content stops "+
			"around 24 MB — a larger file goes over HTTP with an API key "+
			"(PUT /api/faasbox/functions/{idOrName}/files/content?path=NAME, raw body). "+
			"Writing over an existing file needs overwrite: ask the user before replacing anything. "+
			"The script and the dependencies are not files you write here: at the root, index.ts, package.json, "+
			"bun.lock and node_modules are refused, use update_function.", maxUploadSize),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpFileWriteArgs) (*mcp.CallToolResult, any, error) {
		var body io.Reader
		switch in.Encoding {
		case "", "text":
			body = strings.NewReader(in.Content)
		case "base64":
			body = &base64Content{decoder: base64.NewDecoder(base64.StdEncoding, strings.NewReader(in.Content))}
		default:
			return nil, nil, errors.New(`encoding must be "text" or "base64"`)
		}
		written, err := uploadFunctionFile(app, functionsDir, allowed, in.IdOrName, in.Name, body, -1, in.Overwrite)
		if err != nil {
			return nil, nil, mcpFailure(app, err, "cannot write the file")
		}
		return nil, written, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:  "delete_function_file",
		Title: "Delete a file from a function's folder",
		Description: "Delete a file at the root of a function's folder, or under its public/ folder. There is no undo " +
			"and no backup: ask the user before deleting anything.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in mcpFileDeleteArgs) (*mcp.CallToolResult, any, error) {
		if err := deleteFunctionFile(app, functionsDir, allowed, in.IdOrName, in.Name); err != nil {
			return nil, nil, mcpFailure(app, err, "cannot delete the file")
		}
		return nil, map[string]string{"deleted": in.Name}, nil
	})
}

// mcpReadFailure is mcpFailure for read_function_file, with one addition: the
// two files an agent cannot read inline are answered with where to go instead.
// The HTTP body stays the bare code the editor reads; the sentence belongs to
// the tool, which is the one place the agent reads it.
func mcpReadFailure(app core.App, err error, in mcpFileReadArgs) error {
	download := fmt.Sprintf("GET /api/faasbox/functions/%s/files/content?path=%s&download=1 with an API key",
		in.IdOrName, in.Path)

	if errors.Is(err, errFileBinary) {
		return fmt.Errorf("binary: %s is not text, and its bytes are not sent over MCP. To learn what it holds, "+
			"write a function that opens it and returns JSON (bun:sqlite for a database); to fetch the bytes, %s",
			in.Path, download)
	}
	var tooLarge *errFileTooLargeToView
	if errors.As(err, &tooLarge) {
		return fmt.Errorf("too large: %s holds %d bytes, past the %d this tool returns; fetch it with %s",
			in.Path, tooLarge.Size, maxFileView, download)
	}
	return mcpFailure(app, err, "cannot read the file")
}

// base64Content reads what an agent sends as base64, and tags a decoding
// failure as the caller's: the source is a string, so whatever the decoder
// returns — a corrupt byte, a truncated tail — is the input's, never ours.
type base64Content struct{ decoder io.Reader }

func (b *base64Content) Read(p []byte) (int, error) {
	n, err := b.decoder.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, errInvalidBase64
	}
	return n, err
}
