//go:build windows

package proc

import (
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
)

// jobInfoLimitKillOnClose is JobObjectExtendedLimitInformation (9) with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE (0x2000), so closing our last handle
// terminates every process still in the job, including grandchildren.
const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
)

// treeGuard owns a job object that holds the whole native process tree. The
// handle is read by Kill and cleared by the waiter goroutine, so both go through
// the mutex: a race here would either double-close or terminate the wrong job.
type treeGuard struct {
	mu sync.Mutex
	h  syscall.Handle
}

// extendedLimitInfo mirrors JOBOBJECT_EXTENDED_LIMIT_INFORMATION. IO_COUNTERS
// is six uint64s; a shorter struct makes SetInformationJobObject reject the
// call, which silently leaves the tree unattached and orphans it.
type extendedLimitInfo struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
	IOCounters              [6]uint64
	ProcessMemoryLimit      uintptr
	JobMemoryLimit          uintptr
	PeakProcessMemoryUsed   uintptr
	PeakJobMemoryUsed       uintptr
}

// attachTree puts the child in a kill-on-close job object. Every descendant it
// creates inherits the job, so one TerminateJobObject ends native work a bare
// Process.Kill would leave running, and losing this process closes the handle
// and takes the tree with it.
func attachTree(proc *os.Process) (*treeGuard, error) {
	job, err := attachTreePID(uint32(proc.Pid), 0, 0)
	runtime.KeepAlive(proc)
	return job, err
}

func attachTreePID(pid uint32, active uint32, memory uintptr) (*treeGuard, error) {
	h, _, err := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return nil, err
	}
	job := &treeGuard{h: syscall.Handle(h)}
	info := extendedLimitInfo{LimitFlags: jobObjectLimitKillOnJobClose}
	if active != 0 {
		info.LimitFlags |= windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS | windows.JOB_OBJECT_LIMIT_JOB_MEMORY
		info.ActiveProcessLimit, info.JobMemoryLimit = active, memory
	}
	if r, _, err := procSetInformationJobObject.Call(uintptr(job.h),
		jobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r == 0 {
		job.close()
		return nil, err
	}
	const processSetQuota = 0x0100
	const processTerminate = 0x0001
	ph, err := syscall.OpenProcess(processSetQuota|processTerminate, false, pid)
	if err != nil {
		job.close()
		return nil, err
	}
	defer syscall.CloseHandle(ph)
	if r, _, err := procAssignProcessToJobObject.Call(uintptr(job.h), uintptr(ph)); r == 0 {
		job.close()
		return nil, err
	}
	return job, nil
}

// handle is the live job handle, or 0 once it has been closed.
func (j *treeGuard) handle() syscall.Handle {
	if j == nil {
		return 0
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.h
}

// kill ends every process in the job.
func (j *treeGuard) kill() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h == 0 {
		return nil
	}
	r, _, err := procTerminateJobObject.Call(uintptr(j.h), 1)
	if r == 0 {
		return err
	}
	return nil
}

func (j *treeGuard) close() {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h != 0 {
		syscall.CloseHandle(j.h)
		j.h = 0
	}
}
