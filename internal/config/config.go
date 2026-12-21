package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/viper"
)

type Config struct {
	Bridge      BridgeConfig
	Ntfy        NtfyConfig
	Accessories []*AccessoriesConfig
	Automations []*AutomationConfig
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
	Name string
	Cron string
	Cmd  string
	// Accessory, Characteristic and Value set a device instead of running Cmd:
	// Value, in the form the device's set command takes, is written to the
	// accessory's characteristic of that type.
	Accessory      int
	Characteristic string
	Value          string
	Offset         int
	Enabled        bool
	Id             int
	Group          string
	// Timeout is how many seconds cmd may run before it is killed. Zero means
	// utils.DefaultTimeout.
	Timeout int
}

// Load reads device.yaml and automation.yaml from configDir. It returns an
// error instead of exiting, so a reload with a broken file can keep the
// running config.
func Load(configDir string) (Config, error) {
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

	for _, a := range automationConfig.Automations {
		// rand.Intn panics on a negative range, so this would crash the scheduler.
		if a.Offset < 0 {
			return config, fmt.Errorf("parse %s: automation %d: offset must be 0 or more", automationFile, a.Id)
		}
	}
	config.Automations = automationConfig.Automations

	return config, nil
}
