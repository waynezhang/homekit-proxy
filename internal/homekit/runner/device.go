package runner

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/waynezhang/homekit-proxy/internal/config"
	ch "github.com/waynezhang/homekit-proxy/internal/homekit/characteristics"
	"github.com/waynezhang/homekit-proxy/internal/utils"
)

// Device is an accessory, for automations that set several of its
// characteristics: with its setall command in one call when it has one,
// otherwise with each characteristic's own set command.
type Device struct {
	SetAll string
	Chars  []*CharacteristicRunner // in device.yaml order
}

// Fields returns the names values are keyed by: the setall placeholders, or
// the types of the characteristics that can be set.
func (d *Device) Fields() []string {
	if d.SetAll != "" {
		return config.SetAllPlaceholders(d.SetAll)
	}
	var names []string
	for _, c := range d.Chars {
		if c.Config.Set != "" {
			names = append(names, c.Config.Type)
		}
	}
	return names
}

type update struct {
	c     *CharacteristicRunner
	v     any
	param string
}

// plan checks values and returns the setall command, empty without one, and
// the characteristics that change. Keys match case-insensitively: viper
// lowercases map keys. Each value is parsed with its characteristic's type and
// serialized again, so only a typed value reaches sh. With setall every field
// is required, since the command takes them all; without, any non-empty subset.
func (d *Device) plan(values map[string]string) (string, []update, error) {
	names := d.Fields()
	for k := range values {
		if !containsFold(names, k) {
			return "", nil, fmt.Errorf("%s is not a setting of this device", k)
		}
	}

	var replace []string
	var updates []update
	for _, n := range names {
		raw, ok := lookupFold(values, n)
		if !ok || raw == "" {
			if d.SetAll != "" {
				return "", nil, fmt.Errorf("a value for %s is required", n)
			}
			continue
		}
		typ, targets := n, []string{n}
		if d.SetAll != "" && n == config.TemperaturePlaceholder {
			mode, _ := lookupFold(values, "TargetHeaterCoolerState")
			typ, targets = "CoolingThresholdTemperature", thresholdTypes(mode)
		}
		v := ch.ParseValueFromCommandLine(raw, typ)
		if v == nil {
			return "", nil, fmt.Errorf("invalid value %q for %s", raw, n)
		}
		param := ch.ConvertValueToCommandLine(v, typ)
		replace = append(replace, "{"+n+"}", param)
		for _, c := range d.Chars {
			if containsFold(targets, c.Config.Type) {
				updates = append(updates, update{c, v, param})
			}
		}
	}
	if len(updates) == 0 && d.SetAll == "" {
		return "", nil, errors.New("set at least one value")
	}
	if d.SetAll == "" {
		return "", updates, nil
	}
	return strings.NewReplacer(replace...).Replace(d.SetAll), updates, nil
}

// Check reports values Run would reject, without running anything.
func (d *Device) Check(values map[string]string) error {
	_, _, err := d.plan(values)
	return err
}

// Run sets values. With setall it runs one command, with timeout, and on
// success makes every value current. Without, it sets each characteristic in
// device.yaml order; one failing does not stop the others, and the error
// names every failure.
func (d *Device) Run(values map[string]string, timeout time.Duration) error {
	cmd, updates, err := d.plan(values)
	if err != nil {
		return err
	}
	if cmd != "" {
		if _, err := utils.Exec(cmd, timeout); err != nil {
			return err
		}
		for _, u := range updates {
			u.c.applied(u.v, u.param)
		}
		return nil
	}
	var errs []error
	for _, u := range updates {
		if err := u.c.SetFromAPI(u.v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", u.c.Config.Type, err))
		}
	}
	return errors.Join(errs...)
}

// thresholdTypes returns the thresholds the target temperature sets in mode.
func thresholdTypes(mode string) []string {
	switch strings.TrimSpace(mode) {
	case "TargetHeaterCoolerStateCool":
		return []string{"CoolingThresholdTemperature"}
	case "TargetHeaterCoolerStateHeat":
		return []string{"HeatingThresholdTemperature"}
	}
	return []string{"CoolingThresholdTemperature", "HeatingThresholdTemperature"}
}

func lookupFold(m map[string]string, key string) (string, bool) {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
