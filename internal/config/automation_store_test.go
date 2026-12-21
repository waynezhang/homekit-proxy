package config

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

const sampleAutomations = `# Automations managed by homekit-proxy
automations:
  # Morning routine
  - id: 1
    name: "Morning"
    cron: "0 7 * * *" # every day at 7
    cmd: "echo morning"
    offset: 0
    group: "Daily"
  - id: 5
    name: "Other"
    cron: "* * * * *"
    cmd: "echo other"
    offset: 10
    group: "Other"
`

func writeSample(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(AutomationFilePath(dir), []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	return dir
}

// parse reads the file back the way the server does, through viper.
func parse(t *testing.T, dir string) []*AutomationConfig {
	t.Helper()
	v := viper.New()
	v.SetConfigFile(AutomationFilePath(dir))
	if err := v.ReadInConfig(); err != nil {
		t.Fatalf("viper read: %v", err)
	}
	var c struct{ Automations []*AutomationConfig }
	if err := v.Unmarshal(&c); err != nil {
		t.Fatalf("viper unmarshal: %v", err)
	}
	return c.Automations
}

func valid() AutomationInput {
	return AutomationInput{Name: "Night", Cron: "0 22 * * *", Cmd: "echo night", Offset: 30, Group: "Daily"}
}

func TestCreateAutomation(t *testing.T) {
	dir := writeSample(t, sampleAutomations)

	id, err := CreateAutomation(dir, valid())
	if err != nil {
		t.Fatal(err)
	}
	if id != 6 {
		t.Errorf("id = %d, want 6 (max existing id + 1)", id)
	}

	as := parse(t, dir)
	if len(as) != 3 {
		t.Fatalf("got %d automations, want 3", len(as))
	}
	got := as[2]
	if got.Id != 6 || got.Name != "Night" || got.Cron != "0 22 * * *" || got.Cmd != "echo night" || got.Offset != 30 || got.Group != "Daily" {
		t.Errorf("created automation = %+v", *got)
	}
}

func TestCreateAutomationInEmptyFile(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "null list": "automations:\n", "empty list": "automations: []\n"} {
		t.Run(name, func(t *testing.T) {
			dir := writeSample(t, content)
			id, err := CreateAutomation(dir, valid())
			if err != nil {
				t.Fatal(err)
			}
			if id != 1 {
				t.Errorf("id = %d, want 1", id)
			}
			if as := parse(t, dir); len(as) != 1 || as[0].Name != "Night" {
				t.Errorf("automations = %+v", as)
			}
		})
	}
}

func TestUpdateAutomationKeepsCommentsAndOthers(t *testing.T) {
	dir := writeSample(t, sampleAutomations)

	in := valid()
	in.Cmd = `say "hi" && echo 'done'` + "\nsecond line"
	if err := UpdateAutomation(dir, 1, in); err != nil {
		t.Fatal(err)
	}

	as := parse(t, dir)
	if as[0].Id != 1 || as[0].Name != "Night" || as[0].Cmd != in.Cmd {
		t.Errorf("updated automation = %+v", *as[0])
	}
	if as[1].Name != "Other" || as[1].Cmd != "echo other" || as[1].Offset != 10 {
		t.Errorf("untouched automation changed: %+v", *as[1])
	}

	raw, _ := os.ReadFile(AutomationFilePath(dir))
	for _, c := range []string{"# Automations managed by homekit-proxy", "# Morning routine", "# every day at 7"} {
		if !strings.Contains(string(raw), c) {
			t.Errorf("comment %q lost:\n%s", c, raw)
		}
	}
}

func TestUpdateAddsMissingKeys(t *testing.T) {
	dir := writeSample(t, "automations:\n  - id: 3\n    name: x\n    cron: \"* * * * *\"\n    cmd: y\n")
	if err := UpdateAutomation(dir, 3, valid()); err != nil {
		t.Fatal(err)
	}
	if a := parse(t, dir)[0]; a.Offset != 30 || a.Group != "Daily" {
		t.Errorf("automation = %+v", *a)
	}
}

func TestDeleteAutomation(t *testing.T) {
	dir := writeSample(t, sampleAutomations)
	if err := DeleteAutomation(dir, 1); err != nil {
		t.Fatal(err)
	}
	as := parse(t, dir)
	if len(as) != 1 || as[0].Id != 5 {
		t.Errorf("automations = %+v", as)
	}
}

func TestNotFound(t *testing.T) {
	dir := writeSample(t, sampleAutomations)
	if err := UpdateAutomation(dir, 99, valid()); !errors.Is(err, ErrAutomationNotFound) {
		t.Errorf("update: err = %v", err)
	}
	if err := DeleteAutomation(dir, 99); !errors.Is(err, ErrAutomationNotFound) {
		t.Errorf("delete: err = %v", err)
	}
}

func TestValidation(t *testing.T) {
	dir := writeSample(t, sampleAutomations)
	before, _ := os.ReadFile(AutomationFilePath(dir))

	cases := map[string]func(*AutomationInput){
		"no name":         func(in *AutomationInput) { in.Name = "  " },
		"multiline name":  func(in *AutomationInput) { in.Name = "a\nb" },
		"multiline group": func(in *AutomationInput) { in.Group = "a\nb" },
		"no cron":         func(in *AutomationInput) { in.Cron = "" },
		"bad cron":        func(in *AutomationInput) { in.Cron = "every blue moon" },
		"impossible date": func(in *AutomationInput) { in.Cron = "0 0 30 2 *" },
		"english phrase":  func(in *AutomationInput) { in.Cron = "every 5 minutes" },
		"english weekly":  func(in *AutomationInput) { in.Cron = "Every week" },
		"no cmd":          func(in *AutomationInput) { in.Cmd = "" },
		"long cmd":        func(in *AutomationInput) { in.Cmd = strings.Repeat("x", maxCmdLen+1) },
		"negative offset": func(in *AutomationInput) { in.Offset = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			in := valid()
			mutate(&in)
			var verr *ValidationError
			if _, err := CreateAutomation(dir, in); !errors.As(err, &verr) {
				t.Errorf("create: err = %v, want ValidationError", err)
			}
			if err := UpdateAutomation(dir, 1, in); !errors.As(err, &verr) {
				t.Errorf("update: err = %v, want ValidationError", err)
			}
		})
	}

	if after, _ := os.ReadFile(AutomationFilePath(dir)); string(after) != string(before) {
		t.Error("file changed after rejected input")
	}
}

func TestKeepsFileModeAndLeavesNoTempFiles(t *testing.T) {
	dir := writeSample(t, sampleAutomations)
	if _, err := CreateAutomation(dir, valid()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(AutomationFilePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %o, want 640", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("dir has %v, want only automation.yaml", names)
	}
}

func TestRejectsNonListAutomations(t *testing.T) {
	dir := writeSample(t, "automations: oops\n")
	if _, err := CreateAutomation(dir, valid()); err == nil {
		t.Error("expected an error for a non-list automations key")
	}
}

func TestNextRuns(t *testing.T) {
	for _, ok := range []string{"0 7 * * 1-5", "*/15 * * * *", "0 7 * *", "@daily", "@every 90m", "  0 22 * * *  "} {
		runs, err := NextRuns(ok, 3)
		if err != nil || len(runs) != 3 || !runs[0].Before(runs[1]) || !runs[1].Before(runs[2]) {
			t.Errorf("NextRuns(%q) = %v, %v", ok, runs, err)
		}
	}
	for _, bad := range []string{"", "every 5 minutes", "every day", "EVERY 2 HOURS", "0 * * * * *", "0 0 30 2 *", "banana", strings.Repeat("*", 201)} {
		if _, err := NextRuns(bad, 3); err == nil {
			t.Errorf("NextRuns(%q) succeeded, want an error", bad)
		}
	}
}

func TestSetAutomationEnabledKeepsComments(t *testing.T) {
	dir := writeSample(t, sampleAutomations)

	if err := SetAutomationEnabled(dir, 5, true); err != nil {
		t.Fatal(err)
	}
	if as := parse(t, dir); as[0].Enabled || !as[1].Enabled {
		t.Errorf("enabled = %v, %v; want false, true", as[0].Enabled, as[1].Enabled)
	}
	data, _ := os.ReadFile(AutomationFilePath(dir))
	if !strings.Contains(string(data), "# every day at 7") {
		t.Error("a comment was lost")
	}
	if err := SetAutomationEnabled(dir, 99, true); !errors.Is(err, ErrAutomationNotFound) {
		t.Errorf("unknown id: got %v, want ErrAutomationNotFound", err)
	}
}

func TestCreateAutomationStartsDisabled(t *testing.T) {
	dir := writeSample(t, sampleAutomations)
	if err := SetAutomationEnabled(dir, 5, true); err != nil {
		t.Fatal(err)
	}
	id, err := CreateAutomation(dir, valid())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range parse(t, dir) {
		if a.Id == id && a.Enabled {
			t.Error("a new automation should start disabled")
		}
	}
}

func TestMigrateEnabledRunsOnce(t *testing.T) {
	dir := writeSample(t, sampleAutomations)
	inLog := map[int]bool{5: true}

	n, err := MigrateEnabled(dir, func(id int) bool { return inLog[id] })
	if err != nil || n != 2 {
		t.Fatalf("first migration: %d, %v; want 2, nil", n, err)
	}
	if as := parse(t, dir); as[0].Enabled || !as[1].Enabled {
		t.Errorf("enabled = %v, %v; want false, true", as[0].Enabled, as[1].Enabled)
	}

	// Once the file has enabled keys, the action log no longer counts.
	before, _ := os.ReadFile(AutomationFilePath(dir))
	n, err = MigrateEnabled(dir, func(int) bool { return true })
	after, _ := os.ReadFile(AutomationFilePath(dir))
	if err != nil || n != 0 || string(before) != string(after) {
		t.Errorf("second migration changed the file: %d, %v", n, err)
	}
}

// Switching an automation between a command and a device leaves only the
// keys of the new action, so the file never holds both.
func TestSwitchBetweenCommandAndDevice(t *testing.T) {
	dir := writeSample(t, sampleAutomations)

	in := valid()
	in.Cmd, in.Accessory, in.Characteristic, in.Value = "", 100006, "On", "false"
	if err := UpdateAutomation(dir, 1, in); err != nil {
		t.Fatal(err)
	}
	a := parse(t, dir)[0]
	if a.Cmd != "" || a.Accessory != 100006 || a.Characteristic != "On" || a.Value != "false" {
		t.Errorf("device automation = %+v", *a)
	}

	if err := UpdateAutomation(dir, 1, valid()); err != nil {
		t.Fatal(err)
	}
	a = parse(t, dir)[0]
	if a.Cmd != "echo night" || a.Accessory != 0 || a.Characteristic != "" || a.Value != "" {
		t.Errorf("command automation = %+v", *a)
	}
	if raw, _ := os.ReadFile(AutomationFilePath(dir)); strings.Contains(string(raw), "accessory") {
		t.Errorf("device keys left behind:\n%s", raw)
	}
}

func TestDeviceValidation(t *testing.T) {
	for name, mod := range map[string]func(*AutomationInput){
		"both":         func(in *AutomationInput) { in.Accessory, in.Characteristic, in.Value = 1, "On", "true" },
		"neither":      func(in *AutomationInput) { in.Cmd = "" },
		"no value":     func(in *AutomationInput) { in.Cmd, in.Accessory, in.Characteristic = "", 1, "On" },
		"no char type": func(in *AutomationInput) { in.Cmd, in.Accessory, in.Value = "", 1, "true" },
	} {
		in := valid()
		mod(&in)
		var verr *ValidationError
		if err := in.Normalize(); !errors.As(err, &verr) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
}

func TestValuesRoundTrip(t *testing.T) {
	dir := writeSample(t, sampleAutomations)

	in := valid()
	in.Cmd, in.Accessory, in.Values = "", 400011, map[string]string{"Temperature": "28", "Active": "ActiveActive"}
	if err := UpdateAutomation(dir, 1, in); err != nil {
		t.Fatal(err)
	}
	a := parse(t, dir)[0]
	// viper lowercases map keys; the server matches them case-insensitively.
	if a.Cmd != "" || a.Accessory != 400011 || a.Values["temperature"] != "28" || a.Values["active"] != "ActiveActive" {
		t.Errorf("automation = %+v", *a)
	}

	in.Values, in.Characteristic, in.Value = nil, "Active", "ActiveInactive"
	if err := UpdateAutomation(dir, 1, in); err != nil {
		t.Fatal(err)
	}
	if a := parse(t, dir)[0]; a.Values != nil || a.Value != "ActiveInactive" {
		t.Errorf("after switching to one value: %+v", *a)
	}
}
