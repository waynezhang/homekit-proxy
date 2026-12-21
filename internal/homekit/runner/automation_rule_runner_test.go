package runner

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutella/hap/characteristic"
	"github.com/waynezhang/homekit-proxy/internal/actionlog"
	"github.com/waynezhang/homekit-proxy/internal/config"
)

func TestRunSetsTheTargetDevice(t *testing.T) {
	al, err := actionlog.New(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	c := characteristic.NewOn()
	target := NewCharacteristicRunner("lamp - On", "", "", &config.CharacteristicsConfig{Type: "On", Set: "echo > " + out}, c.C, al)

	r := &AutomationRunner{Config: &config.AutomationConfig{Accessory: 1, Characteristic: "On", Value: "true"}, Target: target}
	if err := r.Run(); err != nil {
		t.Fatal(err)
	}
	if !c.Value() {
		t.Error("HomeKit value not updated")
	}

	r.Config.Value = "maybe"
	if err := r.Run(); err == nil || !strings.Contains(err.Error(), "invalid value") {
		t.Errorf("bad value: err = %v", err)
	}

	r.Target = nil
	if err := r.Run(); err == nil || !strings.Contains(err.Error(), "no On characteristic") {
		t.Errorf("missing device: err = %v", err)
	}
}
