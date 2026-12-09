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
}

type CharacteristicsStat struct {
	Id    int    `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	Min   string `json:"min"`
	Max   string `json:"max"`
	Step  string `json:"step"`
	Area  string `json:"area"`
	Icon  string `json:"icon"`
}

type Stat struct {
	Now             time.Time              `json:"now"`
	StartedAt       time.Time              `json:"started_at"` // changes on every config reload
	Name            string                 `json:"name"`
	Characteristics []*CharacteristicsStat `json:"characteristics"`
	Automations     []*AutomationStat      `json:"automations"`
}
