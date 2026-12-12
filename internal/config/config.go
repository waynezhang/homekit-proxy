package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/viper"
	"github.com/waynezhang/homekit-proxy/internal/actionlog"
)

type Config struct {
	Bridge      BridgeConfig
	Ntfy        NtfyConfig
	Accessories []*AccessoriesConfig
	Automations []*AutomationConfig
	actionLog   *actionlog.ActionLog
}

type NtfyConfig struct {
	Topic string
}

type BridgeConfig struct {
	Name    string
	PinCode string
}

type AccessoriesConfig struct {
	Id       int
	Name     string
	TypeByte int
	Area     string
	Icon     string
	Services []ServicesConfig
}

type ServicesConfig struct {
	TypeString      string
	Characteristics []CharacteristicsConfig
}

type CharacteristicsConfig struct {
	Type string
	Poll int
	Set  string
	Get  string
	Min  int
	Max  int
	Step int
	// Timeout is how many seconds the getter or setter may run before it is
	// killed. Zero means utils.DefaultTimeout.
	Timeout int
}

type AutomationConfig struct {
	Name    string
	Cron    string
	Cmd     string
	Offset  int
	Enabled bool
	Id      int
	Group   string
	// Timeout is how many seconds cmd may run before it is killed. Zero means
	// utils.DefaultTimeout.
	Timeout int
}

// Load reads device.yaml and automation.yaml from configDir. It returns an
// error instead of exiting, so a reload with a broken file can keep the
// running config.
func Load(configDir string, actionLog *actionlog.ActionLog) (Config, error) {
	config := Config{}

	deviceFile := filepath.Join(configDir, "device.yaml")
	vDevice := viper.New()
	vDevice.SetConfigFile(deviceFile)
	if err := vDevice.ReadInConfig(); err != nil {
		return config, fmt.Errorf("parse %s: %w", deviceFile, err)
	}

	var deviceConfig struct {
		Bridge      BridgeConfig
		Accessories []*AccessoriesConfig
	}
	if err := vDevice.Unmarshal(&deviceConfig); err != nil {
		return config, fmt.Errorf("parse %s: %w", deviceFile, err)
	}

	config.Bridge = deviceConfig.Bridge
	config.Accessories = deviceConfig.Accessories

	if ntfyTopic := os.Getenv("HOMEKIT_PROXY_NTFY_TOPIC"); ntfyTopic != "" {
		config.Ntfy.Topic = ntfyTopic
	}

	automationFile := filepath.Join(configDir, "automation.yaml")
	vAutomation := viper.New()
	vAutomation.SetConfigFile(automationFile)
	if err := vAutomation.ReadInConfig(); err != nil {
		return config, fmt.Errorf("parse %s: %w", automationFile, err)
	}

	var automationConfig struct {
		Automations []*AutomationConfig
	}
	if err := vAutomation.Unmarshal(&automationConfig); err != nil {
		return config, fmt.Errorf("parse %s: %w", automationFile, err)
	}

	config.Automations = automationConfig.Automations
	config.actionLog = actionLog

	// Load automation enabled state from action log
	for _, a := range config.Automations {
		a.Enabled = actionLog.GetAutomationEnabled(a.Id, false)
	}

	return config, nil
}

func (cfg *Config) SetAutomationEnabled(id int, enabled bool) {
	for _, a := range cfg.Automations {
		if a.Id == id {
			a.Enabled = enabled
			cfg.actionLog.LogAutomationEnabled(id, enabled)
			break
		}
	}
}
