package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

// This file reads what a function's directory holds on disk — the one place the
// API answers with what the machine carries rather than what the database does.
// Two operations, callable without a request like the management verbs of
// manageops.go: list one level, read one file. The writing side is in
// fileswrite.go, the confinement of both in filesconfine.go, their refusals in
// fileserrors.go, the HTTP transport in fileshttp.go and the MCP tools in
// mcpfiles.go.

const (
	// defaultMaxFileView bounds what is rendered inline, not what can be
	// downloaded: showing 40 MB in a browser is a defect, fetching them is not.
	defaultMaxFileView = 256 << 10 // 256 KB
	// binarySniffSize is how much of a file is read looking for a NUL byte.
	binarySniffSize = 8 << 10 // 8 KB
)

// maxFileView is the number of bytes a file may hold and still be rendered
// inline. Configurable via FAASBOX_MAX_FILE_VIEW environment variable.
var maxFileView = envInt("FAASBOX_MAX_FILE_VIEW", defaultMaxFileView)

// fileEntry is one line of a directory listing. Size is carried by files and
// Entries by directories, so each is a pointer: a pointer keeps a zero-byte file
// reporting "size": 0 while leaving the field out where it means nothing.
//
// Writable marks what the writing side accepts to replace or delete: files of
// the root, and of public/ and its folders. The decision is the writing side's
// own (markWritable), so the listing cannot promise what the write refuses.
type fileEntry struct {
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Size     *int64 `json:"size,omitempty"`
	Entries  *int   `json:"entries,omitempty"`
	Modified string `json:"modified"`
	Writable bool   `json:"writable,omitempty"`
}

// fileListing is one level of a function directory.
type fileListing struct {
	Path    string      `json:"path"`
	Entries []fileEntry `json:"entries"`
}

// fileView is a file rendered inline: textual, and under maxFileView.
type fileView struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Content string `json:"content"`
}

// listFunctionFiles lists one level of the directory of a function.
//
// A function that was never invoked and declares no dependencies may have no
// directory on disk yet. That is not an error: the root listing comes back
// empty, which is the truth. So does public/ when nobody created it: a first
// file is uploaded into it from there. A function that does not exist is a
// refusal, and scopedFunction says so before the disk is touched.
func listFunctionFiles(app core.App, functionsDir string, allowed []string, idOrName, rel string) (fileListing, error) {
	fn, err := scopedFunction(app, allowed, idOrName)
	if err != nil {
		return fileListing{}, err
	}

	level := normalizeRel(rel)
	dir, err := resolveReadPath(functionsDir, fn.Id, rel)
	if err != nil {
		if errors.Is(err, errFileNotFound) && (level == "" || level == publicDir) {
			return fileListing{Path: level, Entries: []fileEntry{}}, nil
		}
		return fileListing{}, err
	}

	info, err := os.Stat(dir)
	if err != nil {
		return fileListing{}, errFileNotFound
	}
	if !info.IsDir() {
		return fileListing{}, errNotADirectory
	}

	entries, err := readLevel(dir)
	if err != nil {
		return fileListing{}, err
	}
	markWritable(entries, functionsDir, fn.Id, level)
	return fileListing{Path: level, Entries: entries}, nil
}

// markWritable sets the flag on the files of one level, by asking the writing
// side twice: whether it accepts the path, and whether it can enter the level.
// The second is not a formality — reading follows the links inside the
// directory, writing follows none, and a folder reached through one would be
// shown as writable when every write there is refused.
func markWritable(entries []fileEntry, functionsDir, functionId, level string) {
	prefix := ""
	if level != "" {
		prefix = level + "/"
	}
	dir, err := openFunctionFolder(functionsDir, functionId, level, false)
	if err != nil {
		return
	}
	dir.Close()
	for i := range entries {
		entries[i].Writable = !entries[i].Dir && checkFilePath(prefix+entries[i].Name) == nil
	}
}

// readLevel lists one directory level — never a walk. Directories come first,
// then files, each group sorted by name, so the tab renders what it receives.
//
// A directory entry carries the number of entries of its own level, which costs
// one extra ReadDir per directory. Counting recursively to show "41,812 files"
// is what must not be done: the cost stops being negligible and the number
// answers no question.
func readLevel(dir string) ([]fileEntry, error) {
	raw, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	entries := make([]fileEntry, 0, len(raw))
	for _, item := range raw {
		info, err := item.Info()
		if err != nil {
			continue // vanished between the read and the stat
		}

		entry := fileEntry{
			Name:     item.Name(),
			Dir:      item.IsDir(),
			Modified: info.ModTime().UTC().Format(time.RFC3339),
		}
		if item.IsDir() {
			if children, err := os.ReadDir(filepath.Join(dir, item.Name())); err == nil {
				count := len(children)
				entry.Entries = &count
			}
		} else {
			size := info.Size()
			entry.Size = &size
		}
		entries = append(entries, entry)
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// openFunctionFile resolves and opens one file of a function directory for
// reading. The inline view and the download both go through it, so the scope,
// the confinement and the refusals are decided once.
func openFunctionFile(app core.App, functionsDir string, allowed []string, idOrName, rel string) (*os.File, os.FileInfo, error) {
	fn, err := scopedFunction(app, allowed, idOrName)
	if err != nil {
		return nil, nil, err
	}
	if rel == "" {
		return nil, nil, errMissingPath
	}

	path, err := resolveReadPath(functionsDir, fn.Id, rel)
	if err != nil {
		return nil, nil, err
	}
	// Non-blocking, then weighed on the descriptor: a function can leave a FIFO
	// in its folder, and a plain open would wait on it forever with the request
	// held. On a regular file the flag changes nothing.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, errFileNotFound
		}
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	if info.IsDir() {
		file.Close()
		return nil, nil, errPathIsDirectory
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, errNotARegularFile
	}
	return file, info, nil
}

// readFunctionFile renders a file inline, when it is textual and under
// maxFileView; otherwise the refusal says why, so the caller can offer the
// download alone.
func readFunctionFile(app core.App, functionsDir string, allowed []string, idOrName, rel string) (fileView, error) {
	file, info, err := openFunctionFile(app, functionsDir, allowed, idOrName, rel)
	if err != nil {
		return fileView{}, err
	}
	defer file.Close()

	// Sniffed before the size is weighed: an oversized binary is refused for
	// being binary, which is the reason that stays true whatever the cap is.
	head := make([]byte, binarySniffSize)
	// ReadFull rather than Read: a single Read is allowed to come back short on
	// a perfectly healthy file, and a NUL sitting past that point would be missed.
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fileView{}, err
	}
	// A NUL byte, never the extension: node_modules is full of files without one.
	if bytes.IndexByte(head[:n], 0) >= 0 {
		return fileView{}, errFileBinary
	}

	if info.Size() > int64(maxFileView) {
		return fileView{}, &errFileTooLargeToView{Size: info.Size()}
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fileView{}, err
	}
	// Bounded by the read itself, not only by the size weighed above: the
	// function may be growing the file while it is read.
	content, err := io.ReadAll(io.LimitReader(file, int64(maxFileView)+1))
	if err != nil {
		return fileView{}, err
	}
	if len(content) > maxFileView {
		return fileView{}, &errFileTooLargeToView{Size: int64(len(content))}
	}
	return fileView{Path: normalizeRel(rel), Size: int64(len(content)), Content: string(content)}, nil
}

// normalizeRel renders back the path the server actually walked, so the client
// never has to guess what "" or "./a/../b" resolved to.
func normalizeRel(rel string) string {
	cleaned := strings.TrimPrefix(filepath.Clean("/"+rel), "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}
