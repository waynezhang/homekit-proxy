package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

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
	// SetAll sets several characteristics in one command. Each {Type} in it is
	// replaced with the value for that characteristic type; {Temperature} with
	// the target temperature, which goes to the threshold matching the
	// {TargetHeaterCoolerState} value.
	SetAll string
}

// TemperaturePlaceholder in SetAll is the target temperature.
const TemperaturePlaceholder = "Temperature"

var placeholderRe = regexp.MustCompile(`\{(\w+)\}`)

// SetAllPlaceholders returns the placeholder names in a SetAll command, in
// order and without repeats.
func SetAllPlaceholders(cmd string) []string {
	var names []string
	for _, m := range placeholderRe.FindAllStringSubmatch(cmd, -1) {
		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	return names
}

// checkSetAll reports a SetAll that names something the accessory does not have.
func (ac *AccessoriesConfig) checkSetAll() error {
	names := SetAllPlaceholders(ac.SetAll)
	if ac.SetAll != "" && len(names) == 0 {
		return errors.New("setall has no {placeholder}")
	}
	for _, n := range names {
		if n == TemperaturePlaceholder {
			if !slices.Contains(names, "TargetHeaterCoolerState") {
				return errors.New("setall: {Temperature} needs {TargetHeaterCoolerState}, to know which threshold it sets")
			}
			continue
		}
		found := false
		for _, s := range ac.Services {
			for _, c := range s.Characteristics {
				found = found || c.Type == n
			}
		}
		if !found {
			return fmt.Errorf("setall: {%s} is not a characteristic of this accessory", n)
		}
	}
	return nil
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
	// Values set several characteristics in place of Characteristic and
	// Value: by placeholder with the accessory's SetAll command in one call, or
	// by characteristic type with each one's Set command.
	Values  map[string]string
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

	for _, ac := range deviceConfig.Accessories {
		if err := ac.checkSetAll(); err != nil {
			return config, fmt.Errorf("parse %s: accessory %d: %w", deviceFile, ac.Id, err)
		}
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
