//go:build windows

package mpvipc

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	fileFlagOverlapped     = 0x40000000
	securitySQOSPresent    = 0x00100000
	securityIdentification = 0x00010000
	errorIOPending         = syscall.Errno(997)
	errorPipeBusy          = syscall.Errno(231)
	errorBrokenPipe        = syscall.Errno(109)
	errorOperationAbrt     = syscall.Errno(995)
	waitObject0            = 0x00000000
	waitInfinite           = 0xFFFFFFFF
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procCreateEventW        = kernel32.NewProc("CreateEventW")
	procWaitForMultipleObjs = kernel32.NewProc("WaitForMultipleObjects")
	procGetOverlappedResult = kernel32.NewProc("GetOverlappedResult")
	procSetEvent            = kernel32.NewProc("SetEvent")
	procCancelIoEx          = kernel32.NewProc("CancelIoEx")
	procWaitNamedPipeW      = kernel32.NewProc("WaitNamedPipeW")
)

// overlappedPipe wraps a Windows Named Pipe opened with FILE_FLAG_OVERLAPPED so
// concurrent Read (in readLoop) and Write (in Command) NEVER deadlock on the
// kernel's synchronous file-object lock, and Close unblocks pending I/O cleanly
// without closing kernel handles while any Read/Write is still in flight.
type overlappedPipe struct {
	handle   syscall.Handle
	closeEvt syscall.Handle
	closed   atomic.Bool
	stateMu  sync.Mutex
	ioWG     sync.WaitGroup
	closeMu  sync.Mutex
	rmu      sync.Mutex
	wmu      sync.Mutex
}

func (p *overlappedPipe) beginIO() bool {
	p.stateMu.Lock()
	if p.closed.Load() {
		p.stateMu.Unlock()
		return false
	}
	p.ioWG.Add(1)
	p.stateMu.Unlock()
	return true
}

func (p *overlappedPipe) endIO() {
	p.ioWG.Done()
}

func createManualResetEvent() (syscall.Handle, error) {
	r1, _, err := procCreateEventW.Call(0, 1, 0, 0)
	if r1 == 0 {
		return 0, err
	}
	return syscall.Handle(r1), nil
}

func waitForIO(h syscall.Handle, ov *syscall.Overlapped, closeEvt syscall.Handle) (uint32, error) {
	handles := [2]syscall.Handle{ov.HEvent, closeEvt}
	r1, _, err := procWaitForMultipleObjs.Call(
		2,
		uintptr(unsafe.Pointer(&handles[0])), //nolint:gosec // G103: Win32 WaitForMultipleObjects requires handle array pointer
		0,                                    // bWaitAll = FALSE
		waitInfinite,
	)
	switch r1 {
	case waitObject0:
		var transferred uint32
		ok, _, gerr := procGetOverlappedResult.Call(
			uintptr(h),
			uintptr(unsafe.Pointer(ov)),           //nolint:gosec // G103: Win32 GetOverlappedResult requires OVERLAPPED pointer
			uintptr(unsafe.Pointer(&transferred)), //nolint:gosec // G103: Win32 GetOverlappedResult writes byte count pointer
			1,
		)
		if ok == 0 {
			return 0, gerr
		}
		return transferred, nil
	case waitObject0 + 1:
		_, _, _ = procCancelIoEx.Call(uintptr(h), uintptr(unsafe.Pointer(ov))) //nolint:gosec // G103: Win32 CancelIoEx requires OVERLAPPED pointer
		var transferred uint32
		_, _, _ = procGetOverlappedResult.Call(
			uintptr(h),
			uintptr(unsafe.Pointer(ov)),           //nolint:gosec // G103: Win32 GetOverlappedResult requires OVERLAPPED pointer
			uintptr(unsafe.Pointer(&transferred)), //nolint:gosec // G103: Win32 GetOverlappedResult writes byte count pointer
			1,
		)
		return 0, io.EOF
	default:
		return 0, err
	}
}

func (p *overlappedPipe) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if !p.beginIO() {
		return 0, io.EOF
	}
	defer p.endIO()

	p.rmu.Lock()
	defer p.rmu.Unlock()
	if p.closed.Load() {
		return 0, io.EOF
	}
	ev, err := createManualResetEvent()
	if err != nil {
		return 0, err
	}
	defer func() { _ = syscall.CloseHandle(ev) }()

	ov := &syscall.Overlapped{HEvent: ev}
	var done uint32
	err = syscall.ReadFile(p.handle, b, &done, ov)
	if err == nil {
		if done == 0 {
			return 0, io.EOF
		}
		return int(done), nil
	}
	if errors.Is(err, errorIOPending) {
		n, werr := waitForIO(p.handle, ov, p.closeEvt)
		if werr != nil {
			if errors.Is(werr, errorBrokenPipe) || errors.Is(werr, errorOperationAbrt) {
				return 0, io.EOF
			}
			return 0, werr
		}
		if n == 0 {
			return 0, io.EOF
		}
		return int(n), nil
	}
	if errors.Is(err, errorBrokenPipe) || errors.Is(err, errorOperationAbrt) {
		return 0, io.EOF
	}
	return 0, err
}

func (p *overlappedPipe) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if !p.beginIO() {
		return 0, errors.New("ipc pipe closed")
	}
	defer p.endIO()

	p.wmu.Lock()
	defer p.wmu.Unlock()
	if p.closed.Load() {
		return 0, errors.New("ipc pipe closed")
	}
	ev, err := createManualResetEvent()
	if err != nil {
		return 0, err
	}
	defer func() { _ = syscall.CloseHandle(ev) }()

	total := 0
	for total < len(b) {
		if p.closed.Load() {
			return total, errors.New("ipc pipe closed")
		}
		ov := &syscall.Overlapped{HEvent: ev}
		var done uint32
		err = syscall.WriteFile(p.handle, b[total:], &done, ov)
		if err != nil {
			if !errors.Is(err, errorIOPending) {
				return total, err
			}
			n, werr := waitForIO(p.handle, ov, p.closeEvt)
			if werr != nil {
				return total, werr
			}
			done = n
		}
		if done == 0 {
			return total, io.ErrShortWrite
		}
		total += int(done)
	}
	return total, nil
}

func (p *overlappedPipe) Close() error {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()

	p.stateMu.Lock()
	if p.closed.Load() {
		p.stateMu.Unlock()
		return nil
	}
	p.closed.Store(true)
	h := p.handle
	evt := p.closeEvt
	p.stateMu.Unlock()

	_, _, _ = procSetEvent.Call(uintptr(evt))
	_, _, _ = procCancelIoEx.Call(uintptr(h), 0)

	// Wait until all in-flight Read/Write calls finish GetOverlappedResult and exit
	// BEFORE closing kernel handles (prevents Win32 handle recycling UAF).
	p.ioWG.Wait()

	err := syscall.CloseHandle(h)
	_ = syscall.CloseHandle(evt)
	return err
}

func dialSocket(ctx context.Context, addr string) (io.ReadWriteCloser, error) {
	normAddr := NormalizeWindowsPipeName(addr)
	pathPtr, err := syscall.UTF16PtrFromString(normAddr)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		h, cerr := syscall.CreateFile(
			pathPtr,
			syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			0,
			nil,
			syscall.OPEN_EXISTING,
			fileFlagOverlapped|securitySQOSPresent|securityIdentification,
			0,
		)
		if cerr == nil {
			closeEvt, eerr := createManualResetEvent()
			if eerr != nil {
				_ = syscall.CloseHandle(h)
				return nil, eerr
			}
			return &overlappedPipe{handle: h, closeEvt: closeEvt}, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, cerr
		}
		if errors.Is(cerr, errorPipeBusy) {
			_, _, _ = procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(pathPtr)), 80) //nolint:gosec // G103: Win32 WaitNamedPipeW requires UTF-16 pipe path pointer
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
}
