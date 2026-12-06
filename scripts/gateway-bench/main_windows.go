//go:build windows

// Command gateway-bench samples an owned Windows process tree without reading
// process arguments, environment variables or browser profile data.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel         = windows.NewLazySystemDLL("kernel32.dll")
	getMemory      = kernel.NewProc("K32GetProcessMemoryInfo")
	getHandleCount = kernel.NewProc("GetProcessHandleCount")
)

type memoryCounters struct {
	Size, PageFaults                         uint32
	PeakWorkingSet, WorkingSet               uintptr
	QuotaPeakPagedPool, QuotaPagedPool       uintptr
	QuotaPeakNonPagedPool, QuotaNonPagedPool uintptr
	PagefileUsage, PeakPagefileUsage         uintptr
}

type metrics struct {
	Created  uint64
	CPU      uint64 // 100 ns units
	Memory   uint64
	Handles  uint32
	Measured bool
}

type summary struct {
	Samples             int            `json:"samples"`
	PeakProcesses       int            `json:"peak_processes"`
	PeakWorkingSetBytes uint64         `json:"peak_working_set_bytes"`
	PeakHandles         uint64         `json:"peak_handles"`
	ObservedCPUms       float64        `json:"observed_cpu_ms"`
	AliveAtEnd          int            `json:"alive_at_end"`
	PartialSamples      int            `json:"partial_samples"`
	ObservedImages      map[string]int `json:"observed_images"`
}

func main() {
	roots := flag.String("pids", "", "comma-separated foreground fixture root PIDs")
	duration := flag.Duration("duration", 8*time.Second, "sampling duration")
	interval := flag.Duration("interval", 100*time.Millisecond, "sampling interval")
	flag.Parse()
	if err := run(*roots, *duration, *interval); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(rawPIDs string, duration, interval time.Duration) error {
	if duration < interval || duration > 5*time.Minute || interval < 25*time.Millisecond {
		return errors.New("provide a sample interval of at least 25ms and a duration up to 5m")
	}
	owned := make(map[uint32]uint64)
	previousCPU := make(map[uint32]uint64)
	for _, value := range strings.Split(rawPIDs, ",") {
		pid, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if err != nil || pid == 0 {
			return errors.New("provide one or more valid root PIDs with -pids")
		}
		m := measure(uint32(pid))
		if m.Created == 0 {
			return fmt.Errorf("cannot inspect root PID %d", pid)
		}
		owned[uint32(pid)], previousCPU[uint32(pid)] = m.Created, m.CPU
	}
	stats := summary{ObservedImages: make(map[string]int)}
	deadline := time.Now().Add(duration)
	for {
		if err := sampleTree(&stats, owned, previousCPU); err != nil {
			return err
		}
		if time.Until(deadline) <= interval {
			break
		}
		time.Sleep(interval)
	}
	return json.NewEncoder(os.Stdout).Encode(stats)
}

func sampleTree(stats *summary, owned map[uint32]uint64, previousCPU map[uint32]uint64) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entries := make(map[uint32]windows.ProcessEntry32)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); !errors.Is(err, windows.ERROR_NO_MORE_FILES); err = windows.Process32Next(snapshot, &entry) {
		if err != nil {
			return err
		}
		entries[entry.ProcessID] = entry
	}
	live := make(map[uint32]metrics)
	partial := false
	for pid, creation := range owned {
		if process, ok := entries[pid]; ok {
			if found := measure(pid); found.Created == creation {
				live[pid] = found
				if stats.Samples == 0 {
					stats.ObservedImages[windows.UTF16ToString(process.ExeFile[:])]++
				}
			} else if found.Created == 0 {
				partial = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for pid, process := range entries {
			parent, inside := live[process.ParentProcessID]
			if _, sampled := live[pid]; sampled || !inside {
				continue
			}
			m := measure(pid)
			partial = partial || m.Created == 0
			if m.Created < parent.Created {
				continue
			}
			live[pid] = m
			if owned[pid] != m.Created {
				owned[pid], previousCPU[pid] = m.Created, 0
				stats.ObservedImages[windows.UTF16ToString(process.ExeFile[:])]++
			}
			changed = true
		}
	}
	var memory, handles uint64
	for pid, m := range live {
		memory += m.Memory
		handles += uint64(m.Handles)
		partial = partial || !m.Measured
		if m.CPU >= previousCPU[pid] {
			stats.ObservedCPUms += float64(m.CPU-previousCPU[pid]) / 10000
			previousCPU[pid] = m.CPU
		}
	}
	if partial {
		stats.PartialSamples++
	}
	stats.Samples++
	stats.PeakWorkingSetBytes = max(stats.PeakWorkingSetBytes, memory)
	stats.PeakHandles = max(stats.PeakHandles, handles)
	stats.PeakProcesses = max(stats.PeakProcesses, len(live))
	stats.AliveAtEnd = len(live)
	return nil
}

func measure(pid uint32) metrics {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return metrics{}
	}
	defer windows.CloseHandle(h)
	var creation, exit, system, user windows.Filetime
	if windows.GetProcessTimes(h, &creation, &exit, &system, &user) != nil || ticks(exit) != 0 {
		return metrics{}
	}
	m := metrics{Created: ticks(creation), CPU: ticks(system) + ticks(user)}
	mem := memoryCounters{Size: uint32(unsafe.Sizeof(memoryCounters{}))}
	a, _, _ := getMemory.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size))
	b, _, _ := getHandleCount.Call(uintptr(h), uintptr(unsafe.Pointer(&m.Handles)))
	m.Measured, m.Memory = a != 0 && b != 0, uint64(mem.WorkingSet)
	return m
}

func ticks(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
