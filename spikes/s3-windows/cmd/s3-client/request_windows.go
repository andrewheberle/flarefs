//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	winfsp "github.com/winfsp/go-winfsp"
)

// Offsets into WinFsp's FSP_FSCTL_TRANSACT_REQ for a create request, on 64-bit
// Windows (inc/winfsp/fsctl.h: a 16-byte header, then Req.Create).
// ShareAccess is the caller's raw value.
const shareAccessOffset = 56

// operationContext is WinFsp's exported FspFileSystemGetOperationContext. It
// returns the request being handled on the calling thread, so it's only valid
// when called synchronously inside a callback.
var operationContext *windows.Proc

// loadOperationContext finds FspFileSystemGetOperationContext in the WinFsp
// DLL that go-winfsp loads. Loading the same path again returns the module
// already in the process.
func loadOperationContext() error {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return errors.New("reading the share mode needs 64-bit Windows")
	}
	name := map[string]string{"amd64": "winfsp-x64.dll", "arm64": "winfsp-a64.dll"}[runtime.GOARCH]
	if name == "" {
		return fmt.Errorf("no WinFsp DLL for %s", runtime.GOARCH)
	}
	dir, err := winfsp.BinPath()
	if err != nil {
		return fmt.Errorf("finding WinFsp: %w", err)
	}
	dll, err := windows.LoadDLL(filepath.Join(dir, name))
	if err != nil {
		return fmt.Errorf("loading %s: %w", name, err)
	}
	proc, err := dll.FindProc("FspFileSystemGetOperationContext")
	if err != nil {
		return err
	}
	operationContext = proc
	return nil
}

// requestShareMode reads the Share mode the caller asked for from the raw
// create request. Call it only from inside the Open or Create callback, on
// the callback's own goroutine.
func requestShareMode() (uint32, error) {
	r, _, _ := operationContext.Call()
	if r == 0 {
		return 0, errors.New("no WinFsp operation context")
	}
	// FSP_FILE_SYSTEM_OPERATION_CONTEXT is {Request, Response} pointers.
	// Converting through a pointer keeps go vet's unsafe.Pointer check happy;
	// the memory belongs to WinFsp, not the Go heap.
	ctx := *(*unsafe.Pointer)(unsafe.Pointer(&r))
	req := *(*unsafe.Pointer)(ctx)
	if req == nil {
		return 0, errors.New("no WinFsp request")
	}
	return *(*uint32)(unsafe.Add(req, shareAccessOffset)), nil
}
