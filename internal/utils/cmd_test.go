package utils

import (
	"strings"
	"testing"
	"time"
)

func TestExecReturnsTrimmedStdout(t *testing.T) {
	out, err := Exec(`echo "  26.5 "; echo progress >&2`, time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "26.5" {
		t.Fatalf("got %q, want %q", out, "26.5")
	}
}

func TestExecErrorCarriesStderr(t *testing.T) {
	_, err := Exec(`echo "token rejected" >&2; exit 3`, time.Second)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "exit status 3") || !strings.Contains(err.Error(), "token rejected") {
		t.Fatalf("error should name the exit status and stderr, got %q", err)
	}
}

func TestExecTimeoutKillsTheWholePipeline(t *testing.T) {
	start := time.Now()
	// sleep runs as a child of sh and holds stdout open: killing only sh
	// would leave Run waiting on the pipe until sleep exits.
	_, err := Exec(`sleep 30 | cat`, 200*time.Millisecond)
	elapsed := time.Since(start)

	if err == nil || !strings.Contains(err.Error(), "timed out after 200ms") {
		t.Fatalf("expected a timeout error, got %v", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("Exec took %s; the pipeline was not killed", elapsed)
	}
}

func TestExecTruncatesLongStderr(t *testing.T) {
	_, err := Exec(`head -c 10000 /dev/zero | tr '\0' x >&2; exit 1`, time.Second)
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(err.Error()) > maxStderr+100 {
		t.Fatalf("error is %d bytes; stderr was not truncated", len(err.Error()))
	}
}
