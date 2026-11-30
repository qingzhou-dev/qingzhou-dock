package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/auth"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.CountUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"needs_setup": count == 0,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.CountUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if count > 0 {
		writeError(w, http.StatusConflict, "initial admin already exists")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "username required and password must be at least 6 characters")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	user, err := s.store.CreateUser(r.Context(), req.Username, hash, model.RoleAdmin)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	token, err := auth.SignJWT(s.jwtSecret, user, 7*24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, user, "auth", "auth.setup", "user", user.ID, "success", "初始化系统管理员")
	writeJSON(w, http.StatusCreated, map[string]any{
		"access_token": token,
		"user":         user,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	uname := strings.TrimSpace(req.Username)
	user, err := s.store.GetUserByUsername(r.Context(), uname)
	if err != nil || !user.IsActive || !auth.CheckPassword(user.PasswordHash, req.Password) {
		s.recordAudit(r, &model.User{Username: uname}, "auth", "auth.login", "user", uname, "failed", "用户名或密码错误 / 账号已停用")
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	token, err := auth.SignJWT(s.jwtSecret, user, 7*24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, user, "auth", "auth.login", "user", user.ID, "success", "登录成功")
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": token,
		"user":         user,
	})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	libIDs, err := s.store.GetUserLibraryIDs(r.Context(), u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	isAdmin, _ := s.store.IsUserAdmin(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":                u,
		"is_admin":            isAdmin,
		"allowed_library_ids": libIDs,
	})
}
