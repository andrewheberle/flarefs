// Package api holds the types shared by the spike server and client, and
// the HTTP + JSON contract between them.
//
// Paths use Windows form: components separated by backslashes, rooted at
// "\". Forward slashes are accepted too. Name lookups are case-insensitive;
// stored names keep their case.
package api

import (
	"fmt"
	"strings"
)

// SessionHeader carries the calling Session's name on every request.
const SessionHeader = "X-FlareFS-Session"

// Windows file attribute bits used by the spike. Defined here so the server
// builds on any OS.
const (
	AttrReadOnly  uint32 = 0x00000001
	AttrHidden    uint32 = 0x00000002
	AttrSystem    uint32 = 0x00000004
	AttrDirectory uint32 = 0x00000010
	AttrArchive   uint32 = 0x00000020
	AttrNormal    uint32 = 0x00000080
)

// Entry describes one file or folder in the Volume.
type Entry struct {
	// ID is the stable file ID. It never changes for the life of the entry,
	// including across renames, and is reported to Windows as the file ID.
	ID         uint64 `json:"id"`
	Name       string `json:"name"`
	Dir        bool   `json:"dir"`
	Attributes uint32 `json:"attributes"`
	Size       int64  `json:"size"`

	// Timestamps in Unix nanoseconds.
	Created  int64 `json:"created"`
	Accessed int64 `json:"accessed"`
	Written  int64 `json:"written"`
	Changed  int64 `json:"changed"`
}

// VolumeInfo describes the Volume as a whole.
type VolumeInfo struct {
	Label     string `json:"label"`
	TotalSize uint64 `json:"totalSize"`
	FreeSize  uint64 `json:"freeSize"`
}

// Session registers a client's connection to the Volume. A Session is named
// by machine and mount; registering an existing name replaces it and drops
// the old Session's Handles.
type Session struct {
	Name string `json:"name"`
}

// Error codes returned by the server in Error.Code.
const (
	CodeNameNotFound  = "name_not_found"  // the last path component doesn't exist
	CodePathNotFound  = "path_not_found"  // an earlier path component doesn't exist or isn't a folder
	CodeNotADirectory = "not_a_directory" // a folder operation was asked of a file
	CodeNameCollision = "name_collision"  // the target name already exists
	CodeDirNotEmpty   = "dir_not_empty"   // a folder still has entries
	CodeAccessDenied  = "access_denied"   // not allowed, for example replacing a folder
	CodeInvalid       = "invalid"         // for example renaming a folder into itself
	CodeBadRequest    = "bad_request"

	CodeIsADirectory     = "is_a_directory"    // a file-only open found a folder
	CodeSharingViolation = "sharing_violation" // refused by another Session's Handle
	CodeDeletePending    = "delete_pending"    // the file is marked for deletion
)

// Touch values: implicit updates the server stamps with its own clock.
const (
	TouchAccessed = "accessed"
	TouchWritten  = "written"
	TouchChanged  = "changed"
	TouchArchive  = "archive" // set the archive attribute
)

// MetaRequest changes an entry's attributes and timestamps. Nil fields are
// left alone. Explicit times (Unix nanoseconds) are stored as given; Touch
// asks the server to stamp the named times with its own clock.
type MetaRequest struct {
	Attributes *uint32  `json:"attributes,omitempty"`
	Created    *int64   `json:"created,omitempty"`
	Accessed   *int64   `json:"accessed,omitempty"`
	Written    *int64   `json:"written,omitempty"`
	Changed    *int64   `json:"changed,omitempty"`
	Touch      []string `json:"touch,omitempty"`
}

// RenameRequest moves or renames From to To. Replace allows replacing an
// existing file (never a folder) at To.
type RenameRequest struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Replace bool   `json:"replace"`
}

// Error is the JSON body of every non-2xx response, and the error type the
// client returns for them.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("server error %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("server error %d %s", e.Status, e.Code)
}

// NetworkError is returned by the client when the server can't be reached or
// the request couldn't complete.
type NetworkError struct {
	Err error
}

func (e *NetworkError) Error() string { return "server unreachable: " + e.Err.Error() }
func (e *NetworkError) Unwrap() error { return e.Err }

// SplitPath splits a Windows-style path into its components, dropping empty
// ones, so "\", "" and "/" all mean the root.
func SplitPath(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' })
}
