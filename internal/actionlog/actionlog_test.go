package actionlog

import (
	"path/filepath"
	"strconv"
	"testing"
)

func TestChartQueryReturnsNewestEntriesOldestFirst(t *testing.T) {
	al, err := New(filepath.Join(t.TempDir(), "action_log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()

	for i := 1; i <= 30; i++ {
		if err := al.LogAction("客厅 - CurrentTemperature", "CurrentTemperature", strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	al.LogAction("other", "CurrentTemperature", "99")

	logs, err := al.GetLogsByEntityAndCharacteristicType("客厅 - CurrentTemperature", "CurrentTemperature", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 10 {
		t.Fatalf("got %d entries, want 10", len(logs))
	}
	for i, l := range logs {
		if want := strconv.Itoa(21 + i); l.NewValue != want {
			t.Errorf("entry %d = %s, want %s (the newest 10, oldest first)", i, l.NewValue, want)
		}
		if i > 0 && logs[i-1].Timestamp.After(l.Timestamp) {
			t.Errorf("entries not in time order at %d", i)
		}
	}
}
