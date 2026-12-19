package main

import (
	"errors"
	"net/http"
)

// This file is the vocabulary of refusals of the directory routes, read and
// write, and the status each one answers with. The wording is what the HTTP body
// carries and what an agent reads over MCP.
//
// classifyFileFailure is consulted first by classifyManageFailure (manage.go),
// so these refusals stay in the one enumeration both transports read — and none
// of them is mistaken for a fault of ours, which mcpFailure would hide from the
// agent. None of them is a 401 or a 403: the editor reads those two as a dead
// session and signs the user out.

// The refusals of the reading side.
var (
	errMissingPath     = errors.New("missing path")
	errInvalidPath     = errors.New("invalid path")
	errFileNotFound    = errors.New("not found")
	errNotADirectory   = errors.New("not a directory")
	errPathIsDirectory = errors.New("directory")
	errFileBinary      = errors.New("binary")
	errNotARegularFile = errors.New("not a regular file")
)

// errFileTooLargeToView refuses an inline rendering past maxFileView. It carries
// the size, which the client shows next to the download it offers instead.
type errFileTooLargeToView struct{ Size int64 }

func (e *errFileTooLargeToView) Error() string { return "too large" }

// The refusals of the writing side.
var (
	errSubdirectories      = errors.New("subdirectories are only supported under public/")
	errInvalidFileName     = errors.New("invalid name")
	errReservedName        = errors.New("reserved name")
	errInvalidBase64       = errors.New("invalid base64")
	errFileExists          = errors.New("exists")
	errTargetIsDirectory   = errors.New("directory")
	errFunctionDirNotPlain = errors.New("function directory is not a plain directory")
	errFolderNotPlain      = errors.New("parent folder is not a plain directory")
	errDiskFull            = errors.New("disk full")
)

// errUploadTooLarge refuses an upload past maxUploadSize, and says the limit.
type errUploadTooLarge struct{ Limit int }

func (e *errUploadTooLarge) Error() string { return "too large" }

// classifyReadFailure gives the refusals of the reading side their status. It
// is called by classifyFileFailure, which classifyManageFailure consults: the
// file refusals stay in the one enumeration both transports read.
func classifyReadFailure(err error) *manageRefusal {
	switch {
	case errors.Is(err, errMissingPath), errors.Is(err, errInvalidPath),
		errors.Is(err, errOutsideFunction), errors.Is(err, errNotADirectory),
		errors.Is(err, errPathIsDirectory), errors.Is(err, errNotARegularFile):
		return &manageRefusal{status: http.StatusBadRequest, message: err.Error()}
	case errors.Is(err, errFileNotFound):
		return &manageRefusal{status: http.StatusNotFound, message: errFileNotFound.Error()}
	case errors.Is(err, errFileBinary):
		return &manageRefusal{status: http.StatusUnsupportedMediaType, message: errFileBinary.Error()}
	}
	var tooLarge *errFileTooLargeToView
	if errors.As(err, &tooLarge) {
		return &manageRefusal{
			status:  http.StatusRequestEntityTooLarge,
			message: tooLarge.Error(),
			extra:   map[string]any{"size": tooLarge.Size},
		}
	}
	return nil
}

// classifyFileFailure gives every refusal of the two file sides its status.
// classifyManageFailure consults it first, so the file refusals stay in the one
// enumeration both transports read — and none of them is mistaken for a fault
// of ours, which mcpFailure would hide from the agent.
//
// None of them is a 401 or a 403: the editor reads those two as a dead session
// and signs the user out.
func classifyFileFailure(err error) *manageRefusal {
	if refusal := classifyReadFailure(err); refusal != nil {
		return refusal
	}
	switch {
	case errors.Is(err, errSubdirectories), errors.Is(err, errInvalidFileName),
		errors.Is(err, errReservedName), errors.Is(err, errInvalidBase64):
		return &manageRefusal{status: http.StatusBadRequest, message: err.Error()}
	case errors.Is(err, errFileExists), errors.Is(err, errTargetIsDirectory),
		errors.Is(err, errFunctionDirNotPlain), errors.Is(err, errFolderNotPlain):
		return &manageRefusal{status: http.StatusConflict, message: err.Error()}
	case errors.Is(err, errDiskFull):
		return &manageRefusal{status: http.StatusInsufficientStorage, message: errDiskFull.Error()}
	}
	var tooLarge *errUploadTooLarge
	if errors.As(err, &tooLarge) {
		return &manageRefusal{
			status:  http.StatusRequestEntityTooLarge,
			message: tooLarge.Error(),
			extra:   map[string]any{"limit": tooLarge.Limit},
		}
	}
	return nil
}
