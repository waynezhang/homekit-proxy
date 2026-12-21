package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bradhe/cadence"
	"go.yaml.in/yaml/v3"
)

// Edits to automation.yaml from the web UI. The file stays the source of truth:
// after a write the config watcher reloads the server, exactly as for a manual
// edit. Edits go through the YAML node tree so comments and the formatting of
// untouched entries survive.

var (
	ErrAutomationNotFound = errors.New("automation not found")
	errUnchanged          = errors.New("unchanged")

	automationFileMu sync.Mutex
)

const (
	maxNameLen   = 100
	maxCmdLen    = 4096
	maxCronLen   = 200
	maxOffsetSec = 24 * 60 * 60
)

// AutomationInput is the editable part of an automation. Id is assigned on
// create; the enabled state is set on its own, with SetAutomationEnabled.
type AutomationInput struct {
	Name   string `json:"name"`
	Cron   string `json:"cron"`
	Cmd    string `json:"cmd"`
	Offset int    `json:"offset"`
	Group  string `json:"group"`
	// A device to set instead of running Cmd. The caller checks that the
	// device exists and takes the value: this package does not know devices.
	Accessory      int    `json:"accessory"`
	Characteristic string `json:"characteristic"`
	Value          string `json:"value"`
	// Values set several of the device's characteristics instead of
	// Characteristic and Value: by setall placeholder when it has a setall
	// command, else by characteristic type.
	Values map[string]string `json:"values"`
}

// ValidationError is a problem with the user's input, as opposed to a failure
// to read or write the file.
type ValidationError struct{ msg string }

func (e *ValidationError) Error() string { return e.msg }

func invalid(format string, args ...any) error {
	return &ValidationError{fmt.Sprintf(format, args...)}
}

// Normalize trims the input and checks it.
func (in *AutomationInput) Normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Cron = strings.TrimSpace(in.Cron)
	in.Cmd = strings.TrimSpace(in.Cmd)
	in.Group = strings.TrimSpace(in.Group)
	in.Characteristic = strings.TrimSpace(in.Characteristic)
	in.Value = strings.TrimSpace(in.Value)
	for k, v := range in.Values {
		if len(k) > maxNameLen || len(v) > maxNameLen {
			return invalid("values must be at most %d characters", maxNameLen)
		}
		if v = strings.TrimSpace(v); v == "" {
			delete(in.Values, k) // left unchanged
		} else {
			in.Values[k] = v
		}
	}

	switch {
	case in.Name == "":
		return invalid("name is required")
	case len(in.Name) > maxNameLen || strings.ContainsAny(in.Name, "\r\n"):
		return invalid("name must be a single line of at most %d characters", maxNameLen)
	case len(in.Group) > maxNameLen || strings.ContainsAny(in.Group, "\r\n"):
		return invalid("group must be a single line of at most %d characters", maxNameLen)
	case in.Accessory != 0 && in.Cmd != "":
		return invalid("set either cmd or a device, not both")
	case len(in.Values) > 0 && (in.Accessory == 0 || in.Characteristic != "" || in.Value != ""):
		return invalid("values need a device, and no characteristic or value")
	case in.Accessory != 0 && len(in.Values) == 0 && (in.Characteristic == "" || in.Value == ""):
		return invalid("a device action needs a characteristic and a value")
	case in.Accessory != 0 && (len(in.Characteristic) > maxNameLen || len(in.Value) > maxNameLen):
		return invalid("characteristic and value must be at most %d characters", maxNameLen)
	case in.Accessory == 0 && in.Cmd == "":
		return invalid("cmd or a device is required")
	case len(in.Cmd) > maxCmdLen:
		return invalid("cmd must be at most %d characters", maxCmdLen)
	case in.Offset < 0 || in.Offset > maxOffsetSec:
		return invalid("offset must be between 0 and %d seconds", maxOffsetSec)
	}
	if _, err := NextRuns(in.Cron, 1); err != nil {
		return &ValidationError{err.Error()}
	}
	return nil
}

// NextRuns checks a schedule as the editor accepts it and returns its next n
// run times. It parses with the scheduler's own parser, but also rejects:
//   - English phrases such as "every 5 minutes". The parser turns some of them
//     into schedules that differ from what they say ("every week" fires every
//     minute on days 1, 8, 15, ...), so the editor only takes cron.
//   - Schedules that parse but match no date, such as "0 0 30 2 *"
//     (February 30), for which the parser returns a zero time.
func NextRuns(cron string, n int) ([]time.Time, error) {
	cron = strings.TrimSpace(cron)
	switch {
	case cron == "":
		return nil, errors.New("cron is required")
	case len(cron) > maxCronLen:
		return nil, fmt.Errorf("cron must be at most %d characters", maxCronLen)
	case isEnglishPhrase(cron):
		return nil, errors.New(`phrases like "every 5 minutes" are not supported; use cron, e.g. "*/5 * * * *"`)
	}

	runs := make([]time.Time, 0, n)
	t := time.Now()
	for i := 0; i < n; i++ {
		next, err := cadence.Next(cron, t)
		if err != nil {
			return nil, err
		}
		if next.IsZero() {
			return nil, errors.New("schedule never runs")
		}
		runs = append(runs, next)
		t = next
	}
	return runs, nil
}

// isEnglishPhrase reports input the parser would read as an English phrase.
// Its phrases all start with the word "every"; no cron expression does
// ("@every 90m" starts with "@").
func isEnglishPhrase(cron string) bool {
	first, _, _ := strings.Cut(strings.ToLower(cron), " ")
	return first == "every"
}

func AutomationFilePath(configDir string) string {
	return filepath.Join(configDir, "automation.yaml")
}

// CreateAutomation appends a new automation and returns its id, one higher
// than the highest id in the file.
func CreateAutomation(configDir string, in AutomationInput) (int, error) {
	if err := in.Normalize(); err != nil {
		return 0, err
	}

	var id int
	err := editAutomations(configDir, func(seq *yaml.Node) error {
		for _, item := range seq.Content {
			if n, ok := automationID(item); ok && n > id {
				id = n
			}
		}
		id++

		item := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setInt(item, "id", id)
		setFields(item, in)
		setBool(item, "enabled", false)
		seq.Content = append(seq.Content, item)
		return nil
	})
	return id, err
}

func UpdateAutomation(configDir string, id int, in AutomationInput) error {
	if err := in.Normalize(); err != nil {
		return err
	}

	return editAutomations(configDir, func(seq *yaml.Node) error {
		i := findAutomation(seq, id)
		if i < 0 {
			return ErrAutomationNotFound
		}
		setFields(seq.Content[i], in)
		return nil
	})
}

func SetAutomationEnabled(configDir string, id int, enabled bool) error {
	return editAutomations(configDir, func(seq *yaml.Node) error {
		i := findAutomation(seq, id)
		if i < 0 {
			return ErrAutomationNotFound
		}
		setBool(seq.Content[i], "enabled", enabled)
		return nil
	})
}

// MigrateEnabled writes enabledOf(id) as `enabled` into every automation of a
// file that has no `enabled` key yet: the enabled state used to live in the
// action log. A file with any `enabled` key is already migrated and is left
// alone, so an automation added later by hand starts disabled. It returns how
// many automations it updated.
func MigrateEnabled(configDir string, enabledOf func(id int) bool) (int, error) {
	n := 0
	err := editAutomations(configDir, func(seq *yaml.Node) error {
		for _, item := range seq.Content {
			if item.Kind == yaml.MappingNode && mappingValue(item, "enabled") != nil {
				return errUnchanged
			}
		}
		for _, item := range seq.Content {
			if id, ok := automationID(item); ok {
				setBool(item, "enabled", enabledOf(id))
				n++
			}
		}
		if n == 0 {
			return errUnchanged
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return 0, nil
	}
	return n, err
}

func DeleteAutomation(configDir string, id int) error {
	return editAutomations(configDir, func(seq *yaml.Node) error {
		i := findAutomation(seq, id)
		if i < 0 {
			return ErrAutomationNotFound
		}
		seq.Content = append(seq.Content[:i], seq.Content[i+1:]...)
		return nil
	})
}

// editAutomations loads automation.yaml, hands the `automations` sequence to
// fn, and writes the file back if fn succeeds.
func editAutomations(configDir string, fn func(seq *yaml.Node) error) error {
	automationFileMu.Lock()
	defer automationFileMu.Unlock()

	path := AutomationFilePath(configDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if doc.Kind == 0 { // empty file
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("parse %s: top level is not a mapping", path)
	}

	seq, err := automationsSeq(doc.Content[0])
	if err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if err := fn(seq); err != nil {
		return err
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	enc.Close()

	return writeFileAtomic(path, buf.Bytes())
}

// automationsSeq returns the value of the `automations` key, creating it when
// it is missing or null. Keys are matched case-insensitively, as viper does.
func automationsSeq(root *yaml.Node) (*yaml.Node, error) {
	if v := mappingValue(root, "automations"); v != nil {
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			*v = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		}
		if v.Kind != yaml.SequenceNode {
			return nil, errors.New("`automations` is not a list")
		}
		return v, nil
	}

	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "automations"}, seq)
	return seq, nil
}

func findAutomation(seq *yaml.Node, id int) int {
	for i, item := range seq.Content {
		if n, ok := automationID(item); ok && n == id {
			return i
		}
	}
	return -1
}

func automationID(item *yaml.Node) (int, bool) {
	if item.Kind != yaml.MappingNode {
		return 0, false
	}
	v := mappingValue(item, "id")
	if v == nil || v.Kind != yaml.ScalarNode {
		return 0, false
	}
	n, err := strconv.Atoi(v.Value)
	return n, err == nil
}

func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if strings.EqualFold(m.Content[i].Value, key) {
			return m.Content[i+1]
		}
	}
	return nil
}

func setFields(item *yaml.Node, in AutomationInput) {
	setString(item, "name", in.Name)
	setString(item, "cron", in.Cron)
	if in.Accessory != 0 {
		deleteKey(item, "cmd")
		setInt(item, "accessory", in.Accessory)
		if len(in.Values) > 0 {
			deleteKey(item, "characteristic")
			deleteKey(item, "value")
			setValues(item, in.Values)
		} else {
			deleteKey(item, "values")
			setString(item, "characteristic", in.Characteristic)
			setString(item, "value", in.Value)
		}
	} else {
		setString(item, "cmd", in.Cmd)
		deleteKey(item, "accessory")
		deleteKey(item, "characteristic")
		deleteKey(item, "value")
		deleteKey(item, "values")
	}
	setInt(item, "offset", in.Offset)
	setString(item, "group", in.Group)
}

func setString(m *yaml.Node, key, value string) {
	// Double-quoted is unambiguous for any content, including newlines, and
	// matches the style of the sample config.
	setScalar(m, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: value})
}

func setBool(m *yaml.Node, key string, value bool) {
	setScalar(m, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(value)})
}

func setInt(m *yaml.Node, key string, value int) {
	setScalar(m, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(value)})
}

// setValues writes values as a mapping, keys sorted so the file is stable.
func setValues(item *yaml.Node, values map[string]string) {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, k := range slices.Sorted(maps.Keys(values)) {
		setString(m, k, values[k])
	}
	if old := mappingValue(item, "values"); old != nil {
		*old = *m
		return
	}
	item.Content = append(item.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "values"}, m)
}

func deleteKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if strings.EqualFold(m.Content[i].Value, key) {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// setScalar replaces the value of key in place, keeping its comments, or
// appends the key when it is missing.
func setScalar(m *yaml.Node, key string, value *yaml.Node) {
	if old := mappingValue(m, key); old != nil {
		value.HeadComment, value.LineComment, value.FootComment = old.HeadComment, old.LineComment, old.FootComment
		*old = *value
		return
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

// writeFileAtomic replaces path via a temp file and rename, so a reload never
// reads a half-written file. When rename is impossible, as with a single file
// bind-mounted into a container, it falls back to writing in place.
func writeFileAtomic(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".automation-*.yaml.tmp")
	if err != nil {
		return os.WriteFile(path, data, mode)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmpPath, err)
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", tmpPath, err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		if werr := os.WriteFile(path, data, mode); werr != nil {
			return fmt.Errorf("write %s: %w", path, werr)
		}
	}
	return nil
}
