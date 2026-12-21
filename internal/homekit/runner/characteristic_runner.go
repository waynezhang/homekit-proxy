package runner

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/brutella/hap/characteristic"
	"github.com/waynezhang/homekit-proxy/internal/actionlog"
	"github.com/waynezhang/homekit-proxy/internal/config"
	ch "github.com/waynezhang/homekit-proxy/internal/homekit/characteristics"
	"github.com/waynezhang/homekit-proxy/internal/utils"
)

type CharacteristicRunner struct {
	Id          int
	AccessoryId int
	Name        string
	Area        string
	Icon        string
	Config      *config.CharacteristicsConfig
	C           *characteristic.C
	ActionLog   *actionlog.ActionLog

	mu        sync.Mutex // guards lastValue: the poller writes it while API requests read it
	lastValue any
}

func NewCharacteristicRunner(name string, area string, icon string, config *config.CharacteristicsConfig, c *characteristic.C, actionLog *actionlog.ActionLog) *CharacteristicRunner {
	r := &CharacteristicRunner{
		Name:      name,
		Area:      area,
		Icon:      icon,
		Config:    config,
		C:         c,
		ActionLog: actionLog,
	}

	r.C.OnCValueUpdate(func(c *characteristic.C, new, old interface{}, req *http.Request) {
		slog.Info("[Characteristics] Remote value changed", "name", r.Name, "new", new, "type", r.Config.Type, "hasReq", req != nil)
		if req == nil {
			return
		}

		param := ch.ConvertValueToCommandLine(new, r.Config.Type)
		if err := r.RunSetter(param); err != nil {
			slog.Error("[Characteristics] Setter failed, not logging action", "name", r.Name, "err", err)
			return
		}

		r.ActionLog.LogAction(r.Name, r.Config.Type, param)
	})

	return r
}

func (r *CharacteristicRunner) Start(ctx context.Context) {
	if len(r.Config.Get) == 0 {
		slog.Info("[Characteristics] No Getter, skip")
		return
	}

	interval := time.Duration(r.Config.Poll) * time.Second
	if interval <= 0 {
		// Without this, a missing or zero poll would run the getter in a busy loop.
		slog.Warn("[Characteristics] No poll interval set, polling every 60 seconds", "name", r.Name)
		interval = 60 * time.Second
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			r.runGetter()
			select {
			case <-ctx.Done():
				slog.Debug("[Characteristics] Stopped polling", "name", r.Name)
				return
			case <-ticker.C:
			}
		}
	}()
}

func (r *CharacteristicRunner) runGetter() {
	slog.Debug("[Characteristics] Updating status of " + r.Name)

	cmd := r.Config.Get
	output, err := utils.Exec(cmd, time.Duration(r.Config.Timeout)*time.Second)
	if err != nil {
		slog.Error("[Characteristics] Getter failed, skipping update", "name", r.Name, "err", err)
		return
	}

	val := ch.ParseValueFromCommandLine(output, r.Config.Type)
	if val != nil {
		r.mu.Lock()
		changed := r.lastValue != val
		r.lastValue = val
		r.mu.Unlock()
		if changed {
			slog.Info("[Characteristics] Setting remote value", "name", r.Name, "val", val)
			r.C.SetValueRequest(val, nil)
		}
		valStr := ch.ConvertValueToCommandLine(val, r.Config.Type)
		r.ActionLog.LogAction(r.Name, r.Config.Type, valStr)
	} else {
		slog.Error("[Characteristics] No value parsed")
	}
}

// SetFromAPI runs the setter for a value set in the web UI. On success the
// value becomes the current one right away, for the UI and for HomeKit, rather
// than at the next poll, and the change is logged like one made in HomeKit.
func (r *CharacteristicRunner) SetFromAPI(val any) error {
	param := ch.ConvertValueToCommandLine(val, r.Config.Type)
	if err := r.RunSetter(param); err != nil {
		return err
	}
	r.applied(val, param)
	return nil
}

// applied makes val, already set on the device, the current value.
func (r *CharacteristicRunner) applied(val any, param string) {
	r.mu.Lock()
	r.lastValue = val
	r.mu.Unlock()
	r.C.SetValueRequest(val, nil) // no request: HomeKit is told, the setter is not run again
	r.ActionLog.LogAction(r.Name, r.Config.Type, param)
}

func (r *CharacteristicRunner) RunSetter(param string) error {
	cmd := r.Config.Set + " " + param
	_, err := utils.Exec(cmd, time.Duration(r.Config.Timeout)*time.Second)
	return err
}

// GetLastValue returns the value the getter last produced, or nil if it has
// not produced one yet. It never runs the getter itself: a getter can take
// minutes (a script installing its tools in a fresh container, a device that
// does not answer), and the web UI's requests would hang waiting for it.
func (r *CharacteristicRunner) GetLastValue() any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastValue
}
