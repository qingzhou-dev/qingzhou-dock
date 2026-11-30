package server

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
)

func (s *Server) recordAudit(r *http.Request, actor *model.User, category, action, targetType string, targetID any, status, detail string) {
	if actor == nil {
		actor = currentUser(r)
	}
	var uid *int64
	username := ""
	if actor != nil {
		idCopy := actor.ID
		uid = &idCopy
		username = actor.Username
	}
	tid := ""
	if targetID != nil {
		tid = fmt.Sprint(targetID)
		if tid == "0" {
			tid = ""
		}
	}
	_ = s.store.RecordAuditLog(r.Context(), &model.AuditLog{
		UserID:     uid,
		Username:   username,
		Category:   category,
		Action:     action,
		TargetType: targetType,
		TargetID:   tid,
		Status:     status,
		Detail:     detail,
		IP:         clientIP(r),
	})
}

func clientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (s *Server) handleAdminListAuditLogs(w http.ResponseWriter, r *http.Request) {
	items, total, err := s.store.ListAuditLogs(r.Context(), repository.AuditFilter{
		Category: strings.TrimSpace(r.URL.Query().Get("category")),
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		Query:    r.URL.Query().Get("q"),
		Limit:    parseIntQuery(r, "limit", 50),
		Offset:   parseIntQuery(r, "offset", 0),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": total,
	})
}

func (s *Server) handleAdminPurgeAuditLogs(w http.ResponseWriter, r *http.Request) {
	retainDays := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("retain_days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			retainDays = n
		}
	}
	deleted, err := s.store.PurgeOldAuditLogs(r.Context(), retainDays)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, nil, "settings", "audit.purge", "audit_logs", "", "success", fmt.Sprintf("retain_days=%d, deleted=%d", retainDays, deleted))
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":     deleted,
		"retain_days": retainDays,
	})
}
