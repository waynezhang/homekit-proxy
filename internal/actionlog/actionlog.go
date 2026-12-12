package actionlog

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type ActionLog struct {
	db *sql.DB
}

type LogEntry struct {
	ID                 int64     `json:"id"`
	EntityID           string    `json:"entity_id"`
	CharacteristicType string    `json:"characteristic_type"`
	NewValue           string    `json:"new_value"`
	Timestamp          time.Time `json:"timestamp"`
}

func New(dbPath string) (*ActionLog, error) {
	// Ensure directory exists
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}

	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	al := &ActionLog{db: db}
	if err := al.initSchema(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
	}

	return al, nil
}

func (al *ActionLog) initSchema() error {
	query := `
	CREATE TABLE IF NOT EXISTS action_logs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		entity_id TEXT NOT NULL,
		characteristic_type TEXT NOT NULL,
		new_value TEXT,
		timestamp DATETIME NOT NULL
	);
	
	CREATE INDEX IF NOT EXISTS idx_entity_id ON action_logs(entity_id);
	CREATE INDEX IF NOT EXISTS idx_timestamp ON action_logs(timestamp);
	CREATE INDEX IF NOT EXISTS idx_characteristic_type ON action_logs(characteristic_type);
	`

	if _, err := al.db.Exec(query); err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}

	return nil
}

func (al *ActionLog) LogAction(entityID, characteristicType, newValue string) error {
	if characteristicType != "automation_run" {
		// Check if the new value is the same as the last logged value
		lastValueQuery := `
		SELECT new_value FROM action_logs
		WHERE entity_id = ? AND characteristic_type = ?
		ORDER BY timestamp DESC
		LIMIT 1
		`

		var lastValue string
		err := al.db.QueryRow(lastValueQuery, entityID, characteristicType).Scan(&lastValue)
		if err == nil && lastValue == newValue {
			slog.Debug("[ActionLog] Skipping duplicate value", "entityID", entityID, "type", characteristicType, "value", newValue)
			return nil
		}
	}

	query := `
	INSERT INTO action_logs (entity_id, characteristic_type, new_value, timestamp)
	VALUES (?, ?, ?, ?)
	`

	_, err := al.db.Exec(query, entityID, characteristicType, newValue, time.Now())
	if err != nil {
		slog.Error("[ActionLog] Failed to log action", "error", err, "entityID", entityID, "type", characteristicType)
		return fmt.Errorf("failed to log action: %w", err)
	}

	slog.Debug("[ActionLog] Logged action", "entityID", entityID, "type", characteristicType, "newValue", newValue)
	return nil
}

func (al *ActionLog) LogAutomationEnabled(automationID int, enabled bool) error {
	entityID := fmt.Sprintf("Automation %d", automationID)
	value := "disable"
	if enabled {
		value = "enable"
	}
	return al.LogAction(entityID, "automation", value)
}

func (al *ActionLog) GetAutomationEnabled(automationID int, defaultValue bool) bool {
	entityID := fmt.Sprintf("Automation %d", automationID)
	var value string
	err := al.db.QueryRow("SELECT new_value FROM action_logs WHERE entity_id = ? AND characteristic_type = 'automation' ORDER BY timestamp DESC LIMIT 1", entityID).Scan(&value)
	if err != nil {
		// No record found, return default
		return defaultValue
	}

	return value == "enable"
}

func (al *ActionLog) GetRecentLogs(limit int) ([]LogEntry, error) {
	query := `
	SELECT id, entity_id, characteristic_type, new_value, timestamp
	FROM action_logs
	ORDER BY timestamp DESC
	LIMIT ?
	`

	rows, err := al.db.Query(query, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query logs: %w", err)
	}
	defer rows.Close()

	var logs []LogEntry
	for rows.Next() {
		var log LogEntry

		err := rows.Scan(&log.ID, &log.EntityID, &log.CharacteristicType,
			&log.NewValue, &log.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}

		logs = append(logs, log)
	}

	return logs, nil
}

// AutomationEntityID is the entity an automation's runs are logged under.
func AutomationEntityID(id int) string {
	return fmt.Sprintf("Automation %d", id)
}

// LastAutomationRun returns when the automation last ran and whether that run
// succeeded, so the last run survives a restart. found is false if it never ran.
func (al *ActionLog) LastAutomationRun(id int) (at time.Time, success, found bool, err error) {
	var value string
	err = al.db.QueryRow(`
	SELECT new_value, timestamp
	FROM action_logs
	WHERE entity_id = ? AND characteristic_type = 'automation_run'
	ORDER BY timestamp DESC
	LIMIT 1
	`, AutomationEntityID(id)).Scan(&value, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, false, nil
	}
	if err != nil {
		return time.Time{}, false, false, fmt.Errorf("failed to query last run: %w", err)
	}
	return at, value == "success", true, nil
}

func (al *ActionLog) GetLogsByEntity(entityID string, limit int) ([]LogEntry, error) {
	query := `
	SELECT id, entity_id, characteristic_type, new_value, timestamp
	FROM action_logs
	WHERE entity_id = ?
	ORDER BY timestamp DESC
	LIMIT ?
	`

	rows, err := al.db.Query(query, entityID, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query logs: %w", err)
	}
	defer rows.Close()

	var logs []LogEntry
	for rows.Next() {
		var log LogEntry

		err := rows.Scan(&log.ID, &log.EntityID, &log.CharacteristicType,
			&log.NewValue, &log.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}

		logs = append(logs, log)
	}

	return logs, nil
}

// GetLogsByEntityAndCharacteristicType returns the newest limit entries for
// one characteristic, oldest first, as a chart draws them. (It used to return
// the oldest entries, so a chart stopped once a characteristic had more than
// limit of them.)
func (al *ActionLog) GetLogsByEntityAndCharacteristicType(entityID, characteristicType string, limit int) ([]LogEntry, error) {
	query := `
	SELECT id, entity_id, characteristic_type, new_value, timestamp FROM (
		SELECT id, entity_id, characteristic_type, new_value, timestamp
		FROM action_logs
		WHERE entity_id = ? AND characteristic_type = ?
		ORDER BY timestamp DESC
		LIMIT ?
	)
	ORDER BY timestamp ASC
	`

	rows, err := al.db.Query(query, entityID, characteristicType, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query logs: %w", err)
	}
	defer rows.Close()

	var logs []LogEntry
	for rows.Next() {
		var log LogEntry

		err := rows.Scan(&log.ID, &log.EntityID, &log.CharacteristicType,
			&log.NewValue, &log.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}

		logs = append(logs, log)
	}

	return logs, nil
}

func (al *ActionLog) GetDistinctEntityIDs() ([]string, error) {
	query := `
	SELECT DISTINCT entity_id
	FROM action_logs
	ORDER BY entity_id
	`

	rows, err := al.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query distinct entity ids: %w", err)
	}
	defer rows.Close()

	var entityIDs []string
	for rows.Next() {
		var entityID string
		if err := rows.Scan(&entityID); err != nil {
			return nil, fmt.Errorf("failed to scan entity id: %w", err)
		}
		entityIDs = append(entityIDs, entityID)
	}

	return entityIDs, nil
}

// SensorTypes are the characteristics whose history is sensor data, kept for
// its own retention period apart from the rest of the action log.
var SensorTypes = []string{"CurrentTemperature", "CurrentRelativeHumidity"}

// Retention says how many days of history to keep. Zero keeps it forever.
type Retention struct {
	SensorDays int // readings of SensorTypes
	OtherDays  int // every other device characteristic
}

// Prune deletes device history older than r allows. It keeps the automation
// records, which hold each automation's enabled state and last run, and the
// newest entry of every device characteristic, so a device that has not
// changed in a long time still shows its value. It returns how many entries
// it deleted.
func (al *ActionLog) Prune(r Retention) (int64, error) {
	var deleted int64
	sensor := "characteristic_type IN ('" + strings.Join(SensorTypes, "', '") + "')"
	for _, p := range []struct {
		days  int
		match string
	}{
		{r.SensorDays, sensor},
		{r.OtherDays, "NOT " + sensor + " AND characteristic_type NOT IN ('automation', 'automation_run')"},
	} {
		if p.days <= 0 {
			continue
		}
		// Timestamps are stored as text with a zone offset; julianday compares
		// them as instants, whatever the offset.
		res, err := al.db.Exec(`
		DELETE FROM action_logs
		WHERE julianday(timestamp) < julianday('now', ?)
		  AND `+p.match+`
		  AND id NOT IN (
			SELECT MAX(id) FROM action_logs GROUP BY entity_id, characteristic_type
		  )
		`, fmt.Sprintf("-%d days", p.days))
		if err != nil {
			return deleted, fmt.Errorf("failed to prune action log: %w", err)
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	return deleted, nil
}

func (al *ActionLog) Close() error {
	return al.db.Close()
}
