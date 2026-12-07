package main

import (
	"io"
	"mime"
	"net/http"
	"path/filepath"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/router"
)

// This file carries the directory of a function over HTTP: list, read or
// download, upload, delete. Transport only, in the sense manage.go is — read
// the segment and the query, read the scope, call the operation of files.go or
// fileswrite.go, turn what comes back into a status. The four routes live in the
// management group: a key carrying canManage reaches them, within its scope, and
// a superuser session goes through as it does on every management route.
//
// Refusals go through answerManageFailure, whose classifier knows the file
// refusals (classifyFileFailure): an HTTP caller and an agent over MCP are told
// the same thing.

// functionFilesHandler answers GET /api/faasbox/functions/{idOrName}/files with
// one level of the function directory.
func functionFilesHandler(e *core.RequestEvent, functionsDir string) error {
	allowed, err := requestKeyScope(e)
	if err != nil {
		return answerFunctionLookup(e, err)
	}

	listing, err := listFunctionFiles(e.App, functionsDir, allowed,
		e.Request.PathValue("name"), e.Request.URL.Query().Get("path"))
	if err != nil {
		return answerManageFailure(e, err, "cannot read the directory")
	}
	return e.JSON(http.StatusOK, listing)
}

// functionFileContentHandler answers GET
// /api/faasbox/functions/{idOrName}/files/content.
//
// Two modes on the same route. Without ?download=1 the file is rendered inline
// when it is textual and under maxFileView; otherwise the response says why and
// the client offers the download alone. With the flag, http.ServeContent hands
// the file back as an attachment, uncapped.
func functionFileContentHandler(e *core.RequestEvent, functionsDir string) error {
	allowed, err := requestKeyScope(e)
	if err != nil {
		return answerFunctionLookup(e, err)
	}
	segment := e.Request.PathValue("name")
	rel := e.Request.URL.Query().Get("path")

	if e.Request.URL.Query().Get("download") == "1" {
		file, info, err := openFunctionFile(e.App, functionsDir, allowed, segment, rel)
		if err != nil {
			return answerManageFailure(e, err, "cannot read the file")
		}
		defer file.Close()
		// Attachment, always: the bytes are the user's, and rendering them on the
		// origin of the editor would hand them its session. A name is whatever
		// the user chose — spaces, accents, quotes — so it is encoded by the
		// standard library (RFC 2231 past ASCII) rather than quoted by hand.
		name := filepath.Base(file.Name())
		e.Response.Header().Set("Content-Disposition",
			mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		http.ServeContent(e.Response, e.Request, name, info.ModTime(), file)
		return nil
	}

	view, err := readFunctionFile(e.App, functionsDir, allowed, segment, rel)
	if err != nil {
		return answerManageFailure(e, err, "cannot read the file")
	}
	return e.JSON(http.StatusOK, view)
}

// functionFileUploadHandler answers PUT
// /api/faasbox/functions/{idOrName}/files/content?path=<name>[&overwrite=1]. The
// body is the file itself, raw.
//
// The route is unbound from PocketBase's body limit in main.go, and this is why:
// the router wraps every body in a RereadableReadCloser, which keeps a copy in
// memory of every byte read so the body can be read twice. An upload read
// through it would sit whole in memory. The handler reads the stream underneath
// instead, and the operation bounds it with its own cap.
func functionFileUploadHandler(e *core.RequestEvent, functionsDir string) error {
	allowed, err := requestKeyScope(e)
	if err != nil {
		return answerFunctionLookup(e, err)
	}

	written, err := uploadFunctionFile(e.App, functionsDir, allowed,
		e.Request.PathValue("name"), e.Request.URL.Query().Get("path"),
		rawBody(e), e.Request.ContentLength, e.Request.URL.Query().Get("overwrite") == "1")
	if err != nil {
		return answerManageFailure(e, err, "cannot write the file")
	}

	status := http.StatusCreated
	if written.Replaced {
		status = http.StatusOK
	}
	return e.JSON(status, written)
}

// functionFileDeleteHandler answers DELETE
// /api/faasbox/functions/{idOrName}/files/content?path=<name>.
func functionFileDeleteHandler(e *core.RequestEvent, functionsDir string) error {
	allowed, err := requestKeyScope(e)
	if err != nil {
		return answerFunctionLookup(e, err)
	}

	if err := deleteFunctionFile(e.App, functionsDir, allowed,
		e.Request.PathValue("name"), e.Request.URL.Query().Get("path")); err != nil {
		return answerManageFailure(e, err, "cannot delete the file")
	}
	return e.NoContent(http.StatusNoContent)
}

// rawBody is the request body without the router's rereadable wrapper, so an
// upload streams to the disk instead of accumulating in memory.
func rawBody(e *core.RequestEvent) io.Reader {
	if rereadable, ok := e.Request.Body.(*router.RereadableReadCloser); ok {
		return rereadable.ReadCloser
	}
	return e.Request.Body
}
