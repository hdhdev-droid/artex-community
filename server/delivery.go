package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
	"github.com/google/uuid"
)

type deliveryActor struct {
	Name        string `json:"name"`
	Role        string `json:"role"`
	Project     string `json:"project"`
	ProjectName string `json:"project_name,omitempty"`
	ID          string `json:"-"`
	TokenHash   []byte `json:"-"`
}

func (a deliveryActor) label() string {
	if a.ID == "" {
		return a.Name
	}
	return fmt.Sprintf("%s [%s]", a.Name, a.ID)
}

func (s *Server) registerDelivery(admin, shared *http.ServeMux) {
	admin.HandleFunc("GET /api/delivery/projects", s.deliveryProjects)
	admin.HandleFunc("POST /api/delivery/projects", s.deliveryCreateProject)
	for _, pattern := range []string{"/{resource}", "/{resource}/{item}"} {
		admin.HandleFunc("/api/delivery/{project}"+pattern, func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("project")
			if _, err := uuid.Parse(id); err != nil {
				writeErr(w, 404, "delivery project not found")
				return
			}
			s.deliveryProject(w, r, deliveryActor{Name: "ARTEX", Role: "admin", Project: id})
		})
		shared.HandleFunc("/api/report-access"+pattern, s.deliveryShared)
	}
}

func (s *Server) deliveryShared(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found || len(token) != 64 {
		writeErr(w, 401, "invalid project access key")
		return
	}
	pg := s.pg(w)
	if pg == nil {
		return
	}
	hash := sha256.Sum256([]byte(token))
	var a deliveryActor
	a.TokenHash = hash[:]
	err := pg.QueryRowContext(r.Context(), `SELECT m.id::text, m.project_id::text, m.name, m.role, p.name
FROM delivery_members m JOIN delivery_projects p ON p.id=m.project_id
WHERE m.token_hash=$1 AND m.revoked_at IS NULL AND (m.expires_at IS NULL OR m.expires_at>now())`, hash[:]).
		Scan(&a.ID, &a.Project, &a.Name, &a.Role, &a.ProjectName)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 401, "invalid project access key")
		return
	}
	if err != nil {
		deliveryError(w, err)
		return
	}
	s.deliveryProject(w, r, a)
}

func (s *Server) deliveryProjects(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	ctx := r.Context()
	projects, err := deliveryRows(ctx, pg.DB, `
SELECT jsonb_build_object('id',p.id::text,'name',p.name,'company',c.name,'task',p.task_id::text)
FROM delivery_projects p JOIN companies c ON c.id=p.company_id ORDER BY c.name,p.name,p.id`)
	if err != nil {
		deliveryError(w, err)
		return
	}
	sources, err := deliveryRows(ctx, pg.DB, `
SELECT jsonb_build_object('company_id',c.id::text,'task_id',t.id::text,'company',c.name,
    'task',COALESCE(NULLIF(t.name,''),NULLIF(t.description,''),t.id::text))
FROM task_scope ts JOIN tasks t ON t.id=ts.task_id JOIN companies c ON c.id=ts.company_id
WHERE ts.kind='company'
AND NOT EXISTS (SELECT 1 FROM task_scope other WHERE other.task_id=t.id AND other.kind='company' AND other.company_id<>c.id)
AND NOT EXISTS (SELECT 1 FROM delivery_projects p WHERE p.company_id=c.id AND p.task_id=t.id)
ORDER BY t.id DESC`)
	if err != nil {
		deliveryError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"projects": projects, "sources": sources})
}

func (s *Server) deliveryCreateProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name      string `json:"name"`
		CompanyID string `json:"company_id"`
		TaskID    string `json:"task_id"`
	}
	if !deliveryDecode(w, r, &input) || !deliveryText(&input.Name, 160, true) {
		deliveryBadInput(w, "invalid project name or source")
		return
	}
	company, okCompany := deliveryNumericID(input.CompanyID)
	task, okTask := deliveryNumericID(input.TaskID)
	if !okCompany || !okTask {
		deliveryBadInput(w, "invalid project source")
		return
	}
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id := uuid.NewString()
	a := deliveryActor{Name: "ARTEX", Role: "admin", Project: id}
	err := deliveryTx(r.Context(), pg, a, "project.created", id, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), `
INSERT INTO delivery_projects(id,company_id,task_id,name)
SELECT $1::uuid, $2, $3, $4 WHERE EXISTS (
    SELECT 1 FROM task_scope WHERE task_id=$3 AND kind='company' AND company_id=$2
) AND NOT EXISTS (
    SELECT 1 FROM task_scope WHERE task_id=$3 AND kind='company' AND company_id<>$2
) ON CONFLICT(company_id,task_id) DO NOTHING`, id, company, task, input.Name)
		return deliveryChanged(result, err)
	})
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeJSON(w, 201, map[string]string{"id": id})
}

func (s *Server) deliveryProject(w http.ResponseWriter, r *http.Request, a deliveryActor) {
	w.Header().Set("Cache-Control", "no-store")
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var exists bool
	ctx := r.Context()
	err := pg.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM delivery_projects WHERE id=$1)`, a.Project).Scan(&exists)
	if err != nil {
		deliveryError(w, err)
		return
	}
	if !exists {
		writeErr(w, 404, "delivery project not found")
		return
	}
	resource, item := r.PathValue("resource"), r.PathValue("item")
	switch resource {
	case "identity":
		if r.Method == "GET" && item == "" {
			if a.ID != "" {
				err := deliveryTx(ctx, pg, a, "member.connected", a.ID, func(*sql.Tx) error { return nil })
				if err != nil {
					deliveryError(w, err)
					return
				}
			}
			writeJSON(w, 200, a)
			return
		}
	case "reports":
		if r.Method == "GET" {
			deliveryReadReports(w, r, pg, a, item)
			return
		}
		if r.Method == "POST" && item == "" && a.Role != "customer" {
			deliveryDraft(w, r, pg, a, "")
			return
		}
		if r.Method == "PUT" && item != "" && a.Role != "customer" {
			deliveryDraft(w, r, pg, a, item)
			return
		}
		if r.Method == "POST" && item != "" && a.Role == "admin" {
			deliveryPublish(w, r, pg, a, item)
			return
		}
	case "download":
		if r.Method == "GET" && item != "" {
			deliveryDownload(w, r, pg, a, item)
			return
		}
	case "preview":
		if r.Method == "GET" && item != "" && a.Role != "customer" {
			deliveryPreview(w, r, pg, a, item)
			return
		}
	case "withdraw":
		if r.Method == "POST" && item != "" && a.Role == "admin" {
			deliveryWithdraw(w, r, pg, a, item)
			return
		}
	case "findings":
		if a.Role == "customer" {
			break
		}
		if r.Method == "GET" {
			deliveryReadFindings(w, r, pg, a, item)
			return
		}
		if r.Method == "PUT" && item != "" {
			deliverySaveTriage(w, r, pg, a, item)
			return
		}
	case "documents":
		if a.Role != "customer" {
			deliveryDocuments(w, r, pg, a, item)
			return
		}
	case "attributions":
		if a.Role == "admin" {
			deliveryAttribution(w, r, pg, a, item)
			return
		}
	case "templates":
		if a.Role != "customer" {
			deliveryTemplates(w, r, pg, a, item)
			return
		}
	case "members":
		if a.Role == "admin" {
			deliveryMembers(w, r, pg, a, item)
			return
		}
	case "audit":
		if a.Role == "admin" && r.Method == "GET" && item == "" {
			deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('id',id::text,'actor',actor,'action',action,'subject',subject,'date',created_at)
FROM delivery_audit WHERE project_id=$1 ORDER BY id DESC LIMIT 200`, a.Project)
			return
		}
	}
	writeErr(w, 404, "delivery resource unavailable")
}

func deliveryMembers(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	ctx := r.Context()
	switch {
	case r.Method == "GET" && id == "":
		deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('id',id::text,'name',name,'role',role,'revoked_at',revoked_at,'expires_at',expires_at)
FROM delivery_members WHERE project_id=$1 ORDER BY created_at DESC`, a.Project)
	case r.Method == "POST" && id == "":
		var input struct {
			Name    string `json:"name"`
			Role    string `json:"role"`
			TTLDays int    `json:"ttl_days"`
		}
		if !deliveryDecode(w, r, &input) || !deliveryText(&input.Name, 100, true) ||
			(input.Role != "analyst" && input.Role != "customer") || input.TTLDays < 0 || input.TTLDays > 365 {
			deliveryBadInput(w, "invalid member")
			return
		}
		deliveryIssueMember(w, r, pg, a, "", input.Name, input.Role, input.TTLDays)
	case r.Method == "POST" && deliveryUUID(id):
		var input struct {
			TTLDays int `json:"ttl_days"`
		}
		if !deliveryDecode(w, r, &input) || input.TTLDays < 0 || input.TTLDays > 365 {
			deliveryBadInput(w, "invalid key lifetime")
			return
		}
		deliveryIssueMember(w, r, pg, a, id, "", "", input.TTLDays)
	case r.Method == "DELETE" && deliveryUUID(id):
		err := deliveryTx(ctx, pg, a, "member.revoked", id, func(tx *sql.Tx) error {
			result, err := tx.ExecContext(ctx, `UPDATE delivery_members SET revoked_at=now() WHERE project_id=$1 AND id=$2 AND revoked_at IS NULL`, a.Project, id)
			return deliveryChanged(result, err)
		})
		deliveryResult(w, err)
	default:
		writeErr(w, 404, "delivery resource unavailable")
	}
}

func deliveryIssueMember(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id, name, role string, days int) {
	if days == 0 {
		days = 30
	}
	expires := time.Now().UTC().AddDate(0, 0, days)
	token, err := randomToken(64)
	if err != nil {
		deliveryError(w, err)
		return
	}
	hash := sha256.Sum256([]byte(token))
	ctx := r.Context()
	create := id == ""
	action, status := "member.rotated", http.StatusOK
	if create {
		id = uuid.NewString()
		action, status = "member.created", http.StatusCreated
	}
	err = deliveryTx(ctx, pg, a, action, id, func(tx *sql.Tx) error {
		if create {
			_, err := tx.ExecContext(ctx, `INSERT INTO delivery_members(id,project_id,name,role,token_hash,expires_at)
VALUES($1,$2,$3,$4,$5,$6)`, id, a.Project, name, role, hash[:], expires)
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE delivery_members SET token_hash=$3,expires_at=$4
WHERE id=$1 AND project_id=$2 AND revoked_at IS NULL`, id, a.Project, hash[:], expires)
		return deliveryChanged(result, err)
	})
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeJSON(w, status, map[string]any{"token": token, "expires_at": expires})
}

func deliveryRows(ctx context.Context, q *sql.DB, stmt string, args ...any) ([]json.RawMessage, error) {
	rows, err := q.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]json.RawMessage, 0)
	for rows.Next() {
		var value []byte
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(value))
	}
	return out, rows.Err()
}

func deliveryJSONRows(w http.ResponseWriter, r *http.Request, pg *db.DB, stmt string, args ...any) {
	out, err := deliveryRows(r.Context(), pg.DB, stmt, args...)
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeJSON(w, 200, out)
}

var (
	errDeliveryConflict = errors.New("source changed or is unavailable in this project")
	errDeliveryInvalid  = errors.New("invalid or incomplete report data")
)

func deliveryTx(ctx context.Context, pg *db.DB, a deliveryActor, action, subject string, work func(*sql.Tx) error) error {
	tx, err := pg.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var locked string
	if action != "project.created" {
		if err := tx.QueryRowContext(ctx, `SELECT id::text FROM delivery_projects WHERE id=$1 FOR UPDATE`, a.Project).Scan(&locked); err != nil {
			return err
		}
	}
	if a.ID != "" {
		if err := tx.QueryRowContext(ctx, `SELECT id::text FROM delivery_members
WHERE id=$1 AND project_id=$2 AND token_hash=$3 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())`,
			a.ID, a.Project, a.TokenHash).Scan(&locked); err != nil {
			return err
		}
	}
	if work != nil {
		if err := work(tx); err != nil {
			return err
		}
	}
	if err := deliveryAudit(ctx, tx, a, action, subject); err != nil {
		return err
	}
	return tx.Commit()
}

func deliveryAudit(ctx context.Context, tx *sql.Tx, a deliveryActor, action, subject string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO delivery_audit(project_id,actor,action,subject) VALUES($1,$2,$3,$4)`,
		a.Project, a.label(), action, subject)
	return err
}

func deliveryChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count > 0 {
		return err
	}
	return errDeliveryConflict
}

func deliveryDecode(w http.ResponseWriter, r *http.Request, input any) bool {
	reader := json.NewDecoder(http.MaxBytesReader(w, r.Body, 300_000))
	reader.DisallowUnknownFields()
	return reader.Decode(input) == nil && reader.Decode(new(any)) == io.EOF
}

func deliveryText(value *string, max int, required bool) bool {
	*value = strings.TrimSpace(*value)
	return (len(*value) > 0 || !required) && utf8.RuneCountInString(*value) <= max &&
		strings.IndexFunc(*value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' }) == -1
}

func deliveryPublicText(value *string, max int, required bool) bool {
	if !deliveryText(value, max, required) {
		return false
	}
	*value = report.MaskDeliveryText(*value)
	return true
}

func deliveryUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}

func deliveryNumericID(value string) (int64, bool) {
	id, err := strconv.ParseInt(value, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

func deliveryBadInput(w http.ResponseWriter, message string) { writeErr(w, 400, message) }

func deliveryResult(w http.ResponseWriter, err error) {
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func deliveryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeErr(w, 404, "delivery resource unavailable")
	case errors.Is(err, errDeliveryConflict):
		writeErr(w, 409, errDeliveryConflict.Error())
	case errors.Is(err, errDeliveryInvalid):
		writeErr(w, 400, errDeliveryInvalid.Error())
	default:
		log.Printf("[delivery] %T", err)
		writeErr(w, 500, "delivery operation failed")
	}
}
