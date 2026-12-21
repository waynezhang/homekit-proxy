package runner

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/bradhe/cadence"
	"github.com/waynezhang/homekit-proxy/internal/actionlog"
	"github.com/waynezhang/homekit-proxy/internal/config"
	ch "github.com/waynezhang/homekit-proxy/internal/homekit/characteristics"
	"github.com/waynezhang/homekit-proxy/internal/utils"
)

type AutomationRunner struct {
	Id        int
	Config    *config.AutomationConfig
	LastRun   time.Time
	LastError error
	NextRun   time.Time
	ActionLog *actionlog.ActionLog
	NtfyTopic string
	// Target is the characteristic Config.Accessory and Config.Characteristic
	// name, nil when they name none.
	Target *CharacteristicRunner
	// SetAll is the setall command of Config.Accessory, nil when it has none.
	SetAll *SetAll
}

// Run carries out the automation once: sets its device, or runs its command.
func (r *AutomationRunner) Run() error {
	if r.Config.Accessory == 0 {
		_, err := utils.Exec(r.Config.Cmd, time.Duration(r.Config.Timeout)*time.Second)
		return err
	}
	if len(r.Config.Values) > 0 {
		if r.SetAll == nil {
			return fmt.Errorf("accessory %d has no setall command", r.Config.Accessory)
		}
		return r.SetAll.Run(r.Config.Values, time.Duration(r.Config.Timeout)*time.Second)
	}
	if r.Target == nil {
		return fmt.Errorf("accessory %d has no %s characteristic", r.Config.Accessory, r.Config.Characteristic)
	}
	v := ch.ParseValueFromCommandLine(r.Config.Value, r.Target.Config.Type)
	if v == nil {
		return fmt.Errorf("invalid value %q for %s", r.Config.Value, r.Target.Config.Type)
	}
	return r.Target.SetFromAPI(v)
}

func (r *AutomationRunner) Start(t time.Time, ctx context.Context) {
	now := time.Now()

	next, ref, err := nextRunTime(r.Config.Cron, r.Config.Offset, t)
	if err != nil {
		slog.Error("[Automation] Failed to start automation rule", "name", r.Config.Name, "err", err)
		return
	}

	r.NextRun = next

	slog.Info("[Automation] Scheduling next run time", "rule", r.Config.Name, "time", next)
	// On reload, drop the pending run instead of keeping the timer until it
	// fires. context.AfterFunc needs no goroutine; the timer unregisters it.
	// A negative offset can make the delay negative, firing the timer at once,
	// so the callback waits until stopOnCancel is set.
	ready := make(chan struct{})
	var stopOnCancel func() bool
	timer := time.AfterFunc(next.Sub(now), func() {
		<-ready
		stopOnCancel()
		select {
		case <-ctx.Done():
			slog.Info("[Automation] Context is done, cancelling", "name", r.Config.Name, "cmd", r.Config.Cmd)
		default:
			if r.Config.Enabled {
				slog.Info("[Automation] Running automation task", "name", r.Config.Name, "cmd", r.Config.Cmd)

				err := r.Run()
				r.LastRun = time.Now()
				r.LastError = err
				result := "success"
				if err != nil {
					result = "failed"
				}
				r.ActionLog.LogAction(actionlog.AutomationEntityID(r.Config.Id), "automation_run", result)
				r.sendNtfyNotification()
			} else {
				slog.Info("[Automation] Skipping automation task", "name", r.Config.Name, "cmd", r.Config.Cmd)
			}

			r.Start(ref, ctx)
		}
	})
	stopOnCancel = context.AfterFunc(ctx, func() { timer.Stop() })
	close(ready)
}

func (r *AutomationRunner) sendNtfyNotification() {
	if r.NtfyTopic == "" {
		return
	}

	slog.Info("[Automation] Sending ntfy notification", "name", r.Config.Name, "topic", r.NtfyTopic)
	res, err := ntfyClient.Post(
		fmt.Sprintf("https://ntfy.sh/%s", r.NtfyTopic),
		"text/plain",
		strings.NewReader(fmt.Sprintf("Automation %s executed", r.Config.Name)),
	)
	if err != nil {
		slog.Error("[Automation] Failed to send ntfy notification", "name", r.Config.Name, "err", err)
		return
	}
	res.Body.Close()
}

// The next run is scheduled only after the notification, so a request must
// not be able to hang forever.
var ntfyClient = &http.Client{Timeout: 10 * time.Second}

func nextRunTime(cron string, offset int, ref time.Time) (time.Time, time.Time, error) {
	next, err := cadence.Next(cron, ref)
	if err != nil {
		return next, next, err
	}

	m := 0
	if offset != 0 {
		random := rand.New(rand.NewSource(ref.UnixNano()))
		m = random.Intn(offset*2) - offset
	}

	runTime := next.Add(time.Duration(m) * time.Second)

	return runTime, next, nil
}
