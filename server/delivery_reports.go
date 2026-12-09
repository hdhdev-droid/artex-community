package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
	"github.com/google/uuid"
)

type deliveryFindingSelection struct {
	ID               string            `json:"id"`
	Evidence         []string          `json:"evidence"`
	EvidenceCaptions map[string]string `json:"evidence_captions"`
	IncludeNote      bool              `json:"include_note"`
}

type deliveryDraftInput struct {
	Title           string                     `json:"title"`
	Summary         string                     `json:"summary"`
	Language        string                     `json:"language"`
	Template        string                     `json:"template"`
	TemplateVersion int                        `json:"template_version"`
	Revision        int64                      `json:"revision"`
	ReplacesID      string                     `json:"replaces_id"`
	Findings        []deliveryFindingSelection `json:"findings"`
	Citations       []struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	} `json:"citations"`
}

func deliveryDraft(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	var input deliveryDraftInput
	if !deliveryDecode(w, r, &input) || !deliveryPublicText(&input.Title, 160, true) ||
		!deliveryPublicText(&input.Summary, 6000, true) || len(input.Findings) == 0 ||
		len(input.Findings) > 50 || len(input.Citations) > 30 ||
		(input.Template == "") != (input.TemplateVersion == 0) || input.TemplateVersion < 0 || input.TemplateVersion > 2147483647 ||
		(id != "" && (!deliveryUUID(id) || input.Revision < 1)) || (id == "" && input.Revision != 0) ||
		(input.ReplacesID != "" && (!deliveryUUID(input.ReplacesID) || input.ReplacesID == id)) {
		deliveryBadInput(w, "title, summary and 1–50 findings are required")
		return
	}
	if input.Language != "" && input.Language != "ko" && input.Language != "en" {
		deliveryBadInput(w, "unsupported report language")
		return
	}
	create := id == ""
	action, status := "report.updated", http.StatusOK
	if create {
		id = uuid.NewString()
		action, status = "report.drafted", http.StatusCreated
	}
	ctx := r.Context()
	err := deliveryTx(ctx, pg, a, action, id, func(tx *sql.Tx) error {
		if !create {
			var revision int64
			var original string
			err := tx.QueryRowContext(ctx, `SELECT revision,COALESCE(replaces_id::text,'')
FROM delivery_reports WHERE project_id=$1 AND id=$2 AND published_at IS NULL FOR UPDATE`, a.Project, id).Scan(&revision, &original)
			if err != nil {
				return err
			}
			if revision != input.Revision || original != input.ReplacesID {
				return errDeliveryConflict
			}
		}
		if input.ReplacesID != "" {
			var original string
			err := tx.QueryRowContext(ctx, `SELECT old.id::text FROM delivery_reports old
WHERE old.project_id=$1 AND old.id=$2 AND old.published_at IS NOT NULL
AND NOT EXISTS (SELECT 1 FROM delivery_reports newer WHERE newer.replaces_id=old.id AND newer.published_at IS NOT NULL)`,
				a.Project, input.ReplacesID).Scan(&original)
			if errors.Is(err, sql.ErrNoRows) {
				return errDeliveryConflict
			}
			if err != nil {
				return err
			}
		}
		snapshot, err := buildDeliverySnapshot(ctx, tx, a.Project, input)
		if err != nil {
			return err
		}
		body, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		if create {
			_, err = tx.ExecContext(ctx, `INSERT INTO delivery_reports(id,project_id,snapshot,created_by,replaces_id)
VALUES($1,$2,$3::jsonb,$4,NULLIF($5,'')::uuid)`, id, a.Project, string(body), a.label(), input.ReplacesID)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE delivery_reports SET snapshot=$3::jsonb,revision=revision+1
WHERE project_id=$1 AND id=$2`, a.Project, id, string(body))
		}
		return err
	})
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeJSON(w, status, map[string]string{"id": id})
}

func buildDeliverySnapshot(ctx context.Context, tx *sql.Tx, project string, input deliveryDraftInput) (report.DeliverySnapshot, error) {
	snapshot := report.DeliverySnapshot{
		Title: input.Title, Summary: input.Summary, Language: input.Language, Template: input.Template, TemplateVersion: input.TemplateVersion,
		Findings: make([]report.DeliveryFinding, 0, len(input.Findings)),
		Citations: make([]report.DeliveryCitation, 0, len(input.Citations)),
	}
	if err := tx.QueryRowContext(ctx, `SELECT name FROM delivery_projects WHERE id=$1`, project).Scan(&snapshot.Project); err != nil {
		return snapshot, err
	}
	snapshot.Project = report.MaskDeliveryText(snapshot.Project)
	if input.Template != "" {
		var logo []byte
		err := tx.QueryRowContext(ctx, `SELECT issuer,author,COALESCE(logo,'null'::jsonb) FROM delivery_templates WHERE project_id=$1 AND name=$2 AND version=$3`,
			project, input.Template, input.TemplateVersion).Scan(&snapshot.Issuer, &snapshot.Author, &logo)
		if err != nil {
			return snapshot, err
		}
		if err := json.Unmarshal(logo, &snapshot.Logo); err != nil {
			return snapshot, err
		}
	}
	findingIDs := make(map[string]bool, len(input.Findings))
	for _, selection := range input.Findings {
		if findingIDs[selection.ID] {
			return snapshot, errDeliveryInvalid
		}
		findingIDs[selection.ID] = true
		finding, err := loadDeliveryFinding(ctx, tx, project, selection)
		if err != nil {
			return snapshot, err
		}
		snapshot.Findings = append(snapshot.Findings, finding)
	}
	citations := make(map[string]bool, len(input.Citations))
	for _, selected := range input.Citations {
		key := selected.ID + "/" + strconv.Itoa(selected.Version)
		if !deliveryUUID(selected.ID) || selected.Version < 1 || selected.Version > 2147483647 || citations[key] {
			return snapshot, errDeliveryInvalid
		}
		citations[key] = true
		citation := report.DeliveryCitation{ID: selected.ID}
		err := tx.QueryRowContext(ctx, `SELECT name,version FROM delivery_documents WHERE project_id=$1 AND id=$2 AND version=$3`,
			project, selected.ID, selected.Version).Scan(&citation.Name, &citation.Version)
		if err != nil {
			return snapshot, err
		}
		snapshot.Citations = append(snapshot.Citations, citation)
	}
	return snapshot, nil
}

func loadDeliveryFinding(ctx context.Context, tx *sql.Tx, project string, selection deliveryFindingSelection) (report.DeliveryFinding, error) {
	id, ok := deliveryNumericID(selection.ID)
	finding := report.DeliveryFinding{ID: selection.ID, Evidence: []report.DeliveryEvidence{}, Defense: []report.DeliveryDefense{}}
	if !ok || len(selection.Evidence) > 20 {
		return finding, errDeliveryInvalid
	}
	var details, evidence, defense []byte
	err := tx.QueryRowContext(ctx, `SELECT `+deliveryStatus+`,`+deliverySeverity+`,f.evidence_version::text,`+
		deliveryReviewRevision+`,`+deliveryAttributionRevision+`,`+deliveryReviewJSON+`,`+deliveryEvidenceJSON+`,`+db.DeliveryDefenseObservationsSQL+
		deliveryFindingScope+` AND f.id=$2 FOR SHARE OF f`, project, id).
		Scan(&finding.Status, &finding.Severity, &finding.EvidenceVersion, &finding.ReviewRevision, &finding.AttributionRevision, &details, &evidence, &defense)
	if err != nil {
		return finding, err
	}
	if err := json.Unmarshal(details, &finding.Review); err != nil {
		return finding, err
	}
	if finding.Review.Title == "" {
		return finding, errDeliveryInvalid
	}
	finding.IncludeNote = selection.IncludeNote
	if !finding.IncludeNote {
		finding.Review.EvidenceNote = ""
	}
	var available []report.DeliveryEvidence
	if err := json.Unmarshal(evidence, &available); err != nil {
		return finding, err
	}
	selected := make(map[string]bool, len(selection.Evidence))
	for _, rawID := range selection.Evidence {
		if _, ok := deliveryNumericID(rawID); !ok || selected[rawID] {
			return finding, errDeliveryInvalid
		}
		selected[rawID] = true
	}
	for id, caption := range selection.EvidenceCaptions {
		if !selected[id] || !deliveryPublicText(&caption, 500, false) {
			return finding, errDeliveryInvalid
		}
		selection.EvidenceCaptions[id] = caption
	}
	for _, entry := range available {
		if selected[entry.ID] {
			entry.Caption = selection.EvidenceCaptions[entry.ID]
			finding.Evidence = append(finding.Evidence, entry)
		}
	}
	if len(finding.Evidence) != len(selected) {
		return finding, errDeliveryConflict
	}
	return finding, json.Unmarshal(defense, &finding.Defense)
}

// entry is a finding from the immutable report snapshot. This comparison also
// rejects a draft whose source is no longer eligible for customer delivery.
const deliveryFindingChangedSQL = `NOT EXISTS (SELECT 1` + deliveryFindingScope + `
AND f.id::text=entry->>'id' AND ` + deliveryReviewRevision + `=entry->>'review_revision'
AND f.evidence_version::text=entry->>'evidence_version'
AND ` + deliveryStatus + `=entry->>'status' AND ` + deliverySeverity + `=entry->>'severity'
AND (NOT (entry ? 'attribution_revision') OR ` + deliveryAttributionRevision + `=entry->>'attribution_revision')
AND ` + db.DeliveryDefenseObservationsSQL + `=COALESCE(entry->'defense','[]'::jsonb))`

func deliveryReadReports(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	const successor = `(SELECT newer.id::text FROM delivery_reports newer WHERE newer.project_id=r.project_id AND newer.replaces_id=r.id AND newer.published_at IS NOT NULL)`
	if id == "" {
		var offset int64
		if raw := r.URL.Query().Get("page"); raw != "" {
			page, ok := deliveryNumericID(raw)
			if !ok || page > 100000 {
				deliveryBadInput(w, "invalid report page")
				return
			}
			offset = (page - 1) * 50
		}
		deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('id',r.id::text,'title',r.snapshot->>'title',
'created_at',r.created_at,'published_at',r.published_at,
'created_by',CASE WHEN $2 THEN NULL ELSE r.created_by END,
'published_by',CASE WHEN $2 THEN NULL ELSE r.published_by END,
'withdrawn_at',r.withdrawn_at,
'replaced_by',CASE WHEN $2 THEN NULL ELSE `+successor+` END,
'stale',CASE WHEN $2 OR r.withdrawn_at IS NOT NULL THEN false ELSE EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.snapshot->'findings') entry
    WHERE (r.published_at IS NULL AND NOT (entry ? 'attribution_revision'))
    OR `+deliveryFindingChangedSQL+`) END)
FROM delivery_reports r WHERE r.project_id=$1
AND (NOT $2 OR (r.published_at IS NOT NULL AND r.withdrawn_at IS NULL))
ORDER BY r.created_at DESC,r.id LIMIT 50 OFFSET $3`, a.Project, a.Role == "customer", offset)
		return
	}
	if !deliveryUUID(id) {
		deliveryBadInput(w, "invalid report ID")
		return
	}
	var result json.RawMessage
	err := pg.QueryRowContext(r.Context(), `SELECT jsonb_build_object(
'snapshot',CASE WHEN $3 THEN snapshot ELSE jsonb_set(snapshot,'{findings}',COALESCE((
    SELECT jsonb_agg(finding-'attribution_revision'-'review_revision'-'evidence_version'-'include_note' ORDER BY ordinal)
    FROM jsonb_array_elements(snapshot->'findings') WITH ORDINALITY AS delivery_items(finding,ordinal)),'[]'::jsonb)) END,
'published_at',published_at,'withdrawn_at',withdrawn_at,
'withdrawal_reason',CASE WHEN $3 THEN withdrawal_reason END,
'revision',CASE WHEN $3 THEN revision END,'replaces_id',CASE WHEN $3 THEN replaces_id::text END,
'replaced_by',CASE WHEN $3 THEN `+successor+` END)
FROM delivery_reports r WHERE project_id=$1 AND id=$2 AND ($3 OR (published_at IS NOT NULL AND withdrawn_at IS NULL))`, a.Project, id, a.Role != "customer").
		Scan(&result)
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeJSON(w, 200, result)
}

func deliveryPublish(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	if !deliveryUUID(id) {
		deliveryBadInput(w, "invalid report ID")
		return
	}
	var approval struct {
		Reviewed bool `json:"reviewed"`
		Revision int64 `json:"revision"`
	}
	if !deliveryDecode(w, r, &approval) || !approval.Reviewed || approval.Revision < 0 {
		deliveryBadInput(w, "publication requires preview approval")
		return
	}
	ctx := r.Context()
	err := deliveryTx(ctx, pg, a, "report.published", id, func(tx *sql.Tx) error {
		var body []byte
		var revision int64
		var replaces sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT snapshot,revision,replaces_id::text
FROM delivery_reports WHERE project_id=$1 AND id=$2 AND published_at IS NULL FOR UPDATE`, a.Project, id).Scan(&body, &revision, &replaces)
		if err != nil {
			return err
		}
		if approval.Revision != revision && (approval.Revision != 0 || revision != 1) {
			return errDeliveryConflict
		}
		var snapshot report.DeliverySnapshot
		if err := json.Unmarshal(body, &snapshot); err != nil {
			return err
		}
		ids := make([]string, 0, len(snapshot.Findings))
		for _, finding := range snapshot.Findings {
			ids = append(ids, finding.ID)
		}
		sort.Strings(ids)
		for _, findingID := range ids {
			var locked string
			err := tx.QueryRowContext(ctx, `SELECT f.id::text`+deliveryTaskFindingScope+` AND f.id=$2 FOR SHARE OF f`,
				a.Project, findingID).Scan(&locked)
			if errors.Is(err, sql.ErrNoRows) {
				return errDeliveryConflict
			}
			if err != nil {
				return err
			}
		}
		var changed bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM jsonb_array_elements($2::jsonb->'findings') entry
WHERE NOT (entry ? 'attribution_revision') OR `+deliveryFindingChangedSQL+`)`, a.Project, string(body)).Scan(&changed)
		if err != nil {
			return err
		}
		if changed {
			return errDeliveryConflict
		}
		published := time.Now().UTC()
		file, err := report.DeliveryDOCX(snapshot, published)
		if err != nil {
			return err
		}
		if replaces.Valid {
			result, err := tx.ExecContext(ctx, `UPDATE delivery_reports original
SET withdrawn_at=COALESCE(original.withdrawn_at,$3),withdrawn_by=COALESCE(original.withdrawn_by,$4)
WHERE original.project_id=$1 AND original.id=$2 AND original.published_at IS NOT NULL
AND NOT EXISTS (SELECT 1 FROM delivery_reports newer WHERE newer.replaces_id=original.id AND newer.published_at IS NOT NULL)`,
				a.Project, replaces.String, published, a.label())
			if err := deliveryChanged(result, err); err != nil {
				return err
			}
			if err := deliveryAudit(ctx, tx, a, "report.superseded", replaces.String); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE delivery_reports SET docx=$3,published_at=$4,published_by=$5 WHERE project_id=$1 AND id=$2`,
			a.Project, id, file, published, a.label())
		return err
	})
	deliveryResult(w, err)
}

func deliveryDownload(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	if !deliveryUUID(id) {
		deliveryBadInput(w, "invalid report ID")
		return
	}
	ctx := r.Context()
	var file []byte
	err := deliveryTx(ctx, pg, a, "report.downloaded", id, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT docx FROM delivery_reports
WHERE project_id=$1 AND id=$2 AND published_at IS NOT NULL AND ($3 OR withdrawn_at IS NULL)`,
			a.Project, id, a.Role != "customer").Scan(&file)
	})
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeDeliveryDOCX(w, "artex-report-"+id, file)
}

func deliveryPreview(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	if !deliveryUUID(id) {
		deliveryBadInput(w, "invalid report ID")
		return
	}
	var revision int64
	if value := r.URL.Query().Get("revision"); value != "" {
		var valid bool
		revision, valid = deliveryNumericID(value)
		if !valid {
			deliveryBadInput(w, "invalid report revision")
			return
		}
	}
	var raw []byte
	if err := pg.QueryRowContext(r.Context(), `SELECT snapshot FROM delivery_reports
WHERE project_id=$1 AND id=$2 AND published_at IS NULL AND ($3::bigint=0 OR revision=$3)`, a.Project, id, revision).Scan(&raw); err != nil {
		deliveryError(w, err)
		return
	}
	var snapshot report.DeliverySnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		deliveryError(w, err)
		return
	}
	file, err := report.DeliveryDOCX(snapshot, time.Time{})
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeDeliveryDOCX(w, "artex-draft-"+id, file)
}

func deliveryWithdraw(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	var input struct {
		Reason string `json:"reason"`
	}
	if !deliveryUUID(id) || !deliveryDecode(w, r, &input) || !deliveryPublicText(&input.Reason, 500, true) {
		deliveryBadInput(w, "a withdrawal reason is required")
		return
	}
	ctx := r.Context()
	err := deliveryTx(ctx, pg, a, "report.withdrawn", id, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE delivery_reports SET withdrawn_at=now(),withdrawn_by=$3,withdrawal_reason=$4
WHERE project_id=$1 AND id=$2 AND published_at IS NOT NULL AND withdrawn_at IS NULL`, a.Project, id, a.label(), input.Reason)
		return deliveryChanged(result, err)
	})
	deliveryResult(w, err)
}

func writeDeliveryDOCX(w http.ResponseWriter, name string, file []byte) {
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.docx"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file)
}
