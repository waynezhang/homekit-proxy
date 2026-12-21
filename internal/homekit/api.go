package homekit

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/waynezhang/homekit-proxy/internal/config"
	"github.com/waynezhang/homekit-proxy/internal/homekit/characteristics"
	"github.com/waynezhang/homekit-proxy/internal/homekit/stat"
	"github.com/waynezhang/homekit-proxy/internal/utils"
)

func (m *HMManager) startHealthCheckHandler() {
	m.server.ServeMux().HandleFunc("/health", allowMethod(http.MethodGet, func(res http.ResponseWriter, req *http.Request) {
		res.Write([]byte("OK"))
	}))
}

func (m *HMManager) startAPIHandler() {
	handleGetAll(m)
	handleUpdate(m)
	handleAutomationEdit(m)
	handleCronPreview(m)
}

func handleGetAll(m *HMManager) {
	m.server.ServeMux().HandleFunc("/s/all", allowMethod(http.MethodGet, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {
		st := m.getAllStat()
		j, _ := json.MarshalIndent(st, "", "  ")
		res.Write(j)
	})))
	m.server.ServeMux().HandleFunc("/s/action_logs", allowMethod(http.MethodGet, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {
		entityID := req.URL.Query().Get("entity_id")
		characteristicType := req.URL.Query().Get("characteristic_type")

		var logs interface{}
		var err error

		if entityID != "" && characteristicType != "" {
			logs, err = m.actionLog.GetLogsByEntityAndCharacteristicType(entityID, characteristicType, 1000)
		} else if entityID != "" {
			logs, err = m.actionLog.GetLogsByEntity(entityID, 100)
		} else {
			logs, err = m.actionLog.GetRecentLogs(100)
		}

		if err != nil {
			res.WriteHeader(http.StatusInternalServerError)
			res.Write([]byte(err.Error()))
			return
		}
		j, _ := json.MarshalIndent(logs, "", "  ")
		res.Write(j)
	})))
	m.server.ServeMux().HandleFunc("/s/action_logs/entities", allowMethod(http.MethodGet, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {
		entities, err := m.actionLog.GetDistinctEntityIDs()
		if err != nil {
			res.WriteHeader(http.StatusInternalServerError)
			res.Write([]byte(err.Error()))
			return
		}
		j, _ := json.MarshalIndent(entities, "", "  ")
		res.Write(j)
	})))
}

func handleUpdate(m *HMManager) {
	m.server.ServeMux().HandleFunc("/s/c/{id}", allowMethod(http.MethodPost, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {

		path := strings.TrimPrefix(req.URL.Path, "/s/c/")
		id := strings.SplitN(path, "/", 2)[0]

		var body struct {
			Value string `json:"value"`
		}
		err := json.NewDecoder(req.Body).Decode(&body)
		if err != nil {
			res.WriteHeader(http.StatusBadRequest)
			res.Write([]byte("Invalid request body"))
			return
		}
		slog.Info("[API] Update characteristics", "id", id, "value", body.Value)

		for _, r := range m.root.runners {
			if id == strconv.Itoa(r.Id) {
				slog.Info("[API] Found runner", "id", r.Id)
				// Never pass the raw request value to the shell: parse it with the
				// characteristic's type and re-serialize, so only a typed value reaches sh.
				v := characteristics.ParseValueFromCommandLine(body.Value, r.Config.Type)
				if v == nil {
					res.Header().Set("Content-Type", "application/json")
					res.WriteHeader(http.StatusBadRequest)
					res.Write([]byte(`{"error": "invalid value"}`))
					return
				}
				if err := r.SetFromAPI(v); err != nil {
					slog.Error("[API] Setter failed", "id", r.Id, "err", err)
					writeJSONError(res, http.StatusBadGateway, "the device command failed")
					return
				}
				res.Write([]byte("{\"result\": \"OK\"}"))
				return
			}
		}
		writeJSONError(res, http.StatusNotFound, "characteristic not found")
	})))

	m.server.ServeMux().HandleFunc("/s/a/{id}", allowMethod(http.MethodPost, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {

		path := strings.TrimPrefix(req.URL.Path, "/s/a/")
		id, err := strconv.Atoi(strings.SplitN(path, "/", 2)[0])
		if err != nil {
			res.WriteHeader(http.StatusBadRequest)
			res.Write([]byte("Invalid id"))
			return
		}

		var body struct {
			Enabled string `json:"value"`
		}
		err = json.NewDecoder(req.Body).Decode(&body)
		if err != nil {
			res.WriteHeader(http.StatusBadRequest)
			res.Write([]byte("Invalid request body"))
			return
		}

		enabled, err := strconv.ParseBool(body.Enabled)
		if err != nil {
			res.WriteHeader(http.StatusBadRequest)
			res.Write([]byte("Invalid 'enabled' value"))
			return
		}

		slog.Info("[API] Update automation", "id", id, "enabled", body.Enabled)

		// Saved in automation.yaml; the config watcher then reloads the server.
		if err := config.SetAutomationEnabled(m.cfgDir, id, enabled); err != nil {
			writeAutomationError(res, err)
			return
		}
		m.actionLog.LogAutomationEnabled(id, enabled) // history for the Log tab only
		res.Write([]byte("{\"result\": \"OK\"}"))
	})))
    m.server.ServeMux().HandleFunc("/s/a/{id}/run", allowMethod(http.MethodPost, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {

        path := strings.TrimPrefix(req.URL.Path, "/s/a/")
        id, err := strconv.Atoi(strings.SplitN(path, "/", 2)[0])
        if err != nil {
            res.WriteHeader(http.StatusBadRequest)
            res.Write([]byte("Invalid id"))
            return
        }

        slog.Info("[API] Run automation", "id", id)

        err = m.runAutomation(id)
        if err != nil {
            res.WriteHeader(http.StatusInternalServerError)
            res.Write([]byte(err.Error()))
            return
        }

        res.Write([]byte("{\"result\": \"OK\"}"))
    })))
}

func (m *HMManager) getAllStat() stat.Stat {
    st := stat.Stat{
        Now:       time.Now(),
        StartedAt: m.startedAt,
        Name:      m.root.b.Name(),

	}

	csts := []*stat.CharacteristicsStat{}
	for _, r := range m.root.runners {
		cst := stat.CharacteristicsStat{
			Id:          r.Id,
			AccessoryId: r.AccessoryId,
			Name:        r.Name,
			Type:  r.Config.Type,
			Value: characteristics.ConvertValueToCommandLine(r.GetLastValue(), r.Config.Type),
			Min:   utils.NumberToString(r.C.MinVal),
			Max:   utils.NumberToString(r.C.MaxVal),
			Step:  utils.NumberToString(r.C.StepVal),
			Area:  r.Area,
			Icon:  r.Icon,
		}
		csts = append(csts, &cst)
	}
	st.Characteristics = csts

	asts := []*stat.AutomationStat{}
	for _, a := range m.automations {
		ast := stat.AutomationStat{
			Id:        a.Config.Id,
			Name:      a.Config.Name,
			Cmd:       a.Config.Cmd,
			Cron:      a.Config.Cron,
			Tolerance: a.Config.Offset,
			LastRun:   a.LastRun,
			LastError: utils.ErrStringOrEmpty(a.LastError),
			NextRun:   time.Time{},
			Enabled:   a.Config.Enabled,
			Group:     a.Config.Group,

			Accessory:      a.Config.Accessory,
			Characteristic: a.Config.Characteristic,
			Value:          a.Config.Value,
			Values:         a.Config.Values,
		}
		if a.Config.Enabled {
			ast.NextRun = a.NextRun
		}
		asts = append(asts, &ast)
	}
	st.Automations = asts

	st.Accessories = []*stat.AccessoryStat{}
	for id, d := range m.root.devices {
		if d.SetAll != "" {
			st.Accessories = append(st.Accessories, &stat.AccessoryStat{Id: id, SetAll: d.Fields()})
		}
	}
	return st
}
