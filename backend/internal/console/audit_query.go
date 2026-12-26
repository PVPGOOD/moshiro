package console

import (
	"context"
	"strings"
	"time"
)

// AuditQueryFilter filters audit_events across full history without the UI's 50-row page cap.
type AuditQueryFilter struct {
	FromTime     time.Time
	ToTime       time.Time
	Category     string
	Action       string
	IP           string
	Actor        string
	RequestID    string
	ExcludeNoise bool
	Limit        int
}

func isNoisyAuditEvent(ev auditEvent) bool {
	if ev.Action != "mcp_tool_called" {
		return false
	}
	// Errors and write-scoped MCP calls are never folded as noise.
	if strings.Contains(ev.Detail, "(error:") || strings.HasSuffix(ev.Target, ":write") {
		return false
	}
	return true
}

func (c *Console) queryAuditEvents(ctx context.Context, f AuditQueryFilter) ([]auditEvent, int, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	where := `WHERE 1=1`
	var args []any
	if !f.FromTime.IsZero() {
		where += ` AND created_at >= ?`
		args = append(args, f.FromTime.UTC().Format(time.RFC3339))
	}
	if !f.ToTime.IsZero() {
		where += ` AND created_at <= ?`
		args = append(args, f.ToTime.UTC().Format(time.RFC3339Nano))
	}
	if act := strings.TrimSpace(f.Action); act != "" {
		where += ` AND action = ?`
		args = append(args, act)
	}
	if ip := strings.TrimSpace(f.IP); ip != "" {
		where += ` AND ip LIKE ?`
		args = append(args, "%"+ip+"%")
	}
	if actor := strings.TrimSpace(f.Actor); actor != "" {
		where += ` AND actor LIKE ?`
		args = append(args, "%"+actor+"%")
	}
	if reqID := strings.TrimSpace(f.RequestID); reqID != "" {
		where += ` AND request_id = ?`
		args = append(args, reqID)
	}
	fetchLimit := limit * 3
	if fetchLimit > 3000 {
		fetchLimit = 3000
	}
	args = append(args, fetchLimit)

	rows, err := c.db.QueryContext(ctx, `
		SELECT id, action, actor, target, detail, created_at, request_id, ip, ua
		FROM audit_events `+where+` ORDER BY id DESC LIMIT ?
	`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]auditEvent, 0, limit)
	foldedNoise := 0
	cat := strings.TrimSpace(f.Category)
	for rows.Next() {
		var ev auditEvent
		if err := rows.Scan(&ev.ID, &ev.Action, &ev.Actor, &ev.Target, &ev.Detail, &ev.CreatedAt, &ev.RequestID, &ev.IP, &ev.UA); err != nil {
			return nil, 0, err
		}
		if cat != "" && cat != "all" && !matchAuditCategory(ev.Action, cat) {
			continue
		}
		if f.ExcludeNoise && isNoisyAuditEvent(ev) {
			foldedNoise++
			continue
		}
		ev.ActionLabel = actionLabel(ev.Action, ev.Detail)
		ev.ActionTone = actionTone(ev.Action)
		out = append(out, ev)
		if len(out) >= limit {
			break
		}
	}
	return out, foldedNoise, rows.Err()
}

// pruneAuditEvents cleans noisy read-only MCP audit rows aggressively while retaining security events longer.
func (c *Console) pruneAuditEvents(ctx context.Context, noiseDays, securityDays int, dryRun bool) (noiseRows, securityRows int64, err error) {
	now := time.Now().UTC()
	if noiseDays > 0 {
		cut := now.AddDate(0, 0, -noiseDays).Format(time.RFC3339)
		_ = c.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM audit_events
			WHERE action = 'mcp_tool_called' AND target LIKE '%:read' AND detail NOT LIKE '%(error:%' AND created_at < ?
		`, cut).Scan(&noiseRows)
		if !dryRun && noiseRows > 0 {
			_, err = c.db.ExecContext(ctx, `
				DELETE FROM audit_events
				WHERE action = 'mcp_tool_called' AND target LIKE '%:read' AND detail NOT LIKE '%(error:%' AND created_at < ?
			`, cut)
			if err != nil {
				return noiseRows, 0, err
			}
		}
	}
	if securityDays > 0 {
		cut := now.AddDate(0, 0, -securityDays).Format(time.RFC3339)
		_ = c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE created_at < ?`, cut).Scan(&securityRows)
		if !dryRun && securityRows > 0 {
			_, err = c.db.ExecContext(ctx, `DELETE FROM audit_events WHERE created_at < ?`, cut)
			if err != nil {
				return noiseRows, securityRows, err
			}
		}
	}
	if !dryRun {
		_, _ = c.db.ExecContext(ctx, `PRAGMA incremental_vacuum(128)`)
	}
	return noiseRows, securityRows, nil
}
