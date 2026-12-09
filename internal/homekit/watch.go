package homekit

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"time"
)

// settlePolls is how many polls changed contents must stay the same for before
// the change is reported.
const settlePolls = 2

// watchFiles polls the given files and sends on the returned channel when their
// contents change. It replaces a watcher library that stopped watching a file
// for good once it was deleted, which happens whenever an editor, git or a sync
// tool replaces the file instead of rewriting it.
//
//   - Changes are detected by content, so a replaced, deleted and recreated, or
//     touched-but-unchanged file is handled correctly, whatever the file system's
//     timestamp resolution.
//   - A change is reported only once the contents have stayed the same for
//     settlePolls more polls, so a file caught mid-write is not reported until
//     it is complete.
//   - The channel holds at most one pending notification: a burst of saves
//     while a reload is in progress results in one more reload, not one each.
func watchFiles(ctx context.Context, interval time.Duration, paths ...string) <-chan struct{} {
	changed := make(chan struct{}, 1)

	// Taken before returning, so a change the caller makes right after this
	// call is measured against the contents as they were at the call.
	last := fingerprint(paths)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		var pending [sha256.Size]byte // changed contents waiting to settle
		stable := 0                   // polls for which pending has not changed

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}

			cur := fingerprint(paths)
			switch {
			case cur == last:
				stable = 0 // changed back, or never changed
			case stable == 0 || cur != pending:
				pending, stable = cur, 1 // changed; wait for it to settle
			case stable < settlePolls:
				stable++
			default:
				last, stable = cur, 0
				slog.Info("[FS] Config files changed")
				select {
				case changed <- struct{}{}:
				default: // a reload is already pending; it will read the latest files
				}
			}
		}
	}()

	return changed
}

// fingerprint hashes the contents of all paths. A missing file hashes
// differently from an empty one, so deleting and recreating a file counts as a
// change once it is back.
func fingerprint(paths []string) [sha256.Size]byte {
	h := sha256.New()
	for _, p := range paths {
		h.Write([]byte(p))
		h.Write([]byte{0})
		data, err := os.ReadFile(p)
		switch {
		case err == nil:
			h.Write([]byte{1})
			h.Write(data)
		case errors.Is(err, fs.ErrNotExist):
			h.Write([]byte{2})
		default:
			h.Write([]byte{3})
			h.Write([]byte(err.Error()))
		}
		h.Write([]byte{0})
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum
}
