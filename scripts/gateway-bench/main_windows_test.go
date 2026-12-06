//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSampleCountsFixtureRoot(t *testing.T) {
	pid := uint32(os.Getpid())
	root := measure(pid)
	if root.Created == 0 || !root.Measured {
		t.Fatal("cannot measure the current Windows test process")
	}
	stats := summary{ObservedImages: make(map[string]int)}
	if err := sampleTree(&stats, map[uint32]uint64{pid: root.Created}, map[uint32]uint64{pid: root.CPU}); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if stats.PeakProcesses < 1 || stats.PeakWorkingSetBytes == 0 || stats.ObservedImages[filepath.Base(self)] != 1 {
		t.Fatalf("observed process tree did not contain the fixture root: %+v", stats)
	}
}
