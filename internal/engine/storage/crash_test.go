package storage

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

// TestCrashRecovery_RealProcessKill is the Storage-level counterpart to
// internal/engine/wal's crash test: it execs this test binary as a
// subprocess, has it perform real Storage.Put calls continuously, and
// SIGKILLs it mid-write — a genuine, uncatchable OS-level crash, not a
// simulated one. It then opens the same directory in this process and
// verifies full end-to-end recovery through the public Storage API
// (not just the WAL layer in isolation).
func TestCrashRecovery_RealProcessKill(t *testing.T) {
	if os.Getenv("GO_WANT_STORAGE_CRASH_HELPER") == "1" {
		runStorageCrashHelper()
		return
	}

	dir := t.TempDir()

	cmd := exec.Command(os.Args[0], "-test.run=TestCrashRecovery_RealProcessKill")
	cmd.Env = append(os.Environ(),
		"GO_WANT_STORAGE_CRASH_HELPER=1",
		"STORAGE_CRASH_HELPER_DIR="+dir,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe() error: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting helper subprocess: %v", err)
	}

	buf := make([]byte, 64)
	n, _ := stdout.Read(buf)
	if n == 0 {
		t.Fatal("helper process produced no output before being killed")
	}
	time.Sleep(200 * time.Millisecond)

	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatalf("sending SIGKILL: %v", err)
	}
	_ = cmd.Wait()

	ctx := context.Background()
	s, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() after real process kill returned an error, want successful recovery: %v", err)
	}
	defer s.Close()

	// Every key the helper reports (via its last printed index before
	// being killed) is irrelevant here — what matters is that whatever
	// *was* durably written (i.e. Put returned successfully before the
	// kill) must be readable now, and the store must not be corrupted.
	// We verify this by scanning everything recovered and checking each
	// entry is internally self-consistent (key "k<i>" maps to value
	// "v<i>"), rather than asserting an exact count, since the exact
	// number of completed Puts before SIGKILL is inherently racy.
	scanner, err := s.NewScanner(ctx)
	if err != nil {
		t.Fatalf("NewScanner() error: %v", err)
	}
	count := 0
	for scanner.Next() {
		e := scanner.Entry()
		var i int
		if _, err := fmt.Sscanf(string(e.Key), "k%d", &i); err != nil {
			t.Fatalf("recovered unexpected key %q", e.Key)
		}
		wantVal := fmt.Sprintf("v%d", i)
		if string(e.Value) != wantVal {
			t.Fatalf("recovered key %q has value %q, want %q", e.Key, e.Value, wantVal)
		}
		count++
	}
	t.Logf("recovered %d consistent entries after a real SIGKILL mid-write", count)
	if count == 0 {
		t.Fatal("expected at least some entries to have survived the crash durably")
	}

	// Storage must remain usable after recovery.
	if err := s.Put(ctx, []byte("post-crash"), []byte("ok")); err != nil {
		t.Fatalf("Put() after recovery error: %v", err)
	}
	val, found, err := s.Get(ctx, []byte("post-crash"))
	if err != nil || !found || string(val) != "ok" {
		t.Fatalf("Get(post-crash) = %q found=%v err=%v", val, found, err)
	}
}

func runStorageCrashHelper() {
	dir := os.Getenv("STORAGE_CRASH_HELPER_DIR")
	ctx := context.Background()
	s, err := Open(ctx, dir, Options{MemtableThreshold: 4096})
	if err != nil {
		fmt.Println("open-error:" + err.Error())
		os.Exit(1)
	}
	defer s.Close()

	for i := 0; ; i++ {
		key := "k" + strconv.Itoa(i)
		val := "v" + strconv.Itoa(i)
		if err := s.Put(ctx, []byte(key), []byte(val)); err != nil {
			fmt.Println("put-error:" + err.Error())
			os.Exit(1)
		}
		if i == 0 {
			fmt.Println("ready")
		}
	}
}
