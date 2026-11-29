package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bancek/miheatermonitor/internal/credentials"
	"github.com/bancek/miheatermonitor/internal/logging"
	"github.com/bancek/miheatermonitor/xiaomi"
	"github.com/bancek/miheatermonitor/xiaomi/heater"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderLogin(w, r, http.StatusBadRequest, "invalid form", "/")
		return
	}
	ip := requestIP(r, s.config.TrustForwarded)
	if s.auth.RateLimited(ip) {
		s.renderLogin(w, r, http.StatusTooManyRequests, "too many login attempts", safeNext(r.PostFormValue("next")))
		return
	}
	if !s.auth.CheckLoginCSRF(r, r.PostFormValue("csrf")) {
		s.renderLogin(w, r, http.StatusBadRequest, "invalid login form", safeNext(r.PostFormValue("next")))
		return
	}
	if !s.auth.CheckPassword(r.PostFormValue("password")) {
		s.auth.RecordFailure(ip)
		s.renderLogin(w, r, http.StatusUnauthorized, "invalid password", safeNext(r.PostFormValue("next")))
		return
	}
	s.auth.ResetFailures(ip)
	s.auth.ClearLoginCSRF(w)
	if _, err := s.auth.NewSession(w); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	if err := r.ParseForm(); err != nil || !s.auth.CheckCSRF(r, session) {
		http.Error(w, "invalid request", http.StatusForbidden)
		return
	}
	s.auth.ClearSession(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

type dashboardPage struct {
	Heaters        []heaterCard
	AuthRequired   bool
	CloudConnected bool
	LastError      string
	LastPoll       string
	LastSuccess    string
	CSRF           string
}

type heaterCard struct {
	DID        string
	Name       string
	Home       string
	Room       string
	Available  bool
	IsOn       bool
	HasData    bool
	Target     string
	Current    string
	LastUpdate string
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	devices, err := s.store.Devices(r.Context())
	if err != nil {
		s.logger.Error("load devices", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	latest, err := s.store.LatestMeasurements(r.Context())
	if err != nil {
		s.logger.Error("load latest measurements", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	status, err := s.store.CollectorStatus(r.Context())
	if err != nil {
		s.logger.Error("load collector status", "error", err)
	}
	heaters := heater.Filter(devices)
	cards := make([]heaterCard, 0, len(heaters))
	for _, device := range heaters {
		card := heaterCard{
			DID:        device.DID,
			Name:       device.Name,
			Home:       device.HomeName,
			Room:       device.RoomName,
			Target:     "-",
			Current:    "-",
			LastUpdate: "-",
		}
		if measurement, ok := latest[device.DID]; ok {
			card.HasData = true
			card.Available = measurement.Available
			if measurement.IsOn != nil {
				card.IsOn = *measurement.IsOn
			}
			card.Target = formatFloat(measurement.TargetTemperature)
			card.Current = formatFloat(measurement.CurrentTemperature)
			card.LastUpdate = measurement.TS.UTC().Format(time.RFC3339)
		}
		cards = append(cards, card)
	}
	s.render(w, http.StatusOK, "dashboard.html", dashboardPage{
		Heaters:        cards,
		AuthRequired:   s.client.ReauthRequired(),
		CloudConnected: status.CloudConnected,
		LastError:      status.LastError,
		LastPoll:       formatTimePointer(status.LastPollAt),
		LastSuccess:    formatTimePointer(status.LastSuccessAt),
		CSRF:           session.CSRF,
	})
}

type logsPage struct {
	Entries []logging.Entry
	LastID  int64
	CSRF    string
}

func (s *Server) handleLogsPage(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	entries, err := s.store.LogsLatest(r.Context(), 200)
	if err != nil {
		s.logger.Error("load logs", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var lastID int64
	for _, entry := range entries {
		if entry.ID > lastID {
			lastID = entry.ID
		}
	}
	s.render(w, http.StatusOK, "logs.html", logsPage{
		Entries: entries,
		LastID:  lastID,
		CSRF:    session.CSRF,
	})
}

type settingsPage struct {
	Error        string
	Saved        bool
	UserID       string
	AuthRequired bool
	CSRF         string
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	creds, err := s.store.LoadCredentials(r.Context(), s.cipher)
	if err != nil {
		s.logger.Error("load credentials", "error", err)
	}
	s.render(w, http.StatusOK, "settings.html", settingsPage{
		Saved:        r.URL.Query().Get("saved") == "1",
		UserID:       creds.UserID,
		AuthRequired: s.client.ReauthRequired(),
		CSRF:         session.CSRF,
	})
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	if err := r.ParseForm(); err != nil || !s.auth.CheckCSRF(r, session) {
		http.Error(w, "invalid request", http.StatusForbidden)
		return
	}
	passToken := strings.TrimSpace(r.PostFormValue("pass_token"))
	userID := strings.TrimSpace(r.PostFormValue("user_id"))
	renderSettingsError := func(message string) {
		s.render(w, http.StatusBadRequest, "settings.html", settingsPage{
			Error:        message,
			UserID:       userID,
			AuthRequired: s.client.ReauthRequired(),
			CSRF:         session.CSRF,
		})
	}
	if passToken == "" || userID == "" {
		renderSettingsError("pass_token and user_id are required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*s.config.XiaomiTimeout)
	defer cancel()
	temp := xiaomi.NewClient(
		xiaomi.Config{PassToken: passToken, UserID: userID},
		xiaomi.WithTimeout(s.config.XiaomiTimeout),
	)
	if err := temp.Authenticate(ctx); err != nil {
		s.logger.Warn("validate Xiaomi credentials", "error", err)
		renderSettingsError(err.Error())
		return
	}
	devices, err := temp.ListDevices(ctx)
	if err != nil {
		s.logger.Warn("discover devices with new credentials", "error", err)
		renderSettingsError(err.Error())
		return
	}
	if len(heater.Filter(devices)) == 0 {
		renderSettingsError("no Xiaomi heaters found")
		return
	}

	value := credentials.Credentials{PassToken: passToken, UserID: userID}
	if err := s.store.SaveCredentials(r.Context(), s.cipher, value); err != nil {
		s.logger.Error("save credentials", "error", err)
		renderSettingsError("could not save credentials")
		return
	}
	s.client.SetCredentials(passToken, userID)
	if s.trigger != nil {
		s.trigger()
	}
	s.logger.Info("Xiaomi credentials updated")
	http.Redirect(w, r, "/settings/xiaomi?saved=1", http.StatusSeeOther)
}

type heaterAPI struct {
	DID                string     `json:"did"`
	Name               string     `json:"name"`
	HomeName           string     `json:"home_name"`
	RoomName           string     `json:"room_name"`
	Available          bool       `json:"available"`
	IsOn               *bool      `json:"is_on"`
	TargetTemperature  *float64   `json:"target_temperature"`
	CurrentTemperature *float64   `json:"current_temperature"`
	LastUpdated        *time.Time `json:"last_updated"`
}

func (s *Server) handleHeaters(w http.ResponseWriter, r *http.Request) {
	devices, err := s.store.Devices(r.Context())
	if err != nil {
		s.logger.Error("load devices", "error", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	latest, err := s.store.LatestMeasurements(r.Context())
	if err != nil {
		s.logger.Error("load latest measurements", "error", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	result := make([]heaterAPI, 0)
	for _, device := range heater.Filter(devices) {
		item := heaterAPI{
			DID:      device.DID,
			Name:     device.Name,
			HomeName: device.HomeName,
			RoomName: device.RoomName,
		}
		if measurement, ok := latest[device.DID]; ok {
			item.Available = measurement.Available
			item.IsOn = measurement.IsOn
			item.TargetTemperature = measurement.TargetTemperature
			item.CurrentTemperature = measurement.CurrentTemperature
			ts := measurement.TS
			item.LastUpdated = &ts
		}
		result = append(result, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"heaters": result})
}

type historyPointAPI struct {
	TS                 time.Time `json:"ts"`
	Available          bool      `json:"available"`
	IsOn               *bool     `json:"is_on"`
	TargetTemperature  *float64  `json:"target_temperature"`
	CurrentTemperature *float64  `json:"current_temperature"`
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	did := r.PathValue("did")
	if did == "" {
		jsonError(w, http.StatusBadRequest, "missing device id")
		return
	}
	now := time.Now().UTC()
	to := now
	from := now.Add(-24 * time.Hour)
	if value := r.URL.Query().Get("from"); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			jsonError(w, http.StatusBadRequest, "invalid from")
			return
		}
		from = parsed.UTC()
	}
	if value := r.URL.Query().Get("to"); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			jsonError(w, http.StatusBadRequest, "invalid to")
			return
		}
		to = parsed.UTC()
	}
	if !to.After(from) {
		jsonError(w, http.StatusBadRequest, "to must be after from")
		return
	}
	var interval time.Duration
	if value := r.URL.Query().Get("interval"); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil {
			jsonError(w, http.StatusBadRequest, "invalid interval")
			return
		}
		interval = parsed
	} else {
		interval = historyInterval(to.Sub(from))
	}
	points, err := s.store.History(r.Context(), did, from, to, interval)
	if err != nil {
		s.logger.Error("load history", "error", err, "did", did)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	result := make([]historyPointAPI, 0, len(points))
	for _, point := range points {
		result = append(result, historyPointAPI{
			TS:                 point.TS,
			Available:          point.Available,
			IsOn:               point.IsOn,
			TargetTemperature:  point.TargetTemperature,
			CurrentTemperature: point.CurrentTemperature,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"did": did, "points": result})
}

func (s *Server) handleSystemStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.store.CollectorStatus(r.Context())
	if err != nil {
		s.logger.Error("load collector status", "error", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_required":   s.client.ReauthRequired(),
		"cloud_connected": status.CloudConnected,
		"last_poll_at":    status.LastPollAt,
		"last_success_at": status.LastSuccessAt,
		"last_error":      status.LastError,
		"updated_at":      status.UpdatedAt,
	})
}

func (s *Server) handleLogsAPI(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit := 200
	if value := r.URL.Query().Get("limit"); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 && parsed <= 1000 {
			limit = parsed
		}
	}
	entries, err := s.store.LogsAfter(r.Context(), after, limit)
	if err != nil {
		s.logger.Error("load logs", "error", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func historyInterval(width time.Duration) time.Duration {
	switch {
	case width <= 6*time.Hour:
		return 0
	case width <= 24*time.Hour:
		return 5 * time.Minute
	case width <= 7*24*time.Hour:
		return 15 * time.Minute
	default:
		return time.Hour
	}
}

func formatFloat(value *float64) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f °C", *value)
}

func formatTimePointer(value *time.Time) string {
	if value == nil {
		return "-"
	}
	return value.UTC().Format(time.RFC3339)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		_ = err
	}
}
