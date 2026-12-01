package api

// Windows access, share and disposition values used by the Share mode rule.
// Defined here so the server builds on any OS.
const (
	AccessReadData   uint32 = 0x00000001 // FILE_READ_DATA, FILE_LIST_DIRECTORY
	AccessWriteData  uint32 = 0x00000002 // FILE_WRITE_DATA, FILE_ADD_FILE
	AccessAppendData uint32 = 0x00000004 // FILE_APPEND_DATA, FILE_ADD_SUBDIRECTORY
	AccessExecute    uint32 = 0x00000020 // FILE_EXECUTE, FILE_TRAVERSE
	AccessDelete     uint32 = 0x00010000 // DELETE

	ShareRead   uint32 = 0x1 // FILE_SHARE_READ
	ShareWrite  uint32 = 0x2 // FILE_SHARE_WRITE
	ShareDelete uint32 = 0x4 // FILE_SHARE_DELETE
	ShareAll           = ShareRead | ShareWrite | ShareDelete

	DispositionSupersede   uint32 = 0 // FILE_SUPERSEDE
	DispositionOpen        uint32 = 1 // FILE_OPEN
	DispositionCreate      uint32 = 2 // FILE_CREATE
	DispositionOpenIf      uint32 = 3 // FILE_OPEN_IF
	DispositionOverwrite   uint32 = 4 // FILE_OVERWRITE
	DispositionOverwriteIf uint32 = 5 // FILE_OVERWRITE_IF
)

// Kinds is the part of an open's access that Windows' Share mode rule looks
// at, as a set of the Share bits: read (read data or execute), write (write
// or append data) and delete. Other access, such as reading attributes or
// security, never conflicts with anything.
func Kinds(access uint32) uint32 {
	var k uint32
	if access&(AccessReadData|AccessExecute) != 0 {
		k |= ShareRead
	}
	if access&(AccessWriteData|AccessAppendData) != 0 {
		k |= ShareWrite
	}
	if access&AccessDelete != 0 {
		k |= ShareDelete
	}
	return k
}

// CheckedAccess is the access an open is checked with: its granted access
// plus what its disposition implies. Overwriting counts as also asking for
// write, and superseding for delete, as WinFsp's kernel does for its own
// check. Only the granted access is recorded on the Handle.
func CheckedAccess(granted, disposition uint32) uint32 {
	switch disposition {
	case DispositionOverwrite, DispositionOverwriteIf:
		return granted | AccessWriteData
	case DispositionSupersede:
		return granted | AccessDelete
	}
	return granted
}

// SkipsServer reports whether an open can skip registering a Handle with the
// server (decided in #13):
//   - opens whose checked access has no read, write or delete never conflict;
//   - opens that only read and share all three can't conflict with the
//     deny-write and deny-delete opens Office uses. The documented deviation
//     is that they aren't refused by, and don't refuse, another Session's
//     deny-read open.
func SkipsServer(checkedAccess, share uint32) bool {
	k := Kinds(checkedAccess)
	return k == 0 || (k == ShareRead && share&ShareAll == ShareAll)
}

// Conflicts applies Windows' Share mode rule to two opens of the same file,
// given each one's access Kinds and Share mode. It's symmetric: either side
// asking for something the other doesn't share is a Sharing violation.
func Conflicts(kindsA, shareA, kindsB, shareB uint32) bool {
	return kindsA&^shareB != 0 || kindsB&^shareA != 0
}

// OpenRequest opens an existing file or folder and registers a Handle for it.
type OpenRequest struct {
	Path string `json:"path"`
	// Kind is "dir" or "file" when the open requires one (FILE_DIRECTORY_FILE
	// or FILE_NON_DIRECTORY_FILE), or empty.
	Kind        string `json:"kind,omitempty"`
	Access      uint32 `json:"access"` // granted access
	Share       uint32 `json:"share"`  // Share mode
	Disposition uint32 `json:"disposition"`
}

// CreateRequest creates an empty file or folder at Path. With Register, it
// also registers a Handle for the new entry, in the same call, so no other
// Session can open it in between.
type CreateRequest struct {
	Path       string `json:"path"`
	Dir        bool   `json:"dir"`
	Attributes uint32 `json:"attributes"`
	Register   bool   `json:"register,omitempty"`
	Access     uint32 `json:"access,omitempty"`
	Share      uint32 `json:"share,omitempty"`
}

// Opened is the reply to an open or a create: the entry, and the Handle
// registered for it. Handle is 0 when none was recorded, because the open's
// granted access can't conflict with anything.
type Opened struct {
	Entry  Entry  `json:"entry"`
	Handle uint64 `json:"handle,omitempty"`
}
