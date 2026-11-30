package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// AuditFilter filters audit log queries.
type AuditFilter struct {
	Category string
	Status   string
	Query    string
	Limit    int
	Offset   int
}

func (s *Store) RecordAuditLog(ctx context.Context, entry *model.AuditLog) error {
	if entry.Status != "failed" {
		entry.Status = "success"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_logs(user_id, username, category, action, target_type, target_id, status, detail, ip)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.UserID, entry.Username, entry.Category, entry.Action, entry.TargetType, entry.TargetID, entry.Status, entry.Detail, entry.IP)
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, f AuditFilter) ([]model.AuditLog, int, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}

	var conds []string
	var args []any

	if f.Category != "" {
		conds = append(conds, "category = ?")
		args = append(args, f.Category)
	}
	if f.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, f.Status)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		conds = append(conds, "(username LIKE ? OR action LIKE ? OR target_id LIKE ? OR detail LIKE ? OR ip LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like, like, like)
	}

	where := "1=1"
	if len(conds) > 0 {
		where = strings.Join(conds, " AND ")
	}

	var total int
	if err := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM audit_logs WHERE %s`, where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	querySQL := fmt.Sprintf(`
		SELECT id, user_id, username, category, action, target_type, target_id, status, detail, ip, created_at
		FROM audit_logs
		WHERE %s
		ORDER BY id DESC
		LIMIT ? OFFSET ?
	`, where)
	listArgs := append(append([]any{}, args...), f.Limit, f.Offset)
	rows, err := s.db.QueryContext(ctx, querySQL, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]model.AuditLog, 0)
	for rows.Next() {
		var item model.AuditLog
		var uid sql.NullInt64
		if err := rows.Scan(
			&item.ID, &uid, &item.Username, &item.Category, &item.Action,
			&item.TargetType, &item.TargetID, &item.Status, &item.Detail, &item.IP, &item.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		if uid.Valid {
			v := uid.Int64
			item.UserID = &v
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *Store) PurgeOldAuditLogs(ctx context.Context, retainDays int) (int64, error) {
	if retainDays <= 0 {
		res, err := s.db.ExecContext(ctx, `DELETE FROM audit_logs`)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	modifier := fmt.Sprintf("-%d days", retainDays)
	res, err := s.db.ExecContext(ctx, `DELETE FROM audit_logs WHERE created_at < datetime('now', ?)`, modifier)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
