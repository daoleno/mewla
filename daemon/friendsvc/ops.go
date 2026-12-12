package friendsvc

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Operator routes are read-only views for the people who run the service.
// They use the same signed request as every other route; the signing
// computer's account must be one of Config.Operators. Friends does not have
// to be turned on for that account.

const opsPageSize = 100

// reportView is one report filed after the cursor, with what the operator
// needs to judge it without opening the database: the reported item, a link
// that opens it in the app, how many different people reported it in all,
// and whether it is hidden.
type reportView struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	TargetID  string `json:"target_id"`
	PostID    string `json:"post_id,omitempty"`
	Link      string `json:"link,omitempty"`
	Reason    string `json:"reason"`
	CreatedAt int64  `json:"created_at"`
	Reporters int    `json:"reporters"`
	Hidden    bool   `json:"hidden"`
	Exists    bool   `json:"exists"`
	Author    string `json:"author,omitempty"`
	Text      string `json:"text,omitempty"`
}

func (s *Service) operator(next func(w http.ResponseWriter, r *http.Request, account Account)) http.HandlerFunc {
	return s.signed(func(w http.ResponseWriter, r *http.Request, account Account) {
		if !s.isOperator(account.ID) {
			writeError(w, http.StatusForbidden, "not_operator")
			return
		}
		next(w, r, account)
	})
}

func (s *Service) isOperator(accountID string) bool {
	for _, id := range s.config.Operators {
		if id != "" && id == accountID {
			return true
		}
	}
	return false
}

// handleOpsReports lists reports filed after the cursor, oldest first. The
// cursor is the "next" of the previous page: "<created_at ms>:<report id>",
// or a bare millisecond time to start from (that millisecond included). An
// empty cursor starts at the beginning.
func (s *Service) handleOpsReports(w http.ResponseWriter, r *http.Request, _ Account) {
	afterAt, afterID, ok := parseReportCursor(r.URL.Query().Get("after"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_cursor")
		return
	}
	rows, err := s.config.Store.db.QueryContext(r.Context(),
		`SELECT r.id, r.kind, r.target_id, r.reason, r.created_at,
		        (SELECT COUNT(*) FROM reports x WHERE x.kind = r.kind AND x.target_id = r.target_id),
		        CASE r.kind WHEN 'post' THEN p.id IS NOT NULL WHEN 'comment' THEN c.id IS NOT NULL ELSE t.id IS NOT NULL END,
		        COALESCE(CASE r.kind WHEN 'post' THEN p.hidden WHEN 'comment' THEN c.hidden ELSE t.hidden END, 0),
		        COALESCE(c.post_id, ''),
		        COALESCE(CASE r.kind WHEN 'post' THEN pa.handle WHEN 'comment' THEN ca.handle ELSE t.handle END, ''),
		        COALESCE(CASE r.kind WHEN 'post' THEN p.text WHEN 'comment' THEN c.text ELSE t.bio END, '')
		 FROM reports r
		 LEFT JOIN posts p ON r.kind = 'post' AND p.id = r.target_id
		 LEFT JOIN people pa ON pa.id = p.person_id
		 LEFT JOIN comments c ON r.kind = 'comment' AND c.id = r.target_id
		 LEFT JOIN people ca ON ca.id = c.person_id
		 LEFT JOIN people t ON r.kind = 'person' AND t.id = r.target_id
		 WHERE r.created_at > ?1 OR (r.created_at = ?1 AND r.id > ?2)
		 ORDER BY r.created_at, r.id
		 LIMIT ?3`, afterAt, afterID, opsPageSize+1)
	if err != nil {
		s.internalError(w, "ops reports", err)
		return
	}
	defer rows.Close()
	list := []reportView{}
	for rows.Next() {
		var v reportView
		var exists, hidden int
		if err := rows.Scan(&v.ID, &v.Kind, &v.TargetID, &v.Reason, &v.CreatedAt, &v.Reporters, &exists, &hidden, &v.PostID, &v.Author, &v.Text); err != nil {
			s.internalError(w, "ops reports", err)
			return
		}
		v.Exists, v.Hidden = exists != 0, hidden != 0
		v.Text = clip(v.Text, 280)
		v.Link = reportLink(v)
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		s.internalError(w, "ops reports", err)
		return
	}
	more := len(list) > opsPageSize
	if more {
		list = list[:opsPageSize]
	}
	next := r.URL.Query().Get("after")
	if len(list) > 0 {
		last := list[len(list)-1]
		next = strconv.FormatInt(last.CreatedAt, 10) + ":" + last.ID
	}
	writeJSON(w, http.StatusOK, map[string]any{"reports": list, "next": next, "more": more})
}

// reportLink opens the reported item in the app: a post, the post a comment
// is under, or a person's profile. A deleted item has no link.
func reportLink(v reportView) string {
	if !v.Exists {
		return ""
	}
	switch v.Kind {
	case "post":
		return "mewla://friends/post/" + url.PathEscape(v.TargetID)
	case "comment":
		return "mewla://friends/post/" + url.PathEscape(v.PostID)
	case "person":
		return "mewla://friends/person/" + url.PathEscape(v.TargetID)
	}
	return ""
}

func parseReportCursor(raw string) (int64, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, "", true
	}
	at, id, _ := strings.Cut(raw, ":")
	ms, err := strconv.ParseInt(at, 10, 64)
	if err != nil || ms < 0 {
		return 0, "", false
	}
	return ms, id, true
}
