//go:build windows

package proctree

import (
	"fmt"
	"syscall"
	"unsafe"
)

// A Job Object is the Windows ownership unit (ADR-0028). It controls lifetime
// only: every process in the job, and every descendant, dies with it. It is not
// a sandbox and confines nothing else.
//
// The calls go through stdlib syscall and kernel32 instead of
// golang.org/x/sys/windows: that package imports net, which the capability
// package forbids in its dependency closure on every OS.

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	pCreateJobObject          = kernel32.NewProc("CreateJobObjectW")
	pSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	pQueryInformationJobObj   = kernel32.NewProc("QueryInformationJobObject")
	pAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	pTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	pGenerateConsoleCtrlEvent = kernel32.NewProc("GenerateConsoleCtrlEvent")
	pCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	pThread32First            = kernel32.NewProc("Thread32First")
	pThread32Next             = kernel32.NewProc("Thread32Next")
	pOpenThread               = kernel32.NewProc("OpenThread")
	pResumeThread             = kernel32.NewProc("ResumeThread")
)

const (
	createSuspended        = 0x00000004 // CREATE_SUSPENDED
	jobLimitKillOnJobClose = 0x00002000 // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	jobInfoBasicAccounting = 1          // JobObjectBasicAccountingInformation
	jobInfoExtendedLimit   = 9          // JobObjectExtendedLimitInformation
	synchronize            = 0x00100000
	processSetQuota        = 0x0100
	processTerminate       = 0x0001
	threadSuspendResume    = 0x0002
	th32csSnapThread       = 0x00000004
	ctrlBreakEvent         = 1
	resumeFailed           = 0xFFFFFFFF
	forcedExitCode         = 0xF34A // never read back: classification uses our own record
)

// extendedLimit mirrors JOBOBJECT_EXTENDED_LIMIT_INFORMATION. The layout is
// right for 64-bit Windows only (amd64, arm64); windows/386 is unsupported.
type extendedLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
	IoInfo                  [6]uint64
	ProcessMemoryLimit      uintptr
	JobMemoryLimit          uintptr
	PeakProcessMemoryUsed   uintptr
	PeakJobMemoryUsed       uintptr
}

// basicAccounting mirrors JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.
type basicAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

// threadEntry mirrors THREADENTRY32.
type threadEntry struct {
	Size           uint32
	Usage          uint32
	ThreadID       uint32
	OwnerProcessID uint32
	BasePri        int32
	DeltaPri       int32
	Flags          uint32
}

// call wraps a kernel32 call that reports failure with a zero result.
// uintptrescapes keeps pointer arguments converted at the call site alive and
// unmoved, as LazyProc.Call does; without it a stack copy would leave the
// kernel with a dangling address.
//
//go:uintptrescapes
func call(p *syscall.LazyProc, args ...uintptr) (uintptr, error) {
	r, _, err := p.Call(args...)
	if r == 0 {
		return 0, fmt.Errorf("%s: %w", p.Name, err)
	}
	return r, nil
}

// newKillOnCloseJob creates an unnamed, non-inheritable job whose members are
// killed when its last handle closes. JOB_OBJECT_LIMIT_BREAKAWAY_OK and
// SILENT_BREAKAWAY_OK are deliberately absent, so no member can leave.
func newKillOnCloseJob() (syscall.Handle, error) {
	h, err := call(pCreateJobObject, 0, 0)
	if err != nil {
		return 0, err
	}
	job := syscall.Handle(h)
	info := extendedLimit{LimitFlags: jobLimitKillOnJobClose}
	if _, err := call(pSetInformationJobObject, h, jobInfoExtendedLimit,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); err != nil {
		closeHandle(job)
		return 0, err
	}
	return job, nil
}

// activeProcesses reports how many processes the job still contains.
func activeProcesses(job syscall.Handle) (uint32, error) {
	var info basicAccounting
	if _, err := call(pQueryInformationJobObj, uintptr(job), jobInfoBasicAccounting,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0); err != nil {
		return 0, err
	}
	return info.ActiveProcesses, nil
}

func terminateJob(job syscall.Handle) error {
	_, err := call(pTerminateJobObject, uintptr(job), forcedExitCode)
	return err
}

// requestBreak sends CTRL_BREAK to the process group group. It fails when the
// caller has no console.
func requestBreak(group int) error {
	_, err := call(pGenerateConsoleCtrlEvent, ctrlBreakEvent, uintptr(group))
	return err
}

// assignPID puts the process pid into job. The caller holds a handle to the
// process (os.Process), so the pid cannot be recycled while this runs.
func assignPID(job syscall.Handle, pid int) error {
	proc, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("OpenProcess: %w", err)
	}
	defer closeHandle(proc)
	_, err = call(pAssignProcessToJobObject, uintptr(job), uintptr(proc))
	return err
}

// resumePID resumes the threads of a process created with CREATE_SUSPENDED.
// os/exec exposes no primary-thread handle, so the threads of the new process
// are found with a snapshot; a suspended process has exactly one.
func resumePID(pid int) error {
	snap, _, err := pCreateToolhelp32Snapshot.Call(th32csSnapThread, 0)
	if syscall.Handle(snap) == syscall.InvalidHandle {
		return fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer closeHandle(syscall.Handle(snap))
	entry := threadEntry{Size: uint32(unsafe.Sizeof(threadEntry{}))}
	resumed := 0
	next := pThread32First
	for {
		if r, _, _ := next.Call(snap, uintptr(unsafe.Pointer(&entry))); r == 0 {
			break
		}
		next = pThread32Next
		if entry.OwnerProcessID != uint32(pid) {
			continue
		}
		if err := resumeThread(entry.ThreadID); err != nil {
			return err
		}
		resumed++
	}
	if resumed == 0 {
		return fmt.Errorf("resuming process %d: no thread found", pid)
	}
	return nil
}

func resumeThread(id uint32) error {
	h, err := call(pOpenThread, threadSuspendResume, 0, uintptr(id))
	if err != nil {
		return err
	}
	defer closeHandle(syscall.Handle(h))
	if n, _, err := pResumeThread.Call(h); n == resumeFailed {
		return fmt.Errorf("ResumeThread: %w", err)
	}
	return nil
}

// closeHandle releases a handle we own; a failure leaves nothing to recover.
func closeHandle(h syscall.Handle) { _ = syscall.CloseHandle(h) }
