package homekit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/brutella/hap"
	"github.com/waynezhang/homekit-proxy/internal/actionlog"
	"github.com/waynezhang/homekit-proxy/internal/auth"
	"github.com/waynezhang/homekit-proxy/internal/config"
	"github.com/waynezhang/homekit-proxy/internal/homekit/runner"
	"github.com/waynezhang/homekit-proxy/internal/utils"
)

type HMManager struct {
	cfgDir      string
	config      *config.Config
	server      *hap.Server
	root        *rootBridge
	automations []*runner.AutomationRunner
	actionLog   *actionlog.ActionLog
	authManager *auth.AuthManager
	startedAt   time.Time
}

const (
	// How often the config files are checked for changes. A change is applied
	// once the files have stayed the same for one more check.
	configPollInterval = 250 * time.Millisecond
	// Wait before restarting a server that stopped by itself, so a persistent
	// failure (port in use, network down) does not become a busy loop.
	restartDelay = 2 * time.Second
	// How often action log entries past their retention are deleted.
	actionLogPruneInterval = 24 * time.Hour
)

// Serve runs the server and reloads it whenever device.yaml or automation.yaml
// changes. A new config is loaded and checked while the current server keeps
// running; only if it is valid is the current server stopped, completely, and
// the new one started. An invalid config is logged and the current one kept.
func Serve(cfgDir string, dbPath string) {
	// Created once, so sessions, login lockouts and the database connection
	// survive reloads.
	authManager := auth.NewAuthManager(dbPath)
	actionLog, err := actionlog.New(filepath.Join(dbPath, "action_log.db"))
	utils.CheckFatalError(err, "[ActionLog] Failed to initialize action log")
	go pruneActionLog(actionLog, logRetention())

	// The enabled state of automations moved from the action log into
	// automation.yaml. Before the watcher starts, so it causes no reload.
	if n, err := config.MigrateEnabled(cfgDir, func(id int) bool { return actionLog.GetAutomationEnabled(id, false) }); err != nil {
		slog.Error("[Config] Failed to move automation enabled states into automation.yaml", "err", err)
	} else if n > 0 {
		slog.Info("[Config] Moved automation enabled states into automation.yaml", "automations", n)
	}

	// Watch before the first load, so a change made while loading is not missed.
	changes := watchFiles(context.Background(), configPollInterval,
		filepath.Join(cfgDir, "device.yaml"), filepath.Join(cfgDir, "automation.yaml"))

	build := func() (*HMManager, error) {
		return newManager(cfgDir, dbPath, actionLog, authManager)
	}

	m, err := build()
	utils.CheckFatalError(err, "[Config] Failed to load config")

	for {
		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan error, 1)
		go func(m *HMManager) { stopped <- m.run(ctx) }(m)

		next := waitForValidChange(changes, stopped, build)
		cancel()
		if next != nil {
			slog.Info("[Server] Reloading with the new config")
			<-stopped // the old server has released its port and stopped its runners
			m = next
			continue
		}

		// The server stopped by itself, e.g. because its port was in use.
		slog.Error("[Server] Restarting", "delay", restartDelay)
		time.Sleep(restartDelay)
		m = waitForValidConfig(changes, build)
	}
}

// waitForValidChange waits until the config files change to a valid config and
// returns a manager for it. Invalid configs are logged and skipped, leaving the
// running server alone. It returns nil if the running server stops first.
func waitForValidChange(changes <-chan struct{}, stopped <-chan error, build func() (*HMManager, error)) *HMManager {
	for {
		select {
		case <-changes:
			next, err := build()
			if err != nil {
				slog.Error("[Config] Config is invalid, keeping the running config until it is fixed", "err", err)
				continue
			}
			return next
		case err := <-stopped:
			slog.Error("[Server] Server stopped unexpectedly", "err", err)
			return nil
		}
	}
}

// waitForValidConfig builds a new manager, retrying on each config change and
// every restartDelay until it succeeds.
func waitForValidConfig(changes <-chan struct{}, build func() (*HMManager, error)) *HMManager {
	for {
		m, err := build()
		if err == nil {
			return m
		}
		slog.Error("[Config] Config is invalid, waiting for it to be fixed", "err", err)
		select {
		case <-changes:
		case <-time.After(restartDelay):
		}
	}
}

// newManager loads the config and builds a server for it, without starting
// anything, so it can run while the previous server is still serving.
func newManager(cfgDir string, dbPath string, actionLog *actionlog.ActionLog, authManager *auth.AuthManager) (*HMManager, error) {
	cfg, err := config.Load(cfgDir)
	if err != nil {
		return nil, err
	}
	root := parseConfig(&cfg, actionLog)
	automations := automationRunnersFromConfig(cfg.Automations, &cfg.Ntfy, actionLog)

	var w = slog.Info
	w("[Config] Bridge: ", "name", root.b.Name())
	for _, c := range root.runners {
		w("[Config]   Characteristic", "name", c.Name, "get", c.Config.Get, "set", c.Config.Set, "Poll", c.Config.Poll)
	}
	w("[Config] Automations:")
	for _, a := range automations {
		w("[Config]   Rule", "name", a.Config.Name, "cmd", a.Config.Cmd, "cron", a.Config.Cron, "offset", a.Config.Offset)
	}
	if cfg.Ntfy.Topic != "" {
		w("[Config] Ntfy Topic: ", "topic", cfg.Ntfy.Topic)
	}

	store := hap.NewFsStore(dbPath)
	server, err := hap.NewServer(store, root.b.A, root.accessories...)
	if err != nil {
		return nil, fmt.Errorf("build server: %w", err)
	}

	iface := os.Getenv("HOMEKIT_PROXY_IFACE")
	if iface != "" {
		slog.Info("[Server] Binding to iface", "iface", iface)
		server.Ifaces = []string{iface}
	}

	addr := os.Getenv("HOMEKIT_PROXY_BINDADDR")
	if addr != "" {
		slog.Info("[Server] Binding to addr", "addr", addr)
		server.Addr = addr
	}

	server.Pin = cfg.Bridge.PinCode
	slog.Info("[Server] PIN code", "pin", cfg.Bridge.PinCode)

	return &HMManager{
		cfgDir:      cfgDir,
		config:      &cfg,
		server:      server,
		root:        root,
		automations: automations,
		actionLog:   actionLog,
		authManager: authManager,
	}, nil
}

// run starts the runners and serves until ctx is cancelled or the server fails.
// When it returns, the listener is closed and the runners are stopping.
func (m *HMManager) run(ctx context.Context) error {
	m.startedAt = time.Now()

	for _, r := range m.root.runners {
		r.Start(ctx)
	}
	for _, r := range m.automations {
		r.Start(time.Now(), ctx)
	}

	m.startHealthCheckHandler()
	m.startAuthHandler()
	m.startAPIHandler()
	m.startUIHandler()

	err := m.server.ListenAndServe(ctx)
	slog.Info("[Server] Server is stopped", "reason", err)
	if err == nil && ctx.Err() == nil {
		err = errors.New("server stopped")
	}
	return err
}

// logRetention reads HOMEKIT_PROXY_SENSOR_RETENTION_DAYS and
// HOMEKIT_PROXY_LOG_RETENTION_DAYS. Unset or zero keeps that history forever.
func logRetention() actionlog.Retention {
	days := func(name string) int {
		v := os.Getenv(name)
		if v == "" {
			return 0
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			slog.Error("[ActionLog] "+name+" must be a whole number of days, 0 or more", "value", v)
			os.Exit(1)
		}
		return n
	}
	return actionlog.Retention{
		SensorDays: days("HOMEKIT_PROXY_SENSOR_RETENTION_DAYS"),
		OtherDays:  days("HOMEKIT_PROXY_LOG_RETENTION_DAYS"),
	}
}

// pruneActionLog deletes action log entries past their retention, now and
// then once a day. It does nothing when everything is kept forever.
func pruneActionLog(al *actionlog.ActionLog, r actionlog.Retention) {
	if r.SensorDays <= 0 && r.OtherDays <= 0 {
		return
	}
	for {
		n, err := al.Prune(r)
		if err != nil {
			slog.Error("[ActionLog] Pruning failed", "err", err)
		} else {
			slog.Info("[ActionLog] Pruned old entries", "deleted", n, "sensor_days", r.SensorDays, "other_days", r.OtherDays)
		}
		time.Sleep(actionLogPruneInterval)
	}
}

func (m *HMManager) runAutomation(id int) error {
	for _, r := range m.automations {
		if r.Config.Id == id {
			slog.Info("[Automation] Running automation", "id", id)
			_, err := utils.Exec(r.Config.Cmd, time.Duration(r.Config.Timeout)*time.Second)
			r.LastRun = time.Now()
			r.LastError = err
			return err
		}
	}
	return nil
}
