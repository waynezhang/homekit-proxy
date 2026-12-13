package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRejectsNegativeOffset(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "device.yaml"), []byte("bridge:\n  name: test\n"), 0o644)
	os.WriteFile(AutomationFilePath(dir), []byte("automations:\n  - id: 3\n    cron: \"* * * * *\"\n    cmd: \"true\"\n    offset: -60\n"), 0o644)

	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "automation 3: offset must be 0 or more") {
		t.Fatalf("got %v, want an offset error", err)
	}
}
