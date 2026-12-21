package homekit

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/brutella/hap/accessory"
	"github.com/brutella/hap/service"
	"github.com/waynezhang/homekit-proxy/internal/actionlog"
	"github.com/waynezhang/homekit-proxy/internal/config"
	"github.com/waynezhang/homekit-proxy/internal/homekit/characteristics"
	"github.com/waynezhang/homekit-proxy/internal/homekit/runner"
)

type rootBridge struct {
	b           *accessory.Bridge
	accessories []*accessory.A
	runners     []*runner.CharacteristicRunner
	setAlls     map[int]*runner.SetAll // by accessory id
}

func parseConfig(cfg *config.Config, actionLog *actionlog.ActionLog) *rootBridge {
	bridge := accessory.NewBridge(accessory.Info{
		Name: cfg.Bridge.Name,
	})
	bridge.Id = 1

	accessories := []*accessory.A{}
	runners := []*runner.CharacteristicRunner{}
	setAlls := map[int]*runner.SetAll{}
	nextId := 1
	for _, ac := range cfg.Accessories {
		a := accessoryFromConfig(ac)
		accessories = append(accessories, a)
		first := len(runners)

		for _, sc := range ac.Services {
			s := service.New(sc.TypeString)
			a.Id = uint64(ac.Id)
			a.AddS(s)

			for _, cc := range sc.Characteristics {
				c := characteristics.NewCharacteristic(cc)
				if c == nil {
					slog.Error("Unsupported Characteristics type", "type", cc.Type)
					continue
				}

				s.AddC(c)

				name := ac.Name + " - " + cc.Type
				runner := runner.NewCharacteristicRunner(name, ac.Area, ac.Icon, &cc, c, actionLog)
				runner.Id = nextId
				runner.AccessoryId = ac.Id
				nextId++
				runners = append(runners, runner)
			}
		}
		if ac.SetAll != "" {
			setAlls[ac.Id] = &runner.SetAll{Cmd: ac.SetAll, Chars: runners[first:len(runners):len(runners)]}
		}
	}

	return &rootBridge{
		b:           bridge,
		accessories: accessories,
		runners:     runners,
		setAlls:     setAlls,
	}
}

func accessoryFromConfig(ac *config.AccessoriesConfig) *accessory.A {
	return accessory.New(
		accessory.Info{
			Name: ac.Name,
		},
		byte(ac.TypeByte),
	)
}

func automationRunnersFromConfig(cs []*config.AutomationConfig, root *rootBridge, ntfyConfig *config.NtfyConfig, actionLog *actionlog.ActionLog) []*runner.AutomationRunner {
	runners := []*runner.AutomationRunner{}

	for _, a := range cs {
		r := runner.AutomationRunner{Config: a, ActionLog: actionLog, NtfyTopic: ntfyConfig.Topic}
		r.Config.Enabled = a.Enabled
		// A missing device fails each run, with the reason, rather than
		// rejecting the config: removing a device must not block reloads.
		if len(a.Values) > 0 {
			if r.SetAll = root.setAlls[a.Accessory]; r.SetAll == nil {
				slog.Error("[Automation] Device has no setall command", "id", a.Id, "accessory", a.Accessory)
			} else {
				a.Values = canonicalValues(a.Values, config.SetAllPlaceholders(r.SetAll.Cmd))
			}
		} else if a.Accessory != 0 {
			if r.Target = findCharacteristic(root.runners, a.Accessory, a.Characteristic); r.Target == nil {
				slog.Error("[Automation] Device not found", "id", a.Id, "accessory", a.Accessory, "characteristic", a.Characteristic)
			}
		}
		// The last run is otherwise kept only in memory, so after a restart a
		// daily automation would show "Never" until it next ran.
		if at, ok, found, err := actionLog.LastAutomationRun(a.Id); err != nil {
			slog.Error("[Automation] Failed to read last run", "id", a.Id, "err", err)
		} else if found {
			r.LastRun = at
			if !ok {
				r.LastError = errors.New("the last run failed")
			}
		}
		runners = append(runners, &r)
	}

	return runners
}

// canonicalValues renames the keys of values to the placeholder names they
// match: viper lowercases map keys, and the web UI needs the real names.
func canonicalValues(values map[string]string, names []string) map[string]string {
	out := make(map[string]string, len(values))
	for k, v := range values {
		for _, n := range names {
			if strings.EqualFold(k, n) {
				k = n
			}
		}
		out[k] = v
	}
	return out
}

// findCharacteristic returns the characteristic of type typ of the accessory
// with id accessory, or nil.
func findCharacteristic(chars []*runner.CharacteristicRunner, accessory int, typ string) *runner.CharacteristicRunner {
	for _, c := range chars {
		if c.AccessoryId == accessory && c.Config.Type == typ {
			return c
		}
	}
	return nil
}
