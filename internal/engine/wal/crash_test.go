package wal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestCrashRecovery_RealProcessKill is a genuine OS-level crash test:
// it execs this same test binary as a subprocess (the standard Go
// "helper process" pattern, as used in net/http and os/exec's own
// tests), has it append WAL records continuously, and sends it
// SIGKILL — an uncatchable, uncancelable kill, not a simulated
// truncation — partway through. It then opens the WAL directory in
// this (parent) process and verifies recovery: Open succeeds, every
// replayed record is genuinely checksum-valid, LSNs are gap-free, and
// new appends can continue cleanly afterward.
func TestCrashRecovery_RealProcessKill(t *testing.T) {
	if os.Getenv("GO_WANT_WAL_CRASH_HELPER") == "1" {
		runWALCrashHelper()
		return
	}

	dir := t.TempDir()

	cmd := exec.Command(os.Args[0], "-test.run=TestCrashRecovery_RealProcessKill")
	cmd.Env = append(os.Environ(),
		"GO_WANT_WAL_CRASH_HELPER=1",
		"WAL_CRASH_HELPER_DIR="+dir,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe() error: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting helper subprocess: %v", err)
	}

	// Wait for the helper to report it has durably appended at least
	// one record, then let it run briefly longer so it's mid-write when
	// killed, rather than racing to kill it before it has written
	// anything at all.
	buf := make([]byte, 64)
	n, _ := stdout.Read(buf)
	if n == 0 {
		t.Fatal("helper process produced no output before being killed")
	}
	time.Sleep(150 * time.Millisecond)

	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatalf("sending SIGKILL to helper: %v", err)
	}
	_ = cmd.Wait() // expected to report "signal: killed"; not an error in this test

	// --- Recovery, in this (parent) process ---
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() after real process kill returned an error, want successful recovery: %v", err)
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() after crash recovery error: %v", err)
	}
	if len(records) == 0 {
		t.Fatal("expected at least some records to have survived the crash durably")
	}
	for i := 1; i < len(records); i++ {
		if records[i].LSN != records[i-1].LSN+1 {
			t.Fatalf("gap in recovered LSN sequence: %d then %d", records[i-1].LSN, records[i].LSN)
		}
	}
	t.Logf("recovered %d records (truncated tail present: %v) after a real SIGKILL mid-write", len(records), info.Truncated)

	// The WAL must be immediately usable for further writes after
	// recovery — this is what "recovery after restart" means in
	// practice, not just "can read old data".
	newLSN, err := w.Append(ctx, RecordPut, []byte("post-crash"), []byte("ok"))
	if err != nil {
		t.Fatalf("Append() after recovery error: %v", err)
	}
	if newLSN != info.LastLSN+1 {
		t.Errorf("post-recovery LSN = %d, want %d", newLSN, info.LastLSN+1)
	}
	w.Close()
}

// runWALCrashHelper is executed only inside the subprocess spawned by
// TestCrashRecovery_RealProcessKill above. It opens the WAL directory
// given via WAL_CRASH_HELPER_DIR and appends records as fast as
// possible until killed, printing a line to stdout after its first
// successful append so the parent knows it's safe to start the
// kill-timing countdown.
func runWALCrashHelper() {
	dir := os.Getenv("WAL_CRASH_HELPER_DIR")
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		fmt.Println("open-error:" + err.Error())
		os.Exit(1)
	}
	defer w.Close()

	for i := 0; ; i++ {
		_, err := w.Append(ctx, RecordPut, []byte("key-"+strconv.Itoa(i)), []byte("value-"+strconv.Itoa(i)))
		if err != nil {
			fmt.Println("append-error:" + err.Error())
			os.Exit(1)
		}
		if i == 0 {
			fmt.Println("ready")
		}
	}
}
