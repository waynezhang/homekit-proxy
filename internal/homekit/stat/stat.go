package stat

import "time"

type AutomationStat struct {
	Id        int       `json:"id"`
	Name      string    `json:"name"`
	Cmd       string    `json:"cmd"`
	Cron      string    `json:"cron"`
	Tolerance int       `json:"tolerance"`
	LastRun   time.Time `json:"last_run"`
	LastError string    `json:"last_error"`
	NextRun   time.Time `json:"next_run"`
	Enabled   bool      `json:"enabled"`
	Group     string    `json:"group"`
	// Set instead of Cmd when the automation sets a device.
	Accessory      int               `json:"accessory,omitempty"`
	Characteristic string            `json:"characteristic,omitempty"`
	Value          string            `json:"value,omitempty"`
	Values         map[string]string `json:"values,omitempty"`
}

// AccessoryStat lists the settings of an accessory's setall command.
type AccessoryStat struct {
	Id     int      `json:"id"`
	SetAll []string `json:"setall"`
}

type CharacteristicsStat struct {
	Id          int    `json:"id"`
	AccessoryId int    `json:"accessory_id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Value       string `json:"value"`
	Min         string `json:"min"`
	Max         string `json:"max"`
	Step        string `json:"step"`
	Area        string `json:"area"`
	Icon        string `json:"icon"`
}

type Stat struct {
	Now             time.Time              `json:"now"`
	StartedAt       time.Time              `json:"started_at"` // changes on every config reload
	Name            string                 `json:"name"`
	Characteristics []*CharacteristicsStat `json:"characteristics"`
	Automations     []*AutomationStat      `json:"automations"`
	Accessories     []*AccessoryStat       `json:"accessories"` // those with a setall command
}
