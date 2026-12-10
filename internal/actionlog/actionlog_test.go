package actionlog

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"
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

func TestLastAutomationRun(t *testing.T) {
	al, err := New(filepath.Join(t.TempDir(), "action_log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()

	if _, _, found, err := al.LastAutomationRun(1); err != nil || found {
		t.Fatalf("never ran: found=%v err=%v", found, err)
	}

	al.LogAction(AutomationEntityID(1), "automation_run", "success")
	al.LogAction(AutomationEntityID(1), "automation", "disable") // not a run
	al.LogAction(AutomationEntityID(12), "automation_run", "failed")
	al.LogAction(AutomationEntityID(1), "automation_run", "failed")
	before := time.Now()
	al.LogAction(AutomationEntityID(1), "automation_run", "success")

	at, ok, found, err := al.LastAutomationRun(1)
	if err != nil || !found || !ok {
		t.Fatalf("found=%v ok=%v err=%v", found, ok, err)
	}
	if at.Before(before.Add(-time.Second)) || at.After(time.Now()) {
		t.Errorf("last run at %v, want about %v", at, before)
	}
	if _, ok, _, _ := al.LastAutomationRun(12); ok {
		t.Error("failed run reported as success")
	}
}
