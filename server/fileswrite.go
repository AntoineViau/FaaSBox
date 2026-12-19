package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/pocketbase/pocketbase/core"
)

// This file writes into the directory of a function: upload a file, delete one,
// at its root or under public/. Two operations, callable without a request like
// the management verbs of manageops.go, with the scope as a parameter.
//
// **public/ is the one folder that takes subdirectories**: a route publishes it
// as it stands (pagestatic.go), and a site has folders.
//
// **What is uploaded lives on the disk and nowhere else.** No copy in the
// database, no restore at startup: a file lasts as long as the disk of the
// instance does. Backing it up, and bounding how much of it there is, belongs to
// whoever runs the instance — FaaSBox does not manage its infrastructure.
//
// **FaaSBox does not protect the user from themselves.** What a file holds, and
// what sits next to it (a SQLite database and its -wal file, say), is the user's
// business: the server never looks inside. It refuses only two things: writing
// over what it manages itself — the three artefacts syncRecordToDisk writes from
// the database, the node_modules it installs, its own .faasbox-* files — and
// leaving the directory of the function. The code of a function can already do
// anything on the instance; what the server guarantees is that its own routes
// are never the lever that takes a write out of that directory.

const (
	// defaultMaxUploadSize bounds the read of one upload, not what the disk
	// holds: quotas are the infrastructure's business.
	defaultMaxUploadSize = 32 << 20 // 32 MiB
	// reservedPrefix names the server's own files; the upload temporary is one.
	reservedPrefix   = ".faasbox-"
	uploadTempPrefix = reservedPrefix + "upload-"
)

// maxUploadSize is the number of bytes one upload may carry. Configurable via
// FAASBOX_MAX_UPLOAD_SIZE. The operation applies it to the content, whatever
// the transport.
var maxUploadSize = envInt("FAASBOX_MAX_UPLOAD_SIZE", defaultMaxUploadSize)

// publicDir is the folder of a function whose files an active route serves as
// they are, and the only one an upload may write below the root.
const publicDir = "public"

// maxFileNameBytes is what a Linux filesystem accepts for one name (NAME_MAX).
// It is the filesystem's limit, not a rule of FaaSBox's: past it the name cannot
// be created at all, and the refusal is said rather than surfacing as a 500.
const maxFileNameBytes = 255

// reservedNames is what FaaSBox manages itself at the root of a function.
// index.ts, package.json and bun.lock are written from the database by
// syncRecordToDisk: uploading one would make /invoke run, or bun install, what
// the database does not hold, and persistLockfile would copy that lockfile back
// into it. node_modules is installed by FaaSBox and wiped at every install.
//
// Compared lower-cased: a case-insensitive filesystem (APFS in dev) would
// otherwise let "Index.ts" land on index.ts.
var reservedNames = map[string]bool{
	"index.ts":     true,
	"package.json": true,
	"bun.lock":     true,
	"node_modules": true,
}

// fileWritten is what an upload answers with. Replaced tells a creation from a
// replacement, which the HTTP transport turns into 201 or 200.
type fileWritten struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Replaced bool   `json:"replaced"`
}

// checkFilePath is the one place that decides whether a path may be written or
// deleted. The listing reads it too, to mark what is writable.
//
// One segment is a file at the root, and may not be a name FaaSBox manages
// itself. Several are a file under public/, and nowhere else; the managed names
// are ordinary there, since only the root is written from the database.
//
// The path is refused, never cleaned: "public/../index.ts" names the script.
func checkFilePath(path string) error {
	if path == "" {
		return errMissingPath
	}
	segments := strings.Split(path, "/")
	if len(segments) > 1 && segments[0] != publicDir {
		return errSubdirectories
	}
	for _, segment := range segments {
		if err := checkPathSegment(segment); err != nil {
			return err
		}
	}
	if len(segments) == 1 && reservedNames[strings.ToLower(path)] {
		return errReservedName
	}
	return nil
}

// checkPathSegment holds one name of a path to what a file name can be.
//
// There is no rule on its shape: a space, an accent or a leading dot are the
// user's to choose. What is refused is only the directory itself or its parent
// ("." and ".."), an empty name, a NUL byte, more than the filesystem accepts,
// bytes that are not UTF-8 and could not be listed back as they are — and, at
// any depth, the prefix of the server's own files: an upload writes its
// temporary beside its target.
func checkPathSegment(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > maxFileNameBytes ||
		strings.ContainsRune(name, 0) || !utf8.ValidString(name) {
		return errInvalidFileName
	}
	if strings.HasPrefix(strings.ToLower(name), reservedPrefix) {
		return errReservedName
	}
	return nil
}

// splitFilePath cuts a path into the folder that holds the file — "" for the
// root — and the name of the file in it.
func splitFilePath(path string) (folder, name string) {
	cut := strings.LastIndexByte(path, '/')
	if cut < 0 {
		return "", path
	}
	return path[:cut], path[cut+1:]
}

// uploadFunctionFile writes body as the file path of the directory of a
// function, creating the missing folders of public/. They stay when the upload
// is then refused: empty, and never served.
//
// declared is the size the caller announced, -1 when it announced none. Past
// the cap it is refused before anything touches the disk; without it, the copy
// stops one byte past the cap.
//
// The content never lands on the final name directly. It is written to a
// temporary created with O_EXCL — which never follows a link — beside the
// target, then renamed over it, relative to the descriptor of the folder that
// holds both: a link planted at the final name is replaced, never followed, and
// its target is left alone. A reader already holding the old file keeps it; a
// new one sees the complete file.
//
// Without overwrite, the existence check and the rename are not atomic: a
// function or a second upload writing the same name in between is overwritten.
// That race opposes the server to the user's own code or to the user, and is
// accepted.
func uploadFunctionFile(app core.App, functionsDir string, allowed []string, idOrName, path string, body io.Reader, declared int64, overwrite bool) (fileWritten, error) {
	fn, err := scopedFunction(app, allowed, idOrName)
	if err != nil {
		return fileWritten{}, err
	}
	if err := checkFilePath(path); err != nil {
		return fileWritten{}, err
	}
	if declared > int64(maxUploadSize) {
		return fileWritten{}, &errUploadTooLarge{Limit: maxUploadSize}
	}

	folder, name := splitFilePath(path)
	dir, err := openFunctionFolder(functionsDir, fn.Id, folder, true)
	if err != nil {
		return fileWritten{}, diskFailure(err)
	}
	defer dir.Close()

	replaced := false
	if existing, err := dir.Lstat(name); err == nil {
		if existing.IsDir() {
			return fileWritten{}, errTargetIsDirectory
		}
		if !overwrite {
			return fileWritten{}, errFileExists
		}
		replaced = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fileWritten{}, err
	}

	tmpName, tmp, err := createUploadTemp(dir)
	if err != nil {
		return fileWritten{}, diskFailure(err)
	}
	written, err := copyUpload(tmp, body)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = dir.Rename(tmpName, name)
	}
	if err != nil {
		_ = dir.Remove(tmpName)
		return fileWritten{}, diskFailure(err)
	}

	modified := time.Now()
	if info, err := dir.Lstat(name); err == nil {
		modified = info.ModTime()
	}
	return fileWritten{
		Path:     path,
		Size:     written,
		Modified: modified.UTC().Format(time.RFC3339),
		Replaced: replaced,
	}, nil
}

// createUploadTemp creates the temporary an upload is written to, in the folder
// of its target — never in /tmp, which every function can read, nor at the root
// of the function, from which a rename would go back through a path — and under
// a reserved name, never served (servablePath). O_EXCL never follows a link.
func createUploadTemp(dir *os.Root) (string, *os.File, error) {
	var lastErr error
	for range 3 {
		suffix := make([]byte, 8)
		if _, err := rand.Read(suffix); err != nil {
			return "", nil, err
		}
		name := uploadTempPrefix + hex.EncodeToString(suffix)
		file, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return name, file, nil
		}
		lastErr = err
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", nil, lastErr
}

// copyUpload copies the body into the temporary, one byte past the cap at
// most, so that a body without a declared size is refused all the same. The
// copy streams: nothing here holds the file in memory.
func copyUpload(dst io.Writer, body io.Reader) (int64, error) {
	written, err := io.Copy(dst, io.LimitReader(body, int64(maxUploadSize)+1))
	if err != nil {
		return written, err
	}
	if written > int64(maxUploadSize) {
		return written, &errUploadTooLarge{Limit: maxUploadSize}
	}
	return written, nil
}

// diskFailure names a full disk, and leaves every other failure as it is.
func diskFailure(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return errDiskFull
	}
	return err
}

// deleteFunctionFile deletes the file path of the directory of a function.
// Removing a link removes the link, never what it points at. The folders of
// public/ are left in place, even empty.
func deleteFunctionFile(app core.App, functionsDir string, allowed []string, idOrName, path string) error {
	fn, err := scopedFunction(app, allowed, idOrName)
	if err != nil {
		return err
	}
	if err := checkFilePath(path); err != nil {
		return err
	}

	folder, name := splitFilePath(path)
	dir, err := openFunctionFolder(functionsDir, fn.Id, folder, false)
	if err != nil {
		return err
	}
	defer dir.Close()

	existing, err := dir.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errFileNotFound
		}
		return err
	}
	if existing.IsDir() {
		return errTargetIsDirectory
	}
	return dir.Remove(name)
}
