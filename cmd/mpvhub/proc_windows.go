//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

const (
	createNoWindow                         = 0x08000000
	processSetQuota                        = 0x0100
	processTerminate                       = 0x0001
	jobObjectExtendedLimitInformationClass = 9
	jobObjectLimitKillOnJobClose           = 0x00002000
)

var (
	modKernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW        = modKernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject = modKernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObj   = modKernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject      = modKernel32.NewProc("TerminateJobObject")
)

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

func prepareChildProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow,
	}
}

type childProcGuard struct {
	job syscall.Handle
	cmd *exec.Cmd
}

// attachChildProcGuard assigns the child process to a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so closing the handle (or any crash of ext-serve) terminates
// the entire child process tree cleanly with zero zombies.
func attachChildProcGuard(cmd *exec.Cmd) (*childProcGuard, error) {
	g := &childProcGuard{cmd: cmd}
	if cmd == nil || cmd.Process == nil {
		return g, nil
	}
	jobHandle, _, err := procCreateJobObjectW.Call(0, 0)
	if jobHandle == 0 {
		return g, err
	}
	var info jobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r1, _, setErr := procSetInformationJobObject.Call(
		jobHandle,
		uintptr(jobObjectExtendedLimitInformationClass),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r1 == 0 {
		_ = syscall.CloseHandle(syscall.Handle(jobHandle))
		return g, setErr
	}
	procHandle, oerr := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid))
	if oerr != nil {
		_ = syscall.CloseHandle(syscall.Handle(jobHandle))
		return g, oerr
	}
	defer syscall.CloseHandle(procHandle)
	a1, _, aerr := procAssignProcessToJobObj.Call(jobHandle, uintptr(procHandle))
	if a1 == 0 {
		_ = syscall.CloseHandle(syscall.Handle(jobHandle))
		return g, aerr
	}
	g.job = syscall.Handle(jobHandle)
	return g, nil
}

func (g *childProcGuard) KillTree(waitDone <-chan struct{}) {
	if g == nil {
		return
	}
	if g.job != 0 {
		_, _, _ = procTerminateJobObject.Call(uintptr(g.job), 1)
		_ = syscall.CloseHandle(g.job)
		g.job = 0
	} else if g.cmd != nil && g.cmd.Process != nil {
		_ = g.cmd.Process.Kill()
	}
	if waitDone != nil {
		select {
		case <-waitDone:
		case <-time.After(1 * time.Second):
		}
	}
}

func (g *childProcGuard) Close() {
	if g != nil && g.job != 0 {
		_ = syscall.CloseHandle(g.job)
		g.job = 0
	}
}
