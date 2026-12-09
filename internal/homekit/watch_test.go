package homekit

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const testInterval = 40 * time.Millisecond

func startWatch(t *testing.T, content string) (string, <-chan struct{}) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "automation.yaml")
	write(t, path, content)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return path, watchFiles(ctx, testInterval, path)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func expectChange(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(20 * testInterval):
		t.Fatalf("%s: no change reported", what)
	}
}

func expectNoChange(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("%s: unexpected change reported", what)
	case <-time.After(10 * testInterval):
	}
}

func TestWatchReportsChange(t *testing.T) {
	path, ch := startWatch(t, "a")
	expectNoChange(t, ch, "before any change")
	write(t, path, "b")
	expectChange(t, ch, "after write")
	expectNoChange(t, ch, "after the change was reported")
}

func TestWatchIgnoresUnchangedContent(t *testing.T) {
	path, ch := startWatch(t, "a")
	write(t, path, "a") // same bytes, new modification time
	now := time.Now().Add(time.Hour)
	os.Chtimes(path, now, now)
	expectNoChange(t, ch, "after rewriting the same content")
}

// The old watcher stopped watching a file for good once it was deleted.
func TestWatchSurvivesDeleteAndRecreate(t *testing.T) {
	path, ch := startWatch(t, "a")

	os.Remove(path)
	expectChange(t, ch, "after delete")

	write(t, path, "b")
	expectChange(t, ch, "after recreate")

	write(t, path, "c")
	expectChange(t, ch, "after a later edit")
}

func TestWatchSurvivesReplaceByRename(t *testing.T) {
	path, ch := startWatch(t, "a")
	tmp := path + ".tmp"
	write(t, tmp, "b")
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	expectChange(t, ch, "after rename over the file")
}

// A file that is still being written is not reported until it settles, and a
// burst of saves leaves at most one pending notification.
func TestWatchWaitsForWritesToSettleAndCoalesces(t *testing.T) {
	path, ch := startWatch(t, "a")

	deadline := time.Now().Add(15 * testInterval)
	for i := 0; time.Now().Before(deadline); i++ {
		write(t, path, "partial "+string(rune('a'+i%26)))
		time.Sleep(testInterval / 4)
		select {
		case <-ch:
			t.Fatal("change reported while the file was still changing")
		default:
		}
	}

	write(t, path, "final")
	expectChange(t, ch, "after writes settled")
	expectNoChange(t, ch, "after the burst was reported")
}

func TestWatchCoalescesWhileReceiverIsBusy(t *testing.T) {
	path, ch := startWatch(t, "a")
	// Several settled changes while nobody reads the channel, as during a reload.
	for _, c := range []string{"b", "c", "d"} {
		write(t, path, c)
		time.Sleep(6 * testInterval)
	}
	expectChange(t, ch, "pending change")
	expectNoChange(t, ch, "only one notification should have been pending")
}

func TestWatchStopsWithContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automation.yaml")
	write(t, path, "a")
	ctx, cancel := context.WithCancel(context.Background())
	ch := watchFiles(ctx, testInterval, path)
	cancel()
	time.Sleep(3 * testInterval)
	write(t, path, "b")
	expectNoChange(t, ch, "after cancel")
}
