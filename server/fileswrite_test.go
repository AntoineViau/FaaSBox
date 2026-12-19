package main

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

// filesWorld is the browsing fixture laid out for one test, on an app of its
// own: the writing tests change the disk, and a shared fixture would let one
// scenario see what another wrote.
type filesWorld struct {
	app  *tests.TestApp
	root string // the functions directory
	dir  string // the directory of the "app" function
}

func newFilesWorld(t testing.TB) filesWorld {
	t.Helper()
	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Cleanup)
	setupFaaSCollections(t, app)
	registerFilesFixtureFunctions(t, app)
	root := setupFilesFixture(t)
	return filesWorld{app: app, root: root, dir: filepath.Join(root, filesFixtureId)}
}

// scenario wires a request onto the world, with the routes main.go mounts.
func (w filesWorld) scenario(s tests.ApiScenario) tests.ApiScenario {
	s.TestAppFactory = func(testing.TB) *tests.TestApp { return w.app }
	s.DisableTestAppCleanup = true
	s.BeforeTestFunc = func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
		registerFaaSRoutes(app, e, w.root)
	}
	return s
}

// run plays one request against the world.
func (w filesWorld) run(t *testing.T, s tests.ApiScenario) {
	t.Helper()
	scenario := w.scenario(s)
	scenario.Test(t)
}

// read returns what a file of the "app" directory holds, or fails the test.
func (w filesWorld) read(t testing.TB, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(w.dir, name))
	if err != nil {
		t.Fatalf("cannot read %s: %v", name, err)
	}
	return string(content)
}

// assertNoTemporary fails the test if an upload left its temporary behind.
func (w filesWorld) assertNoTemporary(t testing.TB) {
	t.Helper()
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), uploadTempPrefix) {
			t.Errorf("an upload temporary was left behind: %s", entry.Name())
		}
	}
}

// withMaxUploadSize sets the upload cap for the duration of a test.
func withMaxUploadSize(t testing.TB, n int) {
	t.Helper()
	previous := maxUploadSize
	maxUploadSize = n
	t.Cleanup(func() { maxUploadSize = previous })
}

var superuserHeaders = map[string]string{"Authorization": superuserToken}

// uploadURL is the upload route of the fixture function for a raw query.
func uploadURL(query string) string {
	return "/api/faasbox/functions/app/files/content?" + query
}

func TestCheckFilePath(t *testing.T) {
	cases := []struct {
		name string
		want error
	}{
		{"data.csv", nil},
		{"model_v2.bin", nil},
		// The folder is the user's: no rule on the shape of a name.
		{".env", nil},
		{"data.db-wal", nil},
		{"data.db-journal", nil},
		{"my file.csv", nil},
		{"données.csv", nil},
		{`quote".csv`, nil},
		{`back\slash.txt`, nil},
		{"line\nbreak", nil},
		{strings.Repeat("a", 255), nil},
		// Only what a file name cannot be.
		{"", errMissingPath},
		// Below the root, public/ and nothing else.
		{"public", nil},
		{"public/site.css", nil},
		{"public/css/site.css", nil},
		{"public/my folder/été.txt", nil},
		{"public/.well-known/security.txt", nil},
		{"a/b.csv", errSubdirectories},
		{"Public/site.css", errSubdirectories},
		{"/public/site.css", errSubdirectories},
		{"./public/site.css", errSubdirectories},
		{"node_modules/x/index.js", errSubdirectories},
		// The managed names are the root's: below, they are ordinary files.
		{"public/index.ts", nil},
		{"public/package.json", nil},
		{"public/node_modules/x", nil},
		// Refused, never cleaned.
		{"public/../index.ts", errInvalidFileName},
		{"public/./site.css", errInvalidFileName},
		{"public//site.css", errInvalidFileName},
		{"public/", errInvalidFileName},
		{"public/css/", errInvalidFileName},
		{"public/nul\x00byte", errInvalidFileName},
		{"public/\xff", errInvalidFileName},
		{"public/" + strings.Repeat("a", 256) + "/x", errInvalidFileName},
		{"public/.faasbox-x", errReservedName},
		{"public/.FaaSBox-x/site.css", errReservedName},
		{".", errInvalidFileName},
		{"..", errInvalidFileName},
		{"nul\x00byte", errInvalidFileName},
		{"\xff\xfe", errInvalidFileName},
		{strings.Repeat("a", 256), errInvalidFileName},
		{"index.ts", errReservedName},
		{"package.json", errReservedName},
		{"bun.lock", errReservedName},
		{"node_modules", errReservedName},
		{"Index.TS", errReservedName},
		{"Package.JSON", errReservedName},
		{".faasbox-upload-1234", errReservedName},
		{".FAASBOX-deps", errReservedName},
	}
	for _, tc := range cases {
		if got := checkFilePath(tc.name); !errors.Is(got, tc.want) {
			t.Errorf("checkFilePath(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestOpenFunctionDirRefusesALinkedDirectory covers the one escape the name
// rule cannot: the function replacing its own directory with a link. Pointing
// out of the functions directory or at a sibling, the write is refused and the
// target is left alone.
func TestOpenFunctionDirRefusesALinkedDirectory(t *testing.T) {
	for _, target := range []string{"outside", "sibling"} {
		t.Run(target, func(t *testing.T) {
			base := t.TempDir()
			functions := filepath.Join(base, "functions")
			pointed := filepath.Join(base, "elsewhere")
			if target == "sibling" {
				pointed = filepath.Join(functions, "sibling")
			}
			if err := os.MkdirAll(pointed, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(functions, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(pointed, filepath.Join(functions, "victim")); err != nil {
				t.Fatal(err)
			}

			dir, err := openFunctionDir(functions, "victim", true)
			if dir != nil {
				dir.Close()
			}
			if !errors.Is(err, errFunctionDirNotPlain) {
				t.Fatalf("openFunctionDir() = %v, want %v", err, errFunctionDirNotPlain)
			}
			if entries, _ := os.ReadDir(pointed); len(entries) != 0 {
				t.Errorf("something was written where the link points: %v", entries)
			}
		})
	}
}

// TestFileOperationsWeighTheScope covers the scope as a parameter: called with
// no request in sight, each of the four operations refuses a function the scope
// does not name.
func TestFileOperationsWeighTheScope(t *testing.T) {
	w := newFilesWorld(t)
	other := []string{"someotherfunct1"}

	if _, err := listFunctionFiles(w.app, w.root, other, "app", ""); !errors.Is(err, errScopeRestricted) {
		t.Errorf("listFunctionFiles() = %v, want a scope refusal", err)
	}
	if _, err := readFunctionFile(w.app, w.root, other, "app", "index.ts"); !errors.Is(err, errScopeRestricted) {
		t.Errorf("readFunctionFile() = %v, want a scope refusal", err)
	}
	if _, err := uploadFunctionFile(w.app, w.root, other, "app", "data.csv", strings.NewReader("a"), 1, false); !errors.Is(err, errScopeRestricted) {
		t.Errorf("uploadFunctionFile() = %v, want a scope refusal", err)
	}
	if err := deleteFunctionFile(w.app, w.root, other, "app", "big.txt"); !errors.Is(err, errScopeRestricted) {
		t.Errorf("deleteFunctionFile() = %v, want a scope refusal", err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "data.csv")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused upload wrote its file")
	}
}

// TestListingMarksWhatIsWritable covers the flag the tab and the agents read:
// on the files the writing side accepts, at the root and under public/.
func TestListingMarksWhatIsWritable(t *testing.T) {
	w := newFilesWorld(t)

	root, err := listFunctionFiles(w.app, w.root, nil, "app", "")
	if err != nil {
		t.Fatal(err)
	}
	writable := map[string]bool{}
	for _, entry := range root.Entries {
		writable[entry.Name] = entry.Writable
	}
	for name, want := range map[string]bool{
		"big.txt": true, "binary.bin": true, "evade": true, "inward": true,
		"index.ts": false, "package.json": false, "node_modules": false,
	} {
		if writable[name] != want {
			t.Errorf("%s: writable = %v, want %v", name, writable[name], want)
		}
	}

	nested, err := listFunctionFiles(w.app, w.root, nil, "app", "node_modules")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range nested.Entries {
		if entry.Writable {
			t.Errorf("%s is marked writable in node_modules", entry.Name)
		}
	}
}

// TestListingOfPublic covers the flag below the root, and the two levels it
// must not be wrong about: a folder nobody created, and one reached through a
// link, which reading follows and writing refuses.
func TestListingOfPublic(t *testing.T) {
	w := newFilesWorld(t)
	list := func(rel string) map[string]fileEntry {
		t.Helper()
		listing, err := listFunctionFiles(w.app, w.root, nil, "app", rel)
		if err != nil {
			t.Fatalf("listing %q: %v", rel, err)
		}
		if want := strings.TrimSuffix(rel, "/"); listing.Path != want {
			t.Errorf("listing %q: path = %q, want %q", rel, listing.Path, want)
		}
		entries := map[string]fileEntry{}
		for _, entry := range listing.Entries {
			entries[entry.Name] = entry
		}
		return entries
	}

	if got := list("public"); len(got) != 0 {
		t.Errorf("an absent public/ lists %v, want nothing", got)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "public")); !errors.Is(err, os.ErrNotExist) {
		t.Error("listing public/ created it")
	}
	if _, err := listFunctionFiles(w.app, w.root, nil, "app", "public/css"); !errors.Is(err, errFileNotFound) {
		t.Errorf("an absent folder of public/ = %v, want %v", err, errFileNotFound)
	}

	for _, path := range []string{"public/index.html", "public/css/site.css", "public/css/index.ts", "public/css/.faasbox-upload-1"} {
		if _, err := uploadFunctionFile(w.app, w.root, nil, "app", path, strings.NewReader("x"), -1, false); err != nil && !errors.Is(err, errReservedName) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(w.dir, "public", "css", ".faasbox-upload-1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("css", filepath.Join(w.dir, "public", "alias")); err != nil {
		t.Fatal(err)
	}

	if got := list("public/"); !got["index.html"].Writable || got["css"].Writable {
		t.Errorf("public/ = %+v, want index.html writable and the folder not", got)
	}
	if got := list("public/css"); !got["site.css"].Writable || !got["index.ts"].Writable || got[".faasbox-upload-1"].Writable {
		t.Errorf("public/css = %+v, want the user's files writable, not the server's", got)
	}
	linked := list("public/alias")
	if len(linked) != 3 {
		t.Errorf("a folder behind a link lists %d entries, want the 3 of its target", len(linked))
	}
	for name, entry := range linked {
		if entry.Writable {
			t.Errorf("%s is marked writable behind a link", name)
		}
	}
}

func TestFunctionFileUploadHandler(t *testing.T) {
	t.Run("creates the file, byte for byte", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=data.csv"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader("a,b\n1,2\n\x00\xff"),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"path":"data.csv"`, `"size":10`, `"modified":`, `"replaced":false`},
		})
		if got := w.read(t, "data.csv"); got != "a,b\n1,2\n\x00\xff" {
			t.Errorf("content = %q", got)
		}
		w.assertNoTemporary(t)
	})

	t.Run("creates the directory of a function that has none", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/fresh/files/content?path=seed.json",
			Headers:         superuserHeaders,
			Body:            strings.NewReader(`{}`),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"path":"seed.json"`},
		})
		fresh := functionByName(t, w.app, "fresh")
		if _, err := os.Stat(filepath.Join(w.root, fresh.Id, "seed.json")); err != nil {
			t.Errorf("the file is not in the new directory: %v", err)
		}
	})

	t.Run("an existing name without overwrite is a conflict", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=big.txt"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader("new"),
			ExpectedStatus:  409,
			ExpectedContent: []string{`{"error":"exists"}`},
		})
		if got := w.read(t, "big.txt"); got != strings.Repeat("a", bigFileSize) {
			t.Errorf("the existing file was touched")
		}
		w.assertNoTemporary(t)
	})

	t.Run("overwrite replaces it", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=big.txt&overwrite=1"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader("new"),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"replaced":true`, `"size":3`},
		})
		if got := w.read(t, "big.txt"); got != "new" {
			t.Errorf("content = %q, want the replacement", got)
		}
	})

	// The test the confinement rests on: a link the function planted at the
	// final name is replaced, never followed.
	t.Run("a link at the name is replaced, its target left alone", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=evade&overwrite=1"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader("mine"),
			ExpectedStatus:  200,
			ExpectedContent: []string{`"replaced":true`},
		})
		if got, _ := os.ReadFile(filepath.Join(w.root, "outside.txt")); string(got) != "not yours" {
			t.Errorf("the target of the link was written: %q", got)
		}
		info, err := os.Lstat(filepath.Join(w.dir, "evade"))
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("evade is still a link")
		}
	})

	t.Run("a directory of the function turned into a link is refused", func(t *testing.T) {
		w := newFilesWorld(t)
		elsewhere := t.TempDir()
		if err := os.RemoveAll(w.dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, w.dir); err != nil {
			t.Fatal(err)
		}
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=data.csv"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader("a"),
			ExpectedStatus:  409,
			ExpectedContent: []string{`function directory is not a plain directory`},
		})
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Errorf("something was written where the link points: %v", entries)
		}
	})

	t.Run("a directory at the name is a conflict, even with overwrite", func(t *testing.T) {
		w := newFilesWorld(t)
		if err := os.Mkdir(filepath.Join(w.dir, "assets"), 0o755); err != nil {
			t.Fatal(err)
		}
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=assets&overwrite=1"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader("a"),
			ExpectedStatus:  409,
			ExpectedContent: []string{`{"error":"directory"}`},
		})
	})

	t.Run("a declared size past the cap is refused before the disk", func(t *testing.T) {
		w := newFilesWorld(t)
		withMaxUploadSize(t, 16)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=data.csv"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader(strings.Repeat("x", 32)),
			ExpectedStatus:  413,
			ExpectedContent: []string{`"error":"too large"`, `"limit":16`},
		})
		if _, err := os.Stat(filepath.Join(w.dir, "data.csv")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a refused upload wrote its file")
		}
		w.assertNoTemporary(t)
	})

	t.Run("a body with no declared size is cut at the cap", func(t *testing.T) {
		w := newFilesWorld(t)
		withMaxUploadSize(t, 16)
		w.run(t, tests.ApiScenario{
			Method:  http.MethodPut,
			URL:     uploadURL("path=data.csv"),
			Headers: superuserHeaders,
			// A reader the test request cannot size: the length is unknown.
			Body:            io.MultiReader(strings.NewReader(strings.Repeat("x", 32))),
			ExpectedStatus:  413,
			ExpectedContent: []string{`"limit":16`},
		})
		if _, err := os.Stat(filepath.Join(w.dir, "data.csv")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a refused upload wrote its file")
		}
		w.assertNoTemporary(t)
	})

	// PocketBase caps every body at 32 << 20 bytes. A body past that, under a
	// cap raised above it, passes: the route is unbound from that limit.
	t.Run("PocketBase's body limit does not apply", func(t *testing.T) {
		w := newFilesWorld(t)
		withMaxUploadSize(t, 40<<20)
		size := 32<<20 + 1024
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=large.bin"),
			Headers:         superuserHeaders,
			Body:            strings.NewReader(strings.Repeat("z", size)),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"size":33555456`},
		})
	})

	refusals := []struct {
		name, query, want string
		status            int
	}{
		{"a folder other than public/", "path=sub%2Fdata.csv", `{"error":"subdirectories are only supported under public/"}`, 400},
		{"a way out of public/", "path=public/../index.ts", `{"error":"invalid name"}`, 400},
		{"a file of the server's own, under public/", "path=public/.faasbox-x", `{"error":"reserved name"}`, 400},
		{"a NUL byte", "path=a%00b", `{"error":"invalid name"}`, 400},
		{"the parent", "path=..", `{"error":"invalid name"}`, 400},
		{"the script", "path=index.ts", `{"error":"reserved name"}`, 400},
		{"the manifest, whatever the case", "path=Package.JSON", `{"error":"reserved name"}`, 400},
		{"a file of the server's own", "path=.faasbox-upload-1", `{"error":"reserved name"}`, 400},
		{"no path", "", `{"error":"missing path"}`, 400},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			w := newFilesWorld(t)
			w.run(t, tests.ApiScenario{
				Method:             http.MethodPut,
				URL:                uploadURL(tc.query),
				Headers:            superuserHeaders,
				Body:               strings.NewReader("a"),
				ExpectedStatus:     tc.status,
				ExpectedContent:    []string{tc.want},
				NotExpectedContent: []string{w.root},
			})
			w.assertNoTemporary(t)
		})
	}

	accepted := []string{".env", "data.db-wal", "my%20file.csv", "donn%C3%A9es.csv", "back%5Cslash.txt"}
	for _, name := range accepted {
		t.Run("the user's own business: "+name, func(t *testing.T) {
			w := newFilesWorld(t)
			w.run(t, tests.ApiScenario{
				Method:          http.MethodPut,
				URL:             uploadURL("path=" + name),
				Headers:         superuserHeaders,
				Body:            strings.NewReader("a"),
				ExpectedStatus:  201,
				ExpectedContent: []string{`"replaced":false`},
			})
		})
	}

	t.Run("an unknown function is a 404", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/nope/files/content?path=data.csv",
			Headers:         superuserHeaders,
			Body:            strings.NewReader("a"),
			ExpectedStatus:  404,
			ExpectedContent: []string{`Function not found`},
		})
	})

	t.Run("no credential writes nothing", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=data.csv"),
			Body:            strings.NewReader("a"),
			ExpectedStatus:  401,
			ExpectedContent: []string{`Missing X-API-Key header`},
		})
		if _, err := os.Stat(filepath.Join(w.dir, "data.csv")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("an unauthenticated upload wrote its file")
		}
	})
}

// TestUploadUnderPublic covers the one folder that takes subdirectories: the
// missing ones are created, and the descent follows no link.
func TestUploadUnderPublic(t *testing.T) {
	put := func(t *testing.T, w filesWorld, query string, status int, want string) {
		t.Helper()
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL(query),
			Headers:         superuserHeaders,
			Body:            strings.NewReader("new"),
			ExpectedStatus:  status,
			ExpectedContent: []string{want},
		})
	}

	t.Run("creates the missing folders, then replaces", func(t *testing.T) {
		w := newFilesWorld(t)
		put(t, w, "path=public/css/site.css", 201, `"path":"public/css/site.css"`)
		if got := w.read(t, "public/css/site.css"); got != "new" {
			t.Errorf("content = %q", got)
		}
		put(t, w, "path=public/css/site.css", 409, `{"error":"exists"}`)
		put(t, w, "path=public/css/site.css&overwrite=1", 200, `"replaced":true`)
		put(t, w, "path=public/css&overwrite=1", 409, `{"error":"directory"}`)
		entries, err := os.ReadDir(filepath.Join(w.dir, "public", "css"))
		if err != nil || len(entries) != 1 {
			t.Errorf("public/css holds %v (%v), want the file alone, no temporary", entries, err)
		}
	})

	t.Run("a managed name of the root is an ordinary file there", func(t *testing.T) {
		w := newFilesWorld(t)
		put(t, w, "path=public/index.ts", 201, `"replaced":false`)
		if got := w.read(t, "index.ts"); got != "console.log('{}')" {
			t.Errorf("the script was touched: %q", got)
		}
	})

	// An os.Root follows a link that stays inside it: a rename through the root
	// of the function would have landed on the script.
	t.Run("a link on the way is refused, its target left alone", func(t *testing.T) {
		w := newFilesWorld(t)
		if err := os.Mkdir(filepath.Join(w.dir, "public"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("..", filepath.Join(w.dir, "public", "up")); err != nil {
			t.Fatal(err)
		}
		put(t, w, "path=public/up/index.ts&overwrite=1", 409, `{"error":"parent folder is not a plain directory"}`)
		if got := w.read(t, "index.ts"); got != "console.log('{}')" {
			t.Errorf("the script was overwritten: %q", got)
		}
		if err := deleteFunctionFile(w.app, w.root, nil, "app", "public/up/index.ts"); !errors.Is(err, errFolderNotPlain) {
			t.Errorf("deleteFunctionFile() = %v, want %v", err, errFolderNotPlain)
		}
		w.read(t, "index.ts")
		w.assertNoTemporary(t)
	})

	t.Run("public/ itself being a link is refused", func(t *testing.T) {
		w := newFilesWorld(t)
		if err := os.Symlink(".", filepath.Join(w.dir, "public")); err != nil {
			t.Fatal(err)
		}
		put(t, w, "path=public/index.ts&overwrite=1", 409, `{"error":"parent folder is not a plain directory"}`)
		if got := w.read(t, "index.ts"); got != "console.log('{}')" {
			t.Errorf("the script was overwritten: %q", got)
		}
	})

	t.Run("a file on the way is refused", func(t *testing.T) {
		w := newFilesWorld(t)
		put(t, w, "path=public/css", 201, `"path":"public/css"`)
		put(t, w, "path=public/css/site.css", 409, `{"error":"parent folder is not a plain directory"}`)
	})
}

// TestFileRoutesWithKeys covers the right the four routes now hang on:
// canManage, within the scope of the key.
func TestFileRoutesWithKeys(t *testing.T) {
	t.Run("a canManage key lists, reads, uploads and deletes", func(t *testing.T) {
		w := newFilesWorld(t)
		key := manageKeyHeader(t, w.app, "files", nil)
		for _, s := range []tests.ApiScenario{
			{Method: http.MethodGet, URL: "/api/faasbox/functions/app/files", ExpectedStatus: 200, ExpectedContent: []string{`"big.txt"`}},
			{Method: http.MethodGet, URL: uploadURL("path=index.ts"), ExpectedStatus: 200, ExpectedContent: []string{`console.log`}},
			{Method: http.MethodPut, URL: uploadURL("path=data.csv"), Body: strings.NewReader("a"), ExpectedStatus: 201, ExpectedContent: []string{`"path":"data.csv"`}},
			{Method: http.MethodDelete, URL: uploadURL("path=data.csv"), ExpectedStatus: 204},
		} {
			s.Name = s.Method + " " + s.URL
			s.Headers = key
			w.run(t, s)
		}
	})

	t.Run("a key without canManage is refused", func(t *testing.T) {
		w := newFilesWorld(t)
		key := map[string]string{"X-API-Key": createTestAPIKey(t, w.app, "invoke-only", nil)}
		for _, s := range []tests.ApiScenario{
			{Method: http.MethodGet, URL: "/api/faasbox/functions/app/files"},
			{Method: http.MethodGet, URL: uploadURL("path=index.ts")},
			{Method: http.MethodPut, URL: uploadURL("path=data.csv"), Body: strings.NewReader("a")},
			{Method: http.MethodDelete, URL: uploadURL("path=big.txt")},
		} {
			s.Name = s.Method + " " + s.URL
			s.Headers = key
			s.ExpectedStatus = 403
			s.ExpectedContent = []string{`not authorized to manage functions`}
			w.run(t, s)
		}
		if _, err := os.Stat(filepath.Join(w.dir, "big.txt")); err != nil {
			t.Errorf("a refused deletion deleted: %v", err)
		}
	})

	t.Run("a scoped key writes into its function", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             uploadURL("path=data.csv"),
			Headers:         manageKeyHeader(t, w.app, "scoped", []string{filesFixtureId}),
			Body:            strings.NewReader("a"),
			ExpectedStatus:  201,
			ExpectedContent: []string{`"path":"data.csv"`},
		})
	})

	t.Run("a scoped key is refused on another function", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodPut,
			URL:             "/api/faasbox/functions/fresh/files/content?path=data.csv",
			Headers:         manageKeyHeader(t, w.app, "scoped", []string{filesFixtureId}),
			Body:            strings.NewReader("a"),
			ExpectedStatus:  403,
			ExpectedContent: []string{`not authorized for function`},
		})
	})
}

func TestFunctionFileDeleteHandler(t *testing.T) {
	t.Run("deletes a file of the root", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:         http.MethodDelete,
			URL:            uploadURL("path=big.txt"),
			Headers:        superuserHeaders,
			ExpectedStatus: 204,
		})
		if _, err := os.Stat(filepath.Join(w.dir, "big.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("big.txt is still there")
		}
	})

	t.Run("deletes a link, never its target", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:         http.MethodDelete,
			URL:            uploadURL("path=evade"),
			Headers:        superuserHeaders,
			ExpectedStatus: 204,
		})
		if got, _ := os.ReadFile(filepath.Join(w.root, "outside.txt")); string(got) != "not yours" {
			t.Errorf("the target of the link was touched")
		}
		if _, err := os.Lstat(filepath.Join(w.dir, "evade")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the link is still there")
		}
	})

	t.Run("deletes a file under public/, and leaves its folder", func(t *testing.T) {
		w := newFilesWorld(t)
		if err := os.MkdirAll(filepath.Join(w.dir, "public", "css"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(w.dir, "public", "css", "site.css"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		w.run(t, tests.ApiScenario{
			Method:         http.MethodDelete,
			URL:            uploadURL("path=public/css/site.css"),
			Headers:        superuserHeaders,
			ExpectedStatus: 204,
		})
		entries, err := os.ReadDir(filepath.Join(w.dir, "public", "css"))
		if err != nil || len(entries) != 0 {
			t.Errorf("public/css holds %v (%v), want an empty folder", entries, err)
		}
	})

	t.Run("a directory is a conflict", func(t *testing.T) {
		w := newFilesWorld(t)
		if err := os.Mkdir(filepath.Join(w.dir, "assets"), 0o755); err != nil {
			t.Fatal(err)
		}
		w.run(t, tests.ApiScenario{
			Method:          http.MethodDelete,
			URL:             uploadURL("path=assets"),
			Headers:         superuserHeaders,
			ExpectedStatus:  409,
			ExpectedContent: []string{`{"error":"directory"}`},
		})
	})

	refusals := []struct {
		name, url, want string
		status          int
	}{
		{"an absent file", uploadURL("path=nope.txt"), `{"error":"not found"}`, 404},
		{"a function without a directory", "/api/faasbox/functions/fresh/files/content?path=a.txt", `{"error":"not found"}`, 404},
		{"an absent file under public/, which is not created", uploadURL("path=public/css/site.css"), `{"error":"not found"}`, 404},
		{"a folder other than public/", uploadURL("path=sub/data.csv"), `only supported under public/`, 400},
		{"a reserved name", uploadURL("path=index.ts"), `{"error":"reserved name"}`, 400},
		{"the dependencies", uploadURL("path=node_modules"), `{"error":"reserved name"}`, 400},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			w := newFilesWorld(t)
			w.run(t, tests.ApiScenario{
				Method:          http.MethodDelete,
				URL:             tc.url,
				Headers:         superuserHeaders,
				ExpectedStatus:  tc.status,
				ExpectedContent: []string{tc.want},
			})
		})
	}
	t.Run("the reserved names are still there", func(t *testing.T) {
		w := newFilesWorld(t)
		w.run(t, tests.ApiScenario{
			Method:          http.MethodDelete,
			URL:             uploadURL("path=index.ts"),
			Headers:         superuserHeaders,
			ExpectedStatus:  400,
			ExpectedContent: []string{`reserved name`},
		})
		if _, err := os.Stat(filepath.Join(w.dir, "index.ts")); err != nil {
			t.Errorf("index.ts was deleted: %v", err)
		}
	})
}

// TestDownloadNamesAnyFileName covers the other end of free names: whatever the
// user called a file, the download header carries it encoded, never raw.
func TestDownloadNamesAnyFileName(t *testing.T) {
	w := newFilesWorld(t)
	if err := os.WriteFile(filepath.Join(w.dir, "données \"v2\".csv"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.run(t, tests.ApiScenario{
		Method:          http.MethodGet,
		URL:             uploadURL("path=donn%C3%A9es%20%22v2%22.csv&download=1"),
		Headers:         superuserHeaders,
		ExpectedStatus:  200,
		ExpectedContent: []string{"a"},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
			got := res.Header.Get("Content-Disposition")
			if want := `attachment; filename*=utf-8''donn%C3%A9es%20%22v2%22.csv`; got != want {
				t.Errorf("Content-Disposition = %q, want %q", got, want)
			}
		},
	})
}
