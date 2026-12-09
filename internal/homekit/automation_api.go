package homekit

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/waynezhang/homekit-proxy/internal/config"
)

// Create, update and delete automations. Each writes automation.yaml; the
// config watcher then reloads the server, so the response is sent before the
// change takes effect and clients should refresh after a short delay.
func handleAutomationEdit(m *HMManager) {
	mux := m.server.ServeMux()

	mux.HandleFunc("/s/a", allowMethod(http.MethodPost, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {
		in, ok := decodeAutomationInput(res, req)
		if !ok {
			return
		}

		id, err := config.CreateAutomation(m.cfgDir, in)
		if err != nil {
			writeAutomationError(res, err)
			return
		}
		// A new id may match one deleted earlier: start it disabled rather than
		// inheriting that automation's enabled state from the action log.
		m.actionLog.LogAutomationEnabled(id, false)

		slog.Info("[API] Created automation", "id", id, "name", in.Name)
		writeJSON(res, map[string]any{"result": "OK", "id": id})
	})))

	mux.HandleFunc("/s/a/{id}/update", allowMethod(http.MethodPost, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {
		id, ok := automationIDFromPath(res, req)
		if !ok {
			return
		}
		in, ok := decodeAutomationInput(res, req)
		if !ok {
			return
		}

		if err := config.UpdateAutomation(m.cfgDir, id, in); err != nil {
			writeAutomationError(res, err)
			return
		}

		slog.Info("[API] Updated automation", "id", id, "name", in.Name)
		writeJSON(res, map[string]any{"result": "OK"})
	})))

	mux.HandleFunc("/s/a/{id}/delete", allowMethod(http.MethodPost, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {
		id, ok := automationIDFromPath(res, req)
		if !ok {
			return
		}

		if err := config.DeleteAutomation(m.cfgDir, id); err != nil {
			writeAutomationError(res, err)
			return
		}
		m.actionLog.LogAutomationEnabled(id, false)

		slog.Info("[API] Deleted automation", "id", id)
		writeJSON(res, map[string]any{"result": "OK"})
	})))
}

// GET /s/cron?expr=... checks a schedule exactly as saving an automation does
// and returns its next run times, for the editor's live preview.
func handleCronPreview(m *HMManager) {
	m.server.ServeMux().HandleFunc("/s/cron", allowMethod(http.MethodGet, m.authManager.RequireAuthForAPI(func(res http.ResponseWriter, req *http.Request) {
		resp := struct {
			Valid bool        `json:"valid"`
			Error string      `json:"error,omitempty"`
			Next  []time.Time `json:"next,omitempty"`
		}{}

		next, err := config.NextRuns(req.URL.Query().Get("expr"), 3)
		if err != nil {
			resp.Error = err.Error()
		} else {
			resp.Valid, resp.Next = true, next
		}
		writeJSON(res, resp)
	})))
}

func automationIDFromPath(res http.ResponseWriter, req *http.Request) (int, bool) {
	path := strings.TrimPrefix(req.URL.Path, "/s/a/")
	id, err := strconv.Atoi(strings.SplitN(path, "/", 2)[0])
	if err != nil {
		writeJSONError(res, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func decodeAutomationInput(res http.ResponseWriter, req *http.Request) (config.AutomationInput, bool) {
	var in config.AutomationInput
	req.Body = http.MaxBytesReader(res, req.Body, 16<<10)
	if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
		writeJSONError(res, http.StatusBadRequest, "invalid request body")
		return in, false
	}
	return in, true
}

func writeAutomationError(res http.ResponseWriter, err error) {
	var verr *config.ValidationError
	switch {
	case errors.As(err, &verr):
		writeJSONError(res, http.StatusBadRequest, verr.Error())
	case errors.Is(err, config.ErrAutomationNotFound):
		writeJSONError(res, http.StatusNotFound, err.Error())
	default:
		slog.Error("[API] Failed to save automation", "err", err)
		writeJSONError(res, http.StatusInternalServerError, "failed to save automation.yaml")
	}
}

func writeJSON(res http.ResponseWriter, v any) {
	res.Header().Set("Content-Type", "application/json")
	json.NewEncoder(res).Encode(v)
}
