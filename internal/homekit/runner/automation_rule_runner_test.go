package runner

import (
	"os"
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

func TestSetAllRunsOneCommand(t *testing.T) {
	al, err := actionlog.New(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	newChar := func(typ string, c *characteristic.C) *CharacteristicRunner {
		return NewCharacteristicRunner("ac - "+typ, "", "", &config.CharacteristicsConfig{Type: typ}, c, al)
	}
	active, mode := characteristic.NewActive(), characteristic.NewTargetHeaterCoolerState()
	cool, heat := characteristic.NewCoolingThresholdTemperature(), characteristic.NewHeatingThresholdTemperature()
	sa := &Device{
		SetAll: "echo {Temperature} {TargetHeaterCoolerState} {Active} > " + out,
		Chars: []*CharacteristicRunner{newChar("Active", active.C), newChar("TargetHeaterCoolerState", mode.C),
			newChar("CoolingThresholdTemperature", cool.C), newChar("HeatingThresholdTemperature", heat.C)},
	}

	// Lowercase keys, as viper reads them.
	err = sa.Run(map[string]string{"temperature": "22", "targetheatercoolerstate": "TargetHeaterCoolerStateHeat", "active": "ActiveActive"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(out); string(got) != "22.00 TargetHeaterCoolerStateHeat ActiveActive\n" {
		t.Errorf("command got %q", got)
	}
	if heat.Value() != 22 || cool.Value() == 22 || active.Value() != characteristic.ActiveActive || mode.Value() != characteristic.TargetHeaterCoolerStateHeat {
		t.Errorf("values: heat %v cool %v active %v mode %v", heat.Value(), cool.Value(), active.Value(), mode.Value())
	}

	for name, values := range map[string]map[string]string{
		"missing":   {"Temperature": "28", "Active": "ActiveActive"},
		"injection": {"Temperature": "28; rm -rf /", "TargetHeaterCoolerState": "TargetHeaterCoolerStateHeat", "Active": "ActiveActive"},
		"unknown":   {"Temperature": "28", "TargetHeaterCoolerState": "TargetHeaterCoolerStateHeat", "Active": "ActiveActive", "Foo": "1"},
	} {
		if err := sa.Check(values); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Without setall, each chosen characteristic is set with its own command;
// those left out keep their value, and a failure does not stop the rest.
func TestDeviceWithoutSetAllSetsEach(t *testing.T) {
	al, err := actionlog.New(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	newChar := func(typ, set string, c *characteristic.C) *CharacteristicRunner {
		return NewCharacteristicRunner("fan - "+typ, "", "", &config.CharacteristicsConfig{Type: typ, Set: set}, c, al)
	}
	active, speed, mode := characteristic.NewActive(), characteristic.NewRotationSpeed(), characteristic.NewTargetHeaterCoolerState()
	d := &Device{Chars: []*CharacteristicRunner{
		newChar("Active", "echo > "+filepath.Join(dir, "active"), active.C),
		newChar("RotationSpeed", "false", speed.C), // always fails
		newChar("TargetHeaterCoolerState", "echo > "+filepath.Join(dir, "mode"), mode.C),
		newChar("CurrentTemperature", "", characteristic.NewCurrentTemperature().C), // read-only
	}}

	if got := d.Fields(); strings.Join(got, ",") != "Active,RotationSpeed,TargetHeaterCoolerState" {
		t.Errorf("fields = %v", got)
	}
	err = d.Run(map[string]string{"active": "ActiveActive", "RotationSpeed": "50", "TargetHeaterCoolerState": ""}, 0)
	if err == nil || !strings.Contains(err.Error(), "RotationSpeed") {
		t.Errorf("err = %v, want the RotationSpeed failure", err)
	}
	if active.Value() != characteristic.ActiveActive {
		t.Error("Active not set after the other setting failed")
	}
	if _, err := os.Stat(filepath.Join(dir, "mode")); err == nil {
		t.Error("an empty value ran its setter")
	}
	if err := d.Check(map[string]string{"Active": ""}); err == nil {
		t.Error("no values: no error")
	}
	if err := d.Check(map[string]string{"CurrentTemperature": "20"}); err == nil {
		t.Error("read-only characteristic: no error")
	}
}
