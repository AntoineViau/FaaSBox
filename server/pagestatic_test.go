package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
	"golang.org/x/crypto/bcrypt"
)

// --- Fixtures ---

// testSite is one published function with a public/ folder, behind the router
// main.go would build. Many requests are played against one instance, which is
// what a browser does.
type testSite struct {
	app     *tests.TestApp
	root    string // the functions directory
	dir     string // the directory of the function
	fn      *core.Record
	handler http.Handler
}

// siteIndex is public/index.html in every fixture that has one.
const siteIndex = "<!doctype html><title>site</title>"

// newTestSite publishes the function "page" with this script — "" for a site
// and nothing else — and these files, relative to its directory.
func newTestSite(t testing.TB, script string, files map[string]string) *testSite {
	t.Helper()
	app, root, fn := pagesApp(t, script)
	s := &testSite{app: app, root: root, dir: filepath.Join(root, fn.Id), fn: fn}
	for path, content := range files {
		s.write(t, path, content)
	}
	s.handler = pagesHandler(t, app, root, pagesTestConfig, false)
	return s
}

// pagesHandler builds the router of an instance, as the scenarios do.
func pagesHandler(t testing.TB, app *tests.TestApp, root string, cfg pagesConfig, showcase bool) http.Handler {
	t.Helper()
	router, err := apis.NewRouter(app)
	if err != nil {
		t.Fatal(err)
	}
	event := &core.ServeEvent{App: app, Router: router}
	wirePages(app, event, root, cfg, showcase)
	mux, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	return mux
}

// write puts a file in the directory of the function, folders included.
func (s *testSite) write(t testing.TB, path, content string) {
	t.Helper()
	full := filepath.Join(s.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// link plants a link in the directory of the function, as its code could.
func (s *testSite) link(t testing.TB, target, path string) {
	t.Helper()
	full := filepath.Join(s.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

// ask plays one request. A path that starts with "/" is asked on the pages
// host; headers come in pairs.
func (s *testSite) ask(method, target string, headers ...string) *httptest.ResponseRecorder {
	if strings.HasPrefix(target, "/") {
		target = pageURL(target)
	}
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res := httptest.NewRecorder()
	s.handler.ServeHTTP(res, req)
	return res
}

// wantStatus checks a status and shows the body when it is another one.
func wantStatus(t testing.TB, label string, res *httptest.ResponseRecorder, want int) {
	t.Helper()
	if res.Code != want {
		t.Errorf("%s: status = %d, want %d (body %.200q)", label, res.Code, want, res.Body.String())
	}
}

// wantHeader checks one header of a response.
func wantHeader(t testing.TB, label string, res *httptest.ResponseRecorder, name, want string) {
	t.Helper()
	if got := res.Header().Get(name); got != want {
		t.Errorf("%s: %s = %q, want %q", label, name, got, want)
	}
}

// wantNoRun checks that the function never ran.
func (s *testSite) wantNoRun(t testing.TB) {
	t.Helper()
	if n := countExecutionLogs(t, s.app, "page"); n != 0 {
		t.Errorf("execution logs = %d, want none: a file runs nothing", n)
	}
}

// takeEverySlot fills the semaphore for the duration of a test.
func takeEverySlot(t testing.TB) {
	t.Helper()
	for range cap(sem) {
		sem <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(sem) {
			<-sem
		}
	})
}

// --- Addresses ---

func TestSite_ServesPublic(t *testing.T) {
	css := "body { color: #123 }\n/* \u00e9 */\x00"
	s := newTestSite(t, ranPageScript, map[string]string{
		"public/index.html":               siteIndex,
		"public/css/site.css":             css,
		"public/blog/index.html":          "<h1>blog</h1>",
		"public/.well-known/security.txt": "Contact: mailto:a@example.com",
		"public/my file #1.txt":           "spaced",
		"public/index.ts":                 "an ordinary file down here",
	})

	// With every slot taken: not one of these needs one.
	takeEverySlot(t)
	for _, tc := range []struct{ path, body, contentType string }{
		{"/f/page/", siteIndex, "text/html; charset=utf-8"},
		{"/f/" + s.fn.Id + "/", siteIndex, "text/html; charset=utf-8"},
		{"/f/page/index.html", siteIndex, "text/html; charset=utf-8"},
		{"/f/page/css/site.css", css, "text/css; charset=utf-8"},
		{"/f/" + s.fn.Id + "/css/site.css", css, "text/css; charset=utf-8"},
		{"/f/page/blog/", "<h1>blog</h1>", "text/html; charset=utf-8"},
		{"/f/page/.well-known/security.txt", "Contact: mailto:a@example.com", "text/plain; charset=utf-8"},
		{"/f/page/my%20file%20%231.txt", "spaced", "text/plain; charset=utf-8"},
	} {
		res := s.ask(http.MethodGet, tc.path)
		wantStatus(t, tc.path, res, 200)
		if got := res.Body.String(); got != tc.body {
			t.Errorf("%s: body = %q, want %q", tc.path, got, tc.body)
		}
		wantHeader(t, tc.path, res, "Content-Type", tc.contentType)
		wantHeader(t, tc.path, res, "Content-Length", fmt.Sprint(len(tc.body)))
		wantHeader(t, tc.path, res, "Cache-Control", "no-cache")
		wantHeader(t, tc.path, res, "X-Frame-Options", "SAMEORIGIN")
		if res.Header().Get("Last-Modified") == "" || !strings.HasPrefix(res.Header().Get("ETag"), `"`) {
			t.Errorf("%s: Last-Modified = %q, ETag = %q, want both, the ETag strong",
				tc.path, res.Header().Get("Last-Modified"), res.Header().Get("ETag"))
		}

		head := s.ask(http.MethodHead, tc.path)
		wantStatus(t, "HEAD "+tc.path, head, 200)
		if head.Body.Len() != 0 {
			t.Errorf("HEAD %s carries a body: %q", tc.path, head.Body.String())
		}
		for _, name := range []string{"Content-Type", "Content-Length", "Cache-Control", "ETag", "Last-Modified"} {
			wantHeader(t, "HEAD "+tc.path, head, name, res.Header().Get(name))
		}
	}
	s.wantNoRun(t)
}

// TestSite_AbsentIsA404 covers what is not there: the function answers for none
// of it, whatever the method below the root.
func TestSite_AbsentIsA404(t *testing.T) {
	s := newTestSite(t, ranPageScript, map[string]string{
		"public/index.html":            siteIndex,
		"public/site.css":              "x",
		"public/empty/readme.txt":      "a folder without an index",
		"public/odd/index.html/in.txt": "a folder named index.html",
	})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/f/page/absent"},
		{http.MethodHead, "/f/page/absent"},
		{http.MethodGet, "/f/page/absent/"},
		{http.MethodGet, "/f/page/empty/"},
		{http.MethodGet, "/f/page/odd/"},
		{http.MethodGet, "/f/page/site.css/"},
		{http.MethodGet, "/f/page/site.css/deeper"},
		{http.MethodPost, "/f/page/site.css"},
		{http.MethodPut, "/f/page/site.css"},
		{http.MethodPatch, "/f/page/site.css"},
		{http.MethodDelete, "/f/page/site.css"},
	} {
		label := tc.method + " " + tc.path
		res := s.ask(tc.method, tc.path)
		wantStatus(t, label, res, 404)
		if body := res.Body.String(); !strings.Contains(body, `"error":"not found"`) || strings.Contains(body, "readme") {
			t.Errorf("%s: body = %q", label, body)
		}
	}
	s.wantNoRun(t)
}

// TestSite_RootFallsBackToTheFunction covers /f/{name}/ when there is no index
// to serve: the function answers, with the path as it was asked.
func TestSite_RootFallsBackToTheFunction(t *testing.T) {
	s := newTestSite(t, echoPageScript, map[string]string{"public/site.css": "x"})
	res := s.ask(http.MethodGet, "/f/page/")
	wantStatus(t, "GET /f/page/", res, 200)
	if body := res.Body.String(); !strings.Contains(body, `"path":"/f/page/"`) || !strings.Contains(body, `"method":"GET"`) {
		t.Errorf("body = %s, want the envelope with the path as asked", body)
	}
}

// TestSite_WithAScript covers a function carrying both: a reader gets the site
// with and without the trailing slash, and nothing runs for it.
func TestSite_WithAScript(t *testing.T) {
	s := newTestSite(t, echoPageScript, map[string]string{"public/index.html": siteIndex})
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		res := s.ask(method, "/f/page?x=1")
		wantStatus(t, method+" without the slash", res, 301)
		wantHeader(t, method+" without the slash", res, "Location", "page/?x=1")
		wantHeader(t, method+" without the slash", res, "Cache-Control", "no-cache")
		wantStatus(t, method+" with the slash", s.ask(method, "/f/page/"), 200)
	}
	if body := s.ask(http.MethodGet, "/f/page/").Body.String(); body != siteIndex {
		t.Errorf("body = %q, want public/index.html", body)
	}
	s.wantNoRun(t)

	// The site leaves: the function answers its readers at once, at both.
	if err := os.Remove(filepath.Join(s.dir, "public", "index.html")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/f/page", "/f/page/"} {
		res := s.ask(http.MethodGet, path)
		wantStatus(t, path+" without a site", res, 200)
		if body := res.Body.String(); !strings.Contains(body, `"path":"`+path+`"`) {
			t.Errorf("%s without a site: body = %s, want the envelope", path, body)
		}
	}
}

// TestSite_WritesReachTheFunction covers the other methods of a function
// carrying both a script and a site: they run it at either address, and are
// never redirected, which would lose their body.
func TestSite_WritesReachTheFunction(t *testing.T) {
	s := newTestSite(t, echoPageScript, map[string]string{"public/index.html": siteIndex})
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/f/page"},
		{http.MethodPut, "/f/page"},
		{http.MethodPatch, "/f/page"},
		{http.MethodDelete, "/f/page"},
		{http.MethodPost, "/f/page/"},
		{http.MethodPut, "/f/page/"},
		{http.MethodPatch, "/f/page/"},
		{http.MethodDelete, "/f/page/"},
	} {
		label := tc.method + " " + tc.path
		res := s.ask(tc.method, tc.path)
		wantStatus(t, label, res, 200)
		if body := res.Body.String(); !strings.Contains(body, `"method":"`+tc.method+`"`) || !strings.Contains(body, `"path":"`+tc.path+`"`) {
			t.Errorf("%s: body = %s, want the envelope", label, body)
		}
	}
}

// TestSite_FolderWithoutSlashRedirects covers the relative Location, and the
// names that would break it: a colon reads as a scheme, "?" and "#" end a path.
func TestSite_FolderWithoutSlashRedirects(t *testing.T) {
	s := newTestSite(t, "", map[string]string{
		"public/blog/index.html":      "x",
		"public/blog/deep/index.html": "x",
		"public/a:b/index.html":       "x",
		"public/why? #1/index.html":   "x",
		"public/empty/readme.txt":     "x",
	})
	for path, location := range map[string]string{
		"/f/page/blog":             "blog/",
		"/f/page/blog?x=1":         "blog/?x=1",
		"/f/page/blog/deep?a=%20b": "deep/?a=%20b",
		"/f/page/blog%2Fdeep":      "blog/deep/",
		"/f/page/a:b":              "./a:b/",
		"/f/page/why%3F%20%231":    "why%3F%20%231/",
		"/f/page/empty":            "empty/",
	} {
		res := s.ask(http.MethodGet, path)
		wantStatus(t, path, res, 301)
		wantHeader(t, path, res, "Location", location)
		wantHeader(t, path, res, "Cache-Control", "no-cache")
	}
	s.wantNoRun(t)
}

// --- A function whose script is disabled ---

// TestSite_ScriptDisabled covers a site: the script is disabled, so the route
// serves public/ and has nothing to run for what public/ does not answer.
func TestSite_ScriptDisabled(t *testing.T) {
	s := newTestSite(t, "", map[string]string{"public/index.html": siteIndex, "public/site.css": "x"})

	wantStatus(t, "its site", s.ask(http.MethodGet, "/f/page/"), 200)
	wantStatus(t, "its files", s.ask(http.MethodGet, "/f/page/site.css"), 200)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		res := s.ask(method, "/f/page?x=1")
		wantStatus(t, method+" without the slash", res, 301)
		wantHeader(t, method+" without the slash", res, "Location", "page/?x=1")
		wantHeader(t, method+" without the slash", res, "Cache-Control", "no-cache")
	}
	byId := s.ask(http.MethodGet, "/f/"+s.fn.Id)
	wantHeader(t, "by id", byId, "Location", s.fn.Id+"/")

	wantStatus(t, "a write has nothing to run", s.ask(http.MethodPost, "/f/page"), 404)

	if err := os.Remove(filepath.Join(s.dir, "public", "index.html")); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "no index: nothing to redirect to", s.ask(http.MethodGet, "/f/page"), 404)
	wantStatus(t, "no index: nothing at the root", s.ask(http.MethodGet, "/f/page/"), 404)

	// The script is enabled again, with code in it: the function answers, at once.
	saveTestFunction(t, s.app, s.root, "page", ranPageScript, "")
	res := s.ask(http.MethodGet, "/f/page")
	wantStatus(t, "with a script", res, 200)
	if !strings.Contains(res.Body.String(), "page-ran") {
		t.Errorf("body = %q, want the function's page", res.Body.String())
	}
}

// TestSite_DisabledScriptRunsNothing covers the switch on a function that still
// stores code: the record keeps it, and the route runs none of it.
func TestSite_DisabledScriptRunsNothing(t *testing.T) {
	s := newTestSite(t, ranPageScript, nil)
	storeTestFunction(t, s.app, s.root, "", "page", ranPageScript, "", true)

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		wantStatus(t, method+" with the script disabled", s.ask(method, "/f/page"), 404)
	}
	s.wantNoRun(t)
}

// --- The gate and the publication ---

func TestSite_ClosedOffThePagesHost(t *testing.T) {
	s := newTestSite(t, ranPageScript, map[string]string{"public/index.html": siteIndex, "public/site.css": "secret-css"})
	for _, path := range []string{"/f/page/site.css", "/f/page/", "/%66/page/site.css"} {
		res := s.ask(http.MethodGet, "http://faas.test"+path)
		wantStatus(t, path+" on the main host", res, 404)
		if body := res.Body.String(); strings.Contains(body, "spa") || strings.Contains(body, "secret") {
			t.Errorf("%s on the main host: body = %q", path, body)
		}
	}

	s.handler = pagesHandler(t, s.app, s.root, noPages, false)
	for _, host := range []string{"http://faas.test", "http://" + pagesTestHost} {
		res := s.ask(http.MethodGet, host+"/f/page/site.css")
		wantStatus(t, host+" without pages", res, 404)
		if strings.Contains(res.Body.String(), "spa") {
			t.Errorf("%s without pages: the editor answered", host)
		}
	}
}

func TestSite_UnpublishedIsAbsent(t *testing.T) {
	s := newTestSite(t, "", map[string]string{"public/index.html": siteIndex, "public/site.css": "x"})
	route, err := s.app.FindFirstRecordByData(faasboxTriggersCollection, "function", s.fn.Id)
	if err != nil {
		t.Fatal(err)
	}
	route.Set("active", false)
	if err := s.app.Save(route); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/f/page", "/f/page/", "/f/page/site.css", "/f/absent/site.css"} {
		wantStatus(t, path, s.ask(http.MethodGet, path), 404)
	}
}

// --- Confinement ---

func TestSite_NeverLeavesPublic(t *testing.T) {
	const secret = "secret-script"
	s := newTestSite(t, "// "+secret, map[string]string{
		"public/index.html":          siteIndex,
		"public/site.css":            "x",
		"public/.env":                secret,
		"public/.git/config":         secret,
		"public/sub/.hidden":         secret,
		"public/sub/.well-known/x":   secret,
		"public/.well-known/.secret": secret,
		"data.csv":                   secret,
	})
	s.link(t, "../index.ts", "public/script.txt")
	s.link(t, "..", "public/up")
	s.link(t, filepath.Join(s.dir, "index.ts"), "public/absolute.txt")
	s.link(t, "nowhere", "public/dangling")
	if err := syscall.Mkfifo(filepath.Join(s.dir, "public", "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"/f/page/%2e%2e/index.ts", "/f/page/..%2findex.ts", "/f/page/..%2Fdata.csv",
		"/f/page/sub/..%2f..%2findex.ts", "/f/page/%2Fetc%2Fpasswd", "/f/page/%2e", "/f/page/%2e/",
		"/f/page/script.txt", "/f/page/up/index.ts", "/f/page/up/", "/f/page/absolute.txt", "/f/page/dangling",
		"/f/page/.env", "/f/page/.git/config", "/f/page/.git", "/f/page/sub/.hidden",
		"/f/page/sub/.well-known/x", "/f/page/.well-known/.secret",
		"/f/page/a%00b", "/f/page/site.css%00", "/f/page/%FF%FE",
		"/f/page/index.ts", "/f/page/data.csv",
		"/f/page/" + strings.Repeat("a", 300),
		"/f/page/fifo",
	} {
		res := askWithin(t, s, path)
		if res == nil {
			continue
		}
		wantStatus(t, path, res, 404)
		if strings.Contains(res.Body.String(), secret) {
			t.Errorf("%s leaked a file outside what is served", path)
		}
	}

	// A link that stays inside is followed: the folder is the user's.
	s.link(t, "site.css", "public/alias.css")
	wantStatus(t, "a link inside public/", s.ask(http.MethodGet, "/f/page/alias.css"), 200)
}

// TestSite_PublicMustBeAPlainDirectory covers public/ itself: an os.Root would
// follow a link to "." and serve the script, and opening a FIFO would hold the
// request for ever.
func TestSite_PublicMustBeAPlainDirectory(t *testing.T) {
	for name, plant := range map[string]func(*testSite, string) error{
		"a link to the function's folder": func(_ *testSite, path string) error { return os.Symlink(".", path) },
		"a link to a folder beside it": func(s *testSite, path string) error {
			if err := os.Mkdir(filepath.Join(s.dir, "dist"), 0o755); err != nil {
				return err
			}
			s.write(t, "dist/index.ts", "secret-script")
			return os.Symlink("dist", path)
		},
		"a FIFO": func(_ *testSite, path string) error { return syscall.Mkfifo(path, 0o644) },
		"a file": func(_ *testSite, path string) error { return os.WriteFile(path, nil, 0o644) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestSite(t, "// secret-script", nil)
			if err := plant(s, filepath.Join(s.dir, "public")); err != nil {
				t.Fatal(err)
			}
			if res := askWithin(t, s, "/f/page/index.ts"); res != nil {
				wantStatus(t, "index.ts", res, 404)
				if strings.Contains(res.Body.String(), "secret") {
					t.Error("the script was served")
				}
			}
		})
	}
}

// askWithin is ask for a request that must not hang; nil when it did.
func askWithin(t testing.TB, s *testSite, path string) *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- s.ask(http.MethodGet, path) }()
	select {
	case res := <-done:
		return res
	case <-time.After(5 * time.Second):
		t.Errorf("%s: no answer after 5s, the request is held", path)
		return nil
	}
}

// TestSite_UploadInProgressIsNotServed covers the temporary an upload leaves
// beside its target for as long as it lasts.
func TestSite_UploadInProgressIsNotServed(t *testing.T) {
	s := newTestSite(t, "", map[string]string{"public/site.css": "x"})
	dir, err := openFunctionFolder(s.root, s.fn.Id, publicDir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	name, file, err := createUploadTemp(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := os.Stat(filepath.Join(s.dir, "public", name)); err != nil {
		t.Fatalf("the temporary is not beside its target: %v", err)
	}
	wantStatus(t, "the temporary", s.ask(http.MethodGet, "/f/page/"+name), 404)
}

// TestSite_RequestLogKeepsAllButTheFiles covers PocketBase's own log: a file
// served leaves no line, and everything else does — a path that is not there, a
// run of the function at the root, and above all a refused sign-in, which no
// limiter bounds.
func TestSite_RequestLogKeepsAllButTheFiles(t *testing.T) {
	s := newTestSite(t, ranPageScript, map[string]string{"public/site.css": "x"})
	enableServerLogs(t, s.app)

	etag := s.ask(http.MethodGet, "/f/page/site.css?served").Header().Get("ETag")
	wantStatus(t, "unchanged", s.ask(http.MethodGet, "/f/page/site.css?unchanged", "If-None-Match", etag), 304)
	wantStatus(t, "HEAD", s.ask(http.MethodHead, "/f/page/site.css?head"), 200)
	wantStatus(t, "absent", s.ask(http.MethodGet, "/f/page/absent"), 404)
	wantStatus(t, "the function at the root", s.ask(http.MethodGet, "/f/page/"), 200)
	mustSetPageAccount(t, s.app, s.fn.Id, pageUser, pagePassword)
	wantStatus(t, "signed in", s.ask(http.MethodGet, "/f/page/site.css?signed-in", "Authorization", basicAuth(pageUser, pagePassword)), 200)
	wantStatus(t, "refused", s.ask(http.MethodGet, "/f/page/site.css?refused", "Authorization", basicAuth(pageUser, "wrong")), 401)

	want := []string{"GET /f/page/", "GET /f/page/absent", "GET /f/page/site.css?refused"}
	var got []string
	// PocketBase writes the line from a goroutine of its own.
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		got = nil
		for _, message := range serverLogMessages(t, s.app) {
			if strings.Contains(message, " /f/page/") {
				got = append(got, message)
			}
		}
		if len(got) >= len(want) {
			break
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the request log holds %q, want %q", got, want)
	}
}

// --- Cache ---

func TestSite_ConditionalAndRangeRequests(t *testing.T) {
	s := newTestSite(t, "", map[string]string{"public/site.css": "0123456789"})
	const path = "/f/page/site.css"
	first := s.ask(http.MethodGet, path)
	etag, modified := first.Header().Get("ETag"), first.Header().Get("Last-Modified")

	same := s.ask(http.MethodGet, path, "If-None-Match", etag)
	wantStatus(t, "unchanged", same, 304)
	if same.Body.Len() != 0 {
		t.Errorf("a 304 carries a body: %q", same.Body.String())
	}

	part := s.ask(http.MethodGet, path, "Range", "bytes=2-4")
	wantStatus(t, "a range", part, 206)
	if part.Body.String() != "234" {
		t.Errorf("range = %q, want 234", part.Body.String())
	}

	// Replaced by a file of the same size and an older date, as an archive
	// unpacked by the function would: both headers are what a browser sends.
	s.write(t, "public/site.css", "9876543210")
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(filepath.Join(s.dir, "public", "site.css"), old, old); err != nil {
		t.Fatal(err)
	}
	replaced := s.ask(http.MethodGet, path, "If-None-Match", etag, "If-Modified-Since", modified)
	wantStatus(t, "replaced by an older file", replaced, 200)
	if replaced.Body.String() != "9876543210" {
		t.Errorf("body = %q, want the new content", replaced.Body.String())
	}
}

// TestIsServerFault covers the line between a 404 and a 500: an absence, a
// refusal and a missing right are the first, a shortage of ours the second.
func TestIsServerFault(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM, syscall.EIO} {
		if !isServerFault(&os.PathError{Op: "openat", Path: "x", Err: errno}) {
			t.Errorf("%v is not a fault of ours", errno)
		}
	}
	for _, err := range []error{nil, errFileNotFound, errFolderNotPlain, errNotARegularFile, os.ErrNotExist,
		&os.PathError{Op: "openat", Path: "x", Err: syscall.EACCES}, errors.New("path escapes from parent")} {
		if isServerFault(err) {
			t.Errorf("%v is a fault of ours", err)
		}
	}
}

// --- A protected site ---

// countComparisons counts the bcrypt comparisons made until the test ends.
func countComparisons(t testing.TB) *int {
	t.Helper()
	count := 0
	previous := comparePassword
	comparePassword = func(hash, pass []byte) error {
		count++
		return bcrypt.CompareHashAndPassword(hash, pass)
	}
	t.Cleanup(func() { comparePassword = previous })
	return &count
}

func TestProtectedSite(t *testing.T) {
	s := newTestSite(t, "", map[string]string{
		"public/index.html":      siteIndex,
		"public/site.css":        "x",
		"public/blog/index.html": "x",
	})
	mustSetPageAccount(t, s.app, s.fn.Id, pageUser, pagePassword)
	signedIn := basicAuth(pageUser, pagePassword)

	// The same 401 whether the path exists or not, and no redirection either:
	// what is there is not the visitor's business yet.
	for _, path := range []string{"/f/page/", "/f/page/site.css", "/f/page/absent", "/f/page/.env", "/f/page/blog", "/f/page?x=1"} {
		for _, auth := range []string{"", basicAuth(pageUser, "wrong")} {
			res := s.ask(http.MethodGet, path, "Authorization", auth)
			wantStatus(t, path+" signed out", res, 401)
			wantHeader(t, path+" signed out", res, "WWW-Authenticate", `Basic realm="page", charset="UTF-8"`)
			wantHeader(t, path+" signed out", res, "Location", "")
		}
	}

	for path, status := range map[string]int{
		"/f/page/": 200, "/f/page/site.css": 200, "/f/page/blog": 301, "/f/page": 301,
	} {
		res := s.ask(http.MethodGet, path, "Authorization", signedIn)
		wantStatus(t, path+" signed in", res, status)
		wantHeader(t, path+" signed in", res, "Cache-Control", "private, no-cache")
	}
	wantStatus(t, "absent, signed in", s.ask(http.MethodGet, "/f/page/absent", "Authorization", signedIn), 404)
}

// TestProtectedSite_WithAScript covers the redirection of a function carrying a
// script: the visitor is checked before it, and nothing runs either way.
func TestProtectedSite_WithAScript(t *testing.T) {
	s := newTestSite(t, ranPageScript, map[string]string{"public/index.html": siteIndex})
	mustSetPageAccount(t, s.app, s.fn.Id, pageUser, pagePassword)

	signedOut := s.ask(http.MethodGet, "/f/page")
	wantStatus(t, "signed out", signedOut, 401)
	wantHeader(t, "signed out", signedOut, "Location", "")

	signedIn := s.ask(http.MethodGet, "/f/page", "Authorization", basicAuth(pageUser, pagePassword))
	wantStatus(t, "signed in", signedIn, 301)
	wantHeader(t, "signed in", signedIn, "Location", "page/")
	wantHeader(t, "signed in", signedIn, "Cache-Control", "private, no-cache")
	s.wantNoRun(t)
}

// TestProtectedSite_PaysBcryptOnce covers the cost of a visit, and what must
// still take effect at once behind the remembered login.
func TestProtectedSite_PaysBcryptOnce(t *testing.T) {
	s := newTestSite(t, "", map[string]string{"public/site.css": "x"})
	mustSetPageAccount(t, s.app, s.fn.Id, pageUser, pagePassword)
	mustSetPageAccount(t, s.app, s.fn.Id, "bob", "another-password")
	count := countComparisons(t)

	expect := func(label, user, pass string, status, comparisons int) {
		t.Helper()
		before := *count
		res := s.ask(http.MethodGet, "/f/page/site.css", "Authorization", basicAuth(user, pass))
		wantStatus(t, label, res, status)
		if got := *count - before; got != comparisons {
			t.Errorf("%s: %d bcrypt comparison(s), want %d", label, got, comparisons)
		}
	}

	expect("first request", pageUser, pagePassword, 200, 1)
	expect("second request", pageUser, pagePassword, 200, 0)
	for range 2 {
		expect("a wrong password", pageUser, "wrong", 401, 1)
		expect("an unknown name", "mallory", pagePassword, 401, 1)
	}

	mustSetPageAccount(t, s.app, s.fn.Id, pageUser, "renewed")
	expect("the replaced password", pageUser, pagePassword, 401, 1)
	expect("the new one", pageUser, "renewed", 200, 1)

	if err := deletePageAccount(s.app, unrestricted, s.fn.Id, pageUser); err != nil {
		t.Fatal(err)
	}
	expect("a deleted account", pageUser, "renewed", 401, 1)
	expect("the one that is left", "bob", "another-password", 200, 1)
}

// --- On a showcase ---

func TestShowcaseSite(t *testing.T) {
	s := newTestSite(t, "", map[string]string{"public/index.html": siteIndex, "public/site.css": "x"})
	s.handler = pagesHandler(t, s.app, s.root, pagesTestConfig, true)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		wantStatus(t, method+" a file", s.ask(method, "/f/page/site.css"), 200)
		wantStatus(t, method+" the root", s.ask(method, "/f/page/"), 200)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		res := s.ask(method, "http://faas.test/api/faasbox/functions/page/files/content?path=public/site.css&overwrite=1",
			"Authorization", superuserToken)
		wantStatus(t, method+" under public/", res, 403)
		if !strings.Contains(res.Body.String(), refusalBody) {
			t.Errorf("%s: body = %s, want the demo refusal", method, res.Body.String())
		}
	}
	if got, err := os.ReadFile(filepath.Join(s.dir, "public", "site.css")); err != nil || string(got) != "x" {
		t.Errorf("the file was touched: %q, %v", got, err)
	}
}
