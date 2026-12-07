package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// This file keeps a route that touches the directory of a function inside it.
// The code of a function can do anything on the instance — it runs under the
// server's own user — but the server's routes must never be the lever that takes
// a read or a write out of that directory: a function can plant a link and wait
// for a route to follow it.
//
// Two mechanisms, one per direction. Reading resolves a path that exists and
// checks where it landed (resolveFunctionPath). Writing holds the directory by
// descriptor and never goes back through a path (openFunctionDir), because a
// target that does not exist yet cannot be resolved and checking before opening
// leaves a window. Both live here so that the day reading moves onto the
// descriptor, the two are already side by side.

// errOutsideFunction is returned when a requested path lands outside the
// function directory, whichever way it got there. It is a rule, not an absence:
// callers answer 400, never 404.
var errOutsideFunction = errors.New("path escapes the function directory")

// resolveFunctionPath returns the absolute path rel designates inside the
// directory of a function, named by its id, or an error when it lands outside.
//
// EvalSymlinks is not a matter of form. Functions execute arbitrary code with
// their own directory in reach, so one can drop a link to /etc/passwd or to
// pb_data and wait for it to be followed. A Clean would stop a "../.." written
// in the URL, never a link planted at run time.
//
// The order is what makes it hold: join, resolve, *then* check the result is
// prefixed by the resolved root. Checking before resolving lets the link
// through. The root is resolved too — the functions directory may itself sit
// behind a link, and comparing a resolved target to an unresolved root would
// reject everything.
//
// The lexical check before the resolution refuses rather than accepts, so it
// weakens nothing: it is there so that "../../pb_data/data.db" is answered as
// the refusal it is, instead of turning into a 404 the day the file happens not
// to exist. Collapsing the "../" against the root would have hidden the attempt
// altogether.
//
// A path that does not exist surfaces as fs.ErrNotExist so callers can tell a
// missing entry from a refusal.
//
// Reading only. Writing goes through openFunctionDir below, which
// holds the directory by descriptor: a target that does not exist yet cannot be
// resolved, and checking a path before opening it leaves a race.
func resolveFunctionPath(functionsDir, functionId, rel string) (string, error) {
	if !validName.MatchString(functionId) || len(functionId) > 64 {
		return "", fmt.Errorf("invalid function id: %s", functionId)
	}

	absDir, err := filepath.Abs(filepath.Join(functionsDir, functionId))
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", err
	}

	target := filepath.Join(root, rel)
	if !withinRoot(root, target) {
		return "", errOutsideFunction
	}

	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !withinRoot(root, resolved) {
		return "", errOutsideFunction
	}
	return resolved, nil
}

// withinRoot reports whether path is root itself or sits under it. The trailing
// separator is what keeps "/functions/app-extra" from passing for a child of
// "/functions/app".
func withinRoot(root, path string) bool {
	return path == root || strings.HasPrefix(path, root+string(os.PathSeparator))
}

// resolveReadPath is resolveFunctionPath with its failures turned into the
// refusals the reading side publishes. A failure that is neither an absence nor
// an escape stays generic: naming it would mean publishing a server path.
func resolveReadPath(functionsDir, functionId, rel string) (string, error) {
	path, err := resolveFunctionPath(functionsDir, functionId, rel)
	switch {
	case err == nil:
		return path, nil
	case errors.Is(err, fs.ErrNotExist):
		return "", errFileNotFound
	case errors.Is(err, errOutsideFunction):
		return "", errOutsideFunction
	default:
		return "", errInvalidPath
	}
}

// openFunctionDir holds the directory of a function by descriptor, so that
// every later step is relative to it and none goes back through a path.
//
// resolveFunctionPath, which the reading side uses, cannot serve here: it
// resolves a target that exists, follows the links inside the directory, and
// checks before it opens. A write needs the opposite on all three counts.
//
// The directory is entered through an os.Root on the functions directory, which
// comes from the operator and is trusted. That root still follows a link that
// stays inside it, so a function replacing its own {id} with a link to a sibling
// would redirect the write: the Lstat/SameFile comparison refuses it. A
// directory has no hard link, so equal device and inode prove the descriptor is
// the {id} entry itself, with no window between the check and the use.
//
// create makes the directory when it is missing — an upload to a function that
// never ran. A deletion does not create: an absent directory holds nothing to
// delete.
func openFunctionDir(functionsDir, functionId string, create bool) (*os.Root, error) {
	if !validName.MatchString(functionId) || len(functionId) > 64 {
		return nil, errInvalidFunctionName
	}

	if create {
		if err := os.MkdirAll(functionsDir, 0o755); err != nil {
			return nil, err
		}
	}
	functions, err := os.OpenRoot(functionsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errFileNotFound
		}
		return nil, err
	}
	defer functions.Close()

	if create {
		if err := functions.Mkdir(functionId, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}

	dir, err := functions.OpenRoot(functionId)
	if err != nil {
		// A link escaping the functions directory, a dangling one, a plain file:
		// the root refuses them all, and they are one refusal, not a fault.
		if entry, lerr := functions.Lstat(functionId); lerr == nil && !isPlainDir(entry) {
			return nil, errFunctionDirNotPlain
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errFileNotFound
		}
		return nil, err
	}

	entry, err := functions.Lstat(functionId)
	if err != nil {
		dir.Close()
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil {
		dir.Close()
		return nil, err
	}
	if !isPlainDir(entry) || !os.SameFile(entry, opened) {
		dir.Close()
		return nil, errFunctionDirNotPlain
	}
	return dir, nil
}

// isPlainDir reports whether an Lstat result is a directory and not a link.
func isPlainDir(info os.FileInfo) bool {
	return info.IsDir() && info.Mode()&os.ModeSymlink == 0
}
