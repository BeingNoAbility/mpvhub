//go:build windows

package main_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"unsafe"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
)

const (
	winPipeAccessDuplex    = 0x00000003
	winFileFlagOverlapped  = 0x40000000
	winPipeTypeByte        = 0x00000000
	winPipeReadmodeByte    = 0x00000000
	winPipeWait            = 0x00000000
	winWaitObject0         = 0x00000000
	winWaitInfinite        = 0xFFFFFFFF
	winErrIOPending        = syscall.Errno(997)
	winErrPipeConnected    = syscall.Errno(535)
	winErrBrokenPipe       = syscall.Errno(109)
	winErrNoData           = syscall.Errno(232)
	winErrPipeNotConnected = syscall.Errno(233)
	winErrOperationAborted = syscall.Errno(995)
)

var (
	winKernel32                = syscall.NewLazyDLL("kernel32.dll")
	winProcCreateNamedPipeW    = winKernel32.NewProc("CreateNamedPipeW")
	winProcConnectNamedPipe    = winKernel32.NewProc("ConnectNamedPipe")
	winProcDisconnectNamedPipe = winKernel32.NewProc("DisconnectNamedPipe")
	winProcCreateEventW        = winKernel32.NewProc("CreateEventW")
	winProcSetEvent            = winKernel32.NewProc("SetEvent")
	winProcWaitForMultipleObjs = winKernel32.NewProc("WaitForMultipleObjects")
	winProcGetOverlappedResult = winKernel32.NewProc("GetOverlappedResult")
	winProcCancelIoEx          = winKernel32.NewProc("CancelIoEx")
	mockPipeSeq                atomic.Int64
)

type mockIPCListener interface {
	Accept() (io.ReadWriteCloser, error)
	Close() error
}

func mockMpvSocketAddr(_ *testing.T, _, name string) string {
	return fmt.Sprintf(`\\.\pipe\uvu-test-%d-%d-%s`, os.Getpid(), mockPipeSeq.Add(1), name)
}

func winCreateManualResetEvent() (syscall.Handle, error) {
	r1, _, err := winProcCreateEventW.Call(0, 1, 0, 0)
	if r1 == 0 {
		return 0, err
	}
	return syscall.Handle(r1), nil
}

func winWaitForOverlapped(h syscall.Handle, ov *syscall.Overlapped, closeEvt syscall.Handle) (uint32, error) {
	handles := [2]syscall.Handle{ov.HEvent, closeEvt}
	r1, _, err := winProcWaitForMultipleObjs.Call(
		2,
		uintptr(unsafe.Pointer(&handles[0])), //nolint:gosec // G103: Win32 WaitForMultipleObjects syscall in Windows mock pipe
		0,
		winWaitInfinite,
	)
	switch r1 {
	case winWaitObject0:
		var transferred uint32
		ok, _, gerr := winProcGetOverlappedResult.Call(
			uintptr(h),
			uintptr(unsafe.Pointer(ov)),           //nolint:gosec // G103: Win32 GetOverlappedResult syscall in Windows mock pipe
			uintptr(unsafe.Pointer(&transferred)), //nolint:gosec // G103: Win32 GetOverlappedResult syscall in Windows mock pipe
			1,
		)
		if ok == 0 {
			return 0, gerr
		}
		return transferred, nil
	case winWaitObject0 + 1:
		_, _, _ = winProcCancelIoEx.Call(uintptr(h), uintptr(unsafe.Pointer(ov))) //nolint:gosec // G103: Win32 CancelIoEx syscall in Windows mock pipe
		var transferred uint32
		_, _, _ = winProcGetOverlappedResult.Call(
			uintptr(h),
			uintptr(unsafe.Pointer(ov)),           //nolint:gosec // G103: Win32 GetOverlappedResult syscall in Windows mock pipe
			uintptr(unsafe.Pointer(&transferred)), //nolint:gosec // G103: Win32 GetOverlappedResult syscall in Windows mock pipe
			1,
		)
		return 0, io.EOF
	default:
		return 0, err
	}
}

func isWinPipeClosedErr(err error) bool {
	return errors.Is(err, winErrBrokenPipe) ||
		errors.Is(err, winErrNoData) ||
		errors.Is(err, winErrPipeNotConnected) ||
		errors.Is(err, winErrOperationAborted)
}

type mockOverlappedServerPipe struct {
	handle   syscall.Handle
	closeEvt syscall.Handle
	closed   atomic.Bool
	stateMu  sync.Mutex
	ioWG     sync.WaitGroup
	closeMu  sync.Mutex
	rmu      sync.Mutex
	wmu      sync.Mutex
}

func (p *mockOverlappedServerPipe) beginIO() bool {
	p.stateMu.Lock()
	if p.closed.Load() {
		p.stateMu.Unlock()
		return false
	}
	p.ioWG.Add(1)
	p.stateMu.Unlock()
	return true
}

func (p *mockOverlappedServerPipe) endIO() {
	p.ioWG.Done()
}

func (p *mockOverlappedServerPipe) Read(b []byte) (int, error) {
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
	ev, err := winCreateManualResetEvent()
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
	if errors.Is(err, winErrIOPending) {
		n, werr := winWaitForOverlapped(p.handle, ov, p.closeEvt)
		if werr != nil {
			if isWinPipeClosedErr(werr) {
				return 0, io.EOF
			}
			return 0, werr
		}
		if n == 0 {
			return 0, io.EOF
		}
		return int(n), nil
	}
	if isWinPipeClosedErr(err) {
		return 0, io.EOF
	}
	return 0, err
}

func (p *mockOverlappedServerPipe) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if !p.beginIO() {
		return 0, io.ErrClosedPipe
	}
	defer p.endIO()

	p.wmu.Lock()
	defer p.wmu.Unlock()
	if p.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	ev, err := winCreateManualResetEvent()
	if err != nil {
		return 0, err
	}
	defer func() { _ = syscall.CloseHandle(ev) }()

	total := 0
	for total < len(b) {
		if p.closed.Load() {
			return total, io.ErrClosedPipe
		}
		ov := &syscall.Overlapped{HEvent: ev}
		var done uint32
		err = syscall.WriteFile(p.handle, b[total:], &done, ov)
		if err != nil {
			if !errors.Is(err, winErrIOPending) {
				return total, err
			}
			n, werr := winWaitForOverlapped(p.handle, ov, p.closeEvt)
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

func (p *mockOverlappedServerPipe) Close() error {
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

	_, _, _ = winProcSetEvent.Call(uintptr(evt))
	_, _, _ = winProcCancelIoEx.Call(uintptr(h), 0)
	p.ioWG.Wait()
	_, _, _ = winProcDisconnectNamedPipe.Call(uintptr(h))
	err := syscall.CloseHandle(h)
	_ = syscall.CloseHandle(evt)
	return err
}

type winMockIPCListener struct {
	pipe *mockOverlappedServerPipe
}

func (w *winMockIPCListener) Accept() (io.ReadWriteCloser, error) {
	if !w.pipe.beginIO() {
		return nil, io.EOF
	}
	defer w.pipe.endIO()

	ev, err := winCreateManualResetEvent()
	if err != nil {
		return nil, err
	}
	defer func() { _ = syscall.CloseHandle(ev) }()

	ov := &syscall.Overlapped{HEvent: ev}
	r1, _, cerr := winProcConnectNamedPipe.Call(uintptr(w.pipe.handle), uintptr(unsafe.Pointer(ov))) //nolint:gosec // G103: Win32 ConnectNamedPipe syscall in Windows mock pipe
	if r1 != 0 || errors.Is(cerr, winErrPipeConnected) {
		return w.pipe, nil
	}
	if errors.Is(cerr, winErrIOPending) {
		if _, werr := winWaitForOverlapped(w.pipe.handle, ov, w.pipe.closeEvt); werr != nil {
			return nil, werr
		}
		return w.pipe, nil
	}
	return nil, cerr
}

func (w *winMockIPCListener) Close() error {
	return w.pipe.Close()
}

func listenMockMpvIPC(t *testing.T, addr string) mockIPCListener {
	t.Helper()
	pipeName := mpvipc.NormalizeWindowsPipeName(addr)
	namePtr, err := syscall.UTF16PtrFromString(pipeName)
	if err != nil {
		t.Fatalf("UTF16PtrFromString(%q): %v", pipeName, err)
	}
	r1, _, cerr := winProcCreateNamedPipeW.Call(
		uintptr(unsafe.Pointer(namePtr)), //nolint:gosec // G103: Win32 CreateNamedPipeW syscall in Windows mock pipe
		uintptr(winPipeAccessDuplex|winFileFlagOverlapped),
		uintptr(winPipeTypeByte|winPipeReadmodeByte|winPipeWait),
		1,
		65536,
		65536,
		0,
		0,
	)
	h := syscall.Handle(r1)
	if h == syscall.InvalidHandle {
		t.Fatalf("CreateNamedPipeW(%q) failed: %v", pipeName, cerr)
	}
	closeEvt, err := winCreateManualResetEvent()
	if err != nil {
		_ = syscall.CloseHandle(h)
		t.Fatalf("CreateEventW failed: %v", err)
	}
	return &winMockIPCListener{
		pipe: &mockOverlappedServerPipe{
			handle:   h,
			closeEvt: closeEvt,
		},
	}
}
