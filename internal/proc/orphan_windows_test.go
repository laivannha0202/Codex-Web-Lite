//go:build windows

package proc

import (
	"context"
	"testing"
	"time"
)

// A job object that failed to configure leaves the tree unattached, so losing
// this process orphans a running tunnel-client. The limit flags must be
// accepted and losing every handle must end the child.
func TestJobObjectKillsTreeWhenHandleCloses(t *testing.T) {
	p, err := Start(context.Background(), "cmd.exe", "", []string{"/c", "ping -n 60 127.0.0.1 > nul"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.tree == nil {
		t.Fatal("child was started without a job object")
	}
	// Closing our only handle is exactly what a crash does.
	p.tree.close()
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("child survived the job handle closing")
	}
}
