package config

import (
	"fmt"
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

func TestLoadChecksSetAll(t *testing.T) {
	const device = "accessories:\n  - id: 7\n    setall: %q\n    services:\n      - characteristics:\n          - type: Active\n          - type: TargetHeaterCoolerState\n"
	for setall, want := range map[string]string{
		"x {Active} {TargetHeaterCoolerState} {Temperature}": "",
		"x {Active} {Temperature}":                           "needs {TargetHeaterCoolerState}",
		"x {RotationSpeed}":                                  "{RotationSpeed} is not a characteristic",
		"x":                                                  "has no {placeholder}",
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "device.yaml"), []byte(fmt.Sprintf(device, setall)), 0o644)
		os.WriteFile(AutomationFilePath(dir), []byte("automations: []\n"), 0o644)
		_, err := Load(dir)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("setall %q: err = %v, want %q", setall, err, want)
		}
	}
}
