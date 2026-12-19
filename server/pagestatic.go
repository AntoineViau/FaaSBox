package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
)

// This file serves the public/ folder of a published function under
// /f/{idOrName}/: constant files, read off the disk by the server itself. No
// process is started, no execution slot taken, nothing recorded in
// faasbox_logs — a page of twenty files would otherwise cost twenty runs, and
// fail on the fifth one asked for at the same time.
//
// **Everything under public/ is readable by anyone who may open the page**, and
// nothing outside it is. What holds that line is the descriptor: public/ must be
// a plain directory of the function (openPlainDir) — an os.Root would follow a
// public that is a link to ".", and serve the script — and from there os.Root
// follows a link that stays inside and refuses one that leaves.
//
// PocketBase's own apis.Static is not used: it redirects to an absolute path,
// drops the query string, and serves dotfiles.

// indexPage is what answers for a folder. A folder without one is absent: its
// content is never listed.
const indexPage = "index.html"

// wellKnownDir is the one name starting with a dot that is served, and only at
// the root of the site: RFC 8615 puts security.txt and the proofs of domain
// ownership there.
const wellKnownDir = ".well-known"

// pageFilesHandler answers GET and HEAD under /f/{idOrName}/. The visitor is
// admitted exactly as for the function, so a protected page protects its files
// and says nothing of which exist.
func pageFilesHandler(e *core.RequestEvent, functionsDir string, path invocationPath) error {
	visit, err := admitVisitor(e, path)
	if visit == nil {
		return err
	}

	rel := e.Request.PathValue("path")
	if rel == "" {
		index, err := openIndexPage(functionsDir, visit.page.Id)
		if err != nil {
			return answerFileFault(e, visit, indexPage, err)
		}
		if index == nil {
			return runPage(e, functionsDir, path, visit)
		}
		defer index.Close()
		return servePublicFile(e, visit, index)
	}

	// A folder is asked for with a trailing slash, which no path keeps.
	rel, folder := strings.CutSuffix(rel, "/")
	if !servablePath(rel) {
		return answerNoFile(e)
	}
	if folder {
		rel += "/" + indexPage
	}
	file, err := openPublicFile(functionsDir, visit.page.Id, rel)
	switch {
	case isServerFault(err):
		return answerFileFault(e, visit, rel, err)
	case err != nil:
		return answerNoFile(e)
	}
	defer file.Close()

	if file.info.IsDir() {
		if folder {
			return answerNoFile(e) // a directory named index.html
		}
		return redirectToFolder(e, visit)
	}
	return servePublicFile(e, visit, file)
}

// redirectToSite sends a reader of /f/{idOrName} to /f/{idOrName}/ when the
// function has no script and public/index.html is there to answer. It reports
// whether it answered the request, a fault of ours included.
//
// Whether there is a script is read off the disk, the way executeFunction does:
// syncRecordToDisk removes index.ts when the record carries none.
func redirectToSite(e *core.RequestEvent, functionsDir string, visit *pageVisit) (bool, error) {
	if e.Request.Method != http.MethodGet && e.Request.Method != http.MethodHead {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(functionsDir, visit.page.Id, "index.ts")); err == nil {
		return false, nil
	}
	index, err := openIndexPage(functionsDir, visit.page.Id)
	if err != nil {
		return true, answerFileFault(e, visit, indexPage, err)
	}
	if index == nil {
		return false, nil
	}
	index.Close()
	return true, redirectToFolder(e, visit)
}

// servablePath reports whether a path asked for under /f/{idOrName}/ may name a
// file at all. The path arrives unescaped, so "..%2findex.ts" reads
// "../index.ts" here: fs.ValidPath refuses it, with an empty segment, a leading
// or trailing slash and bytes that are not UTF-8.
//
// A name starting with a dot is refused at every depth. Nobody means to publish
// a .env or a .git, and the temporary of an upload is one of them
// (createUploadTemp).
func servablePath(rel string) bool {
	if !fs.ValidPath(rel) || strings.ContainsRune(rel, 0) {
		return false
	}
	for i, segment := range strings.Split(rel, "/") {
		if strings.HasPrefix(segment, ".") && !(i == 0 && segment == wellKnownDir) {
			return false
		}
	}
	return true
}

// publicFile is an entry of public/ held open, with what its descriptor said of
// it: a regular file or a directory, nothing else.
type publicFile struct {
	*os.File
	info os.FileInfo
}

// openPublicFile opens rel, which servablePath accepted, under the public/ of a
// function.
//
// Non-blocking, then weighed on the descriptor: a function can leave a FIFO in
// its folder, and a plain open would wait on it for ever with the request held.
func openPublicFile(functionsDir, functionId, rel string) (*publicFile, error) {
	dir, err := openFunctionFolder(functionsDir, functionId, publicDir, false)
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	file, err := dir.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		file.Close()
		return nil, errNotARegularFile
	}
	return &publicFile{File: file, info: info}, nil
}

// openIndexPage opens public/index.html, and answers nil when there is none to
// serve: no such file, a folder under that name, a link leaving public/. An
// error is a fault of ours, and never means "no site" — running the function
// instead would repair nothing.
func openIndexPage(functionsDir, functionId string) (*publicFile, error) {
	index, err := openPublicFile(functionsDir, functionId, indexPage)
	switch {
	case isServerFault(err):
		return nil, err
	case err != nil:
		return nil, nil
	case index.info.IsDir():
		index.Close()
		return nil, nil
	}
	return index, nil
}

// servePublicFile writes a file: http.ServeContent does the work — type, length,
// HEAD, ranges, conditional requests.
//
// The ETag is there beside Last-Modified because a date alone lies: a file
// replaced by one with an *older* date — an archive unpacked, a copy that keeps
// the dates — would answer 304 and leave the visitor with the old content. A
// browser that was given an ETag sends it back, and it wins.
//
// Only a file served stays out of PocketBase's request log, one visit being a
// line per file. Binding the middleware on the route would silence the rest of
// it too: it skips whatever returns no error, and our refusals are written as
// plain responses. A password tried on a protected page, which nothing limits,
// would then leave no trace.
func servePublicFile(e *core.RequestEvent, visit *pageVisit, file *publicFile) error {
	// Called rather than bound: it marks the request, and has nothing to run
	// after it, a handler being the end of the chain.
	if err := apis.SkipSuccessActivityLog().Func(e); err != nil {
		return err
	}
	setPublicCache(e, visit)
	e.Response.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, file.info.ModTime().UnixNano(), file.info.Size()))
	http.ServeContent(e.Response, e.Request, filepath.Base(file.Name()), file.info.ModTime(), file)
	return nil
}

// redirectToFolder sends to the address just asked for with a trailing slash,
// without which the relative links of an index.html would resolve one level too
// high.
//
// The Location is relative to the last segment of the address, so it stays right
// behind a proxy that serves /f/{idOrName}/ as the root of a domain;
// http.Redirect would make it absolute. url.URL writes what a name may hold — a
// space, "?", "#", a colon that would read as a scheme.
func redirectToFolder(e *core.RequestEvent, visit *pageVisit) error {
	escaped := e.Request.URL.EscapedPath()
	last, err := url.PathUnescape(escaped[strings.LastIndexByte(escaped, '/')+1:])
	if err != nil {
		return answerNoFile(e) // unreachable: ServeMux unescaped it before us
	}
	location := url.URL{Path: last + "/", RawQuery: e.Request.URL.RawQuery}
	setPublicCache(e, visit)
	return e.Redirect(http.StatusMovedPermanently, location.String())
}

// setPublicCache lets a browser keep what it receives and ask again every time.
//
// The redirect needs it as much as a file does: a browser keeps a bare 301 for
// good, and /f/{idOrName} would go on redirecting after the function was given a
// script. On a protected page no shared cache may keep anything.
func setPublicCache(e *core.RequestEvent, visit *pageVisit) {
	policy := "no-cache"
	if visit.user != "" {
		policy = "private, no-cache"
	}
	e.Response.Header().Set("Cache-Control", policy)
}

// isServerFault tells a shortage of ours from everything else that keeps a file
// from opening. The rest is a 404, whatever the reason; under a shortage of
// descriptors a 404 would be a lie.
func isServerFault(err error) bool {
	for _, fault := range []syscall.Errno{syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM, syscall.EIO} {
		if errors.Is(err, fault) {
			return true
		}
	}
	return false
}

// answerNoFile is the 404 of a file, the same body as an absent page.
func answerNoFile(e *core.RequestEvent) error {
	return e.JSON(http.StatusNotFound, map[string]string{"error": "not found"})
}

// answerFileFault logs a fault of ours and answers it with a fixed body.
func answerFileFault(e *core.RequestEvent, visit *pageVisit, rel string, err error) error {
	e.App.Logger().Error("faasbox route: failed to open a public file",
		"functionId", visit.page.Id, "path", rel, "error", err)
	return e.JSON(http.StatusInternalServerError, map[string]string{"error": "cannot read the file"})
}
