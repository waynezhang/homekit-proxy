package actionlog

import (
	"path/filepath"
	"strconv"
	"strings"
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

func TestPruneKeepsRecentEntriesAutomationsAndLatestValues(t *testing.T) {
	al, err := New(filepath.Join(t.TempDir(), "action_log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()

	old := time.Now().AddDate(0, 0, -100)
	insert := func(entity, typ, value string, at time.Time) {
		t.Helper()
		if _, err := al.db.Exec(`INSERT INTO action_logs (entity_id, characteristic_type, new_value, timestamp) VALUES (?, ?, ?, ?)`,
			entity, typ, value, at); err != nil {
			t.Fatal(err)
		}
	}

	// A sensor with old and recent readings: only the old ones go.
	insert("客厅 - CurrentTemperature", "CurrentTemperature", "15.0", old)
	insert("客厅 - CurrentTemperature", "CurrentTemperature", "15.5", old.Add(time.Hour))
	insert("客厅 - CurrentTemperature", "CurrentTemperature", "16.0", time.Now())
	// A light that last changed long ago: its latest value stays.
	insert("门灯 - On", "On", "false", old)
	insert("门灯 - On", "On", "true", old.Add(time.Hour))
	// Automation records are never pruned.
	insert("Automation 1", "automation", "enable", old)
	insert(AutomationEntityID(1), "automation_run", "success", old)
	insert(AutomationEntityID(1), "automation_run", "failed", old.Add(time.Hour))

	deleted, err := al.Prune(Retention{SensorDays: 90, OtherDays: 90})
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 3 {
		t.Errorf("deleted %d entries, want 3", deleted)
	}

	var left []string
	rows, err := al.db.Query(`SELECT entity_id || '=' || new_value FROM action_logs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		rows.Scan(&s)
		left = append(left, s)
	}
	want := []string{
		"客厅 - CurrentTemperature=16.0",
		"门灯 - On=true",
		"Automation 1=enable",
		AutomationEntityID(1) + "=success",
		AutomationEntityID(1) + "=failed",
	}
	if strings.Join(left, ", ") != strings.Join(want, ", ") {
		t.Errorf("left %v, want %v", left, want)
	}
	if !al.GetAutomationEnabled(1, false) {
		t.Error("automation 1 lost its enabled state")
	}
}

func TestPruneWithZeroDaysKeepsEverything(t *testing.T) {
	al, err := New(filepath.Join(t.TempDir(), "action_log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()
	al.LogAction("a", "On", "true")
	if n, err := al.Prune(Retention{}); err != nil || n != 0 {
		t.Fatalf("Prune with no retention = %d, %v; want 0, nil", n, err)
	}
}

func TestPruneKeepsSensorDataForeverWhileOtherHistoryExpires(t *testing.T) {
	al, err := New(filepath.Join(t.TempDir(), "action_log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()

	old := time.Now().AddDate(-1, 0, 0)
	for i, e := range []struct{ entity, typ, value string }{
		{"客厅 - CurrentTemperature", "CurrentTemperature", "15.0"},
		{"客厅 - CurrentRelativeHumidity", "CurrentRelativeHumidity", "60"},
		{"门灯 - On", "On", "true"},
		{"客厅空调 - Active", "Active", "1"},
	} {
		// Two old entries each, so the older one is not protected as the latest.
		for j := 0; j < 2; j++ {
			at := old.Add(time.Duration(i*2+j) * time.Minute)
			if _, err := al.db.Exec(`INSERT INTO action_logs (entity_id, characteristic_type, new_value, timestamp) VALUES (?, ?, ?, ?)`,
				e.entity, e.typ, e.value, at); err != nil {
				t.Fatal(err)
			}
		}
	}

	deleted, err := al.Prune(Retention{SensorDays: 0, OtherDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 2 {
		t.Errorf("deleted %d entries, want 2 (the older light and AC entries)", deleted)
	}
	count := func(typ string) (n int) {
		al.db.QueryRow(`SELECT COUNT(*) FROM action_logs WHERE characteristic_type = ?`, typ).Scan(&n)
		return
	}
	for typ, want := range map[string]int{"CurrentTemperature": 2, "CurrentRelativeHumidity": 2, "On": 1, "Active": 1} {
		if got := count(typ); got != want {
			t.Errorf("%s: %d entries left, want %d", typ, got, want)
		}
	}
}
