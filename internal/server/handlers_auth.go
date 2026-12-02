package server

import (
	"fmt"
	"net/http"
	"strconv"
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
		writeError(w, http.StatusConflict, "系统管理员已存在，请直接登录")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "请输入用户名，且密码长度至少为 6 位")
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
	ip := normalizeLoginIP(r)
	if locked, retryAfter := s.loginGuard.check(ip); locked {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retryAfter)))
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("登录失败次数过多，该 IP 已被锁定，请 %s后再试", formatDurationZH(retryAfter)))
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	uname := strings.TrimSpace(req.Username)
	if uname == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "请输入用户名和密码")
		return
	}

	user, err := s.store.GetUserByUsername(r.Context(), uname)
	if err != nil || !user.IsActive || !auth.CheckPassword(user.PasswordHash, req.Password) {
		lockedNow, remaining, retryAfter := s.loginGuard.recordFailure(ip)
		if lockedNow {
			s.recordAudit(r, &model.User{Username: uname}, "auth", "auth.login", "user", uname, "failed",
				fmt.Sprintf("连续登录失败达到上限，IP %s 已锁定 10 分钟", ip))
			w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retryAfter)))
			writeError(w, http.StatusTooManyRequests, fmt.Sprintf("连续登录失败次数过多，该 IP 已被锁定 %s，请稍后再试", formatDurationZH(retryAfter)))
			return
		}
		s.recordAudit(r, &model.User{Username: uname}, "auth", "auth.login", "user", uname, "failed",
			fmt.Sprintf("用户名或密码错误 / 账号已停用（剩余 %d 次尝试机会）", remaining))
		writeError(w, http.StatusUnauthorized, fmt.Sprintf("用户名或密码错误或账号已停用（还剩 %d 次尝试机会，连续失败将锁定 10 分钟）", remaining))
		return
	}

	s.loginGuard.recordSuccess(ip)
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
