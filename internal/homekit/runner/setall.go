package runner

import (
	"fmt"
	"strings"
	"time"

	"github.com/waynezhang/homekit-proxy/internal/config"
	ch "github.com/waynezhang/homekit-proxy/internal/homekit/characteristics"
	"github.com/waynezhang/homekit-proxy/internal/utils"
)

// SetAll is an accessory's setall command, which sets several of its
// characteristics at once.
type SetAll struct {
	Cmd   string
	Chars []*CharacteristicRunner // the accessory's
}

type setAllUpdate struct {
	c     *CharacteristicRunner
	v     any
	param string
}

// Build fills the command's placeholders from values. Keys match
// case-insensitively: viper lowercases map keys. Each value is parsed with its
// characteristic's type and serialized again, so only a typed value reaches sh.
// It also returns the characteristics the command changes, with their values.
func (s *SetAll) Build(values map[string]string) (string, []setAllUpdate, error) {
	names := config.SetAllPlaceholders(s.Cmd)
	for k := range values {
		if !containsFold(names, k) {
			return "", nil, fmt.Errorf("%s is not a setting of this device", k)
		}
	}

	var replace []string
	var updates []setAllUpdate
	for _, n := range names {
		raw, ok := lookupFold(values, n)
		if !ok || raw == "" {
			return "", nil, fmt.Errorf("a value for %s is required", n)
		}
		typ, targets := n, []string{n}
		if n == config.TemperaturePlaceholder {
			mode, _ := lookupFold(values, "TargetHeaterCoolerState")
			typ, targets = "CoolingThresholdTemperature", thresholdTypes(mode)
		}
		v := ch.ParseValueFromCommandLine(raw, typ)
		if v == nil {
			return "", nil, fmt.Errorf("invalid value %q for %s", raw, n)
		}
		param := ch.ConvertValueToCommandLine(v, typ)
		replace = append(replace, "{"+n+"}", param)
		for _, t := range targets {
			for _, c := range s.Chars {
				if c.Config.Type == t {
					updates = append(updates, setAllUpdate{c, v, param})
				}
			}
		}
	}
	return strings.NewReplacer(replace...).Replace(s.Cmd), updates, nil
}

// Run sets values with one command; on success they become the current
// values, as with SetFromAPI.
func (s *SetAll) Run(values map[string]string, timeout time.Duration) error {
	cmd, updates, err := s.Build(values)
	if err != nil {
		return err
	}
	if _, err := utils.Exec(cmd, timeout); err != nil {
		return err
	}
	for _, u := range updates {
		u.c.applied(u.v, u.param)
	}
	return nil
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
