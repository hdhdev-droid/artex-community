package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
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
	Findings        []deliveryFindingSelection `json:"findings"`
	Citations       []struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	} `json:"citations"`
}

func deliveryDraft(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor) {
	var input deliveryDraftInput
	if !deliveryDecode(w, r, &input) || !deliveryPublicText(&input.Title, 160, true) ||
		!deliveryPublicText(&input.Summary, 6000, true) || len(input.Findings) == 0 ||
		len(input.Findings) > 50 || len(input.Citations) > 30 ||
		(input.Template == "") != (input.TemplateVersion == 0) || input.TemplateVersion < 0 || input.TemplateVersion > 2147483647 {
		deliveryBadInput(w, "title, summary and 1–50 findings are required")
		return
	}
	if input.Language != "" && input.Language != "ko" && input.Language != "en" {
		deliveryBadInput(w, "unsupported report language")
		return
	}
	id := uuid.NewString()
	ctx := r.Context()
	err := deliveryTx(ctx, pg, a, "report.drafted", id, func(tx *sql.Tx) error {
		snapshot, err := buildDeliverySnapshot(ctx, tx, a.Project, input)
		if err != nil {
			return err
		}
		body, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO delivery_reports(id,project_id,snapshot,created_by) VALUES($1,$2,$3::jsonb,$4)`,
			id, a.Project, string(body), a.label())
		return err
	})
	if err != nil {
		deliveryError(w, err)
		return
	}
	writeJSON(w, 201, map[string]string{"id": id})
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
	var details, evidence []byte
	err := tx.QueryRowContext(ctx, `SELECT `+deliveryStatus+`,`+deliverySeverity+`,f.evidence_version::text,`+deliveryReviewRevision+`,`+deliveryReviewJSON+`,`+deliveryEvidenceJSON+
		deliveryFindingScope+` AND f.id=$2 FOR SHARE OF f`, project, id).
		Scan(&finding.Status, &finding.Severity, &finding.EvidenceVersion, &finding.ReviewRevision, &details, &evidence)
	if err != nil {
		return finding, err
	}
	if err := json.Unmarshal(details, &finding.Review); err != nil {
		return finding, err
	}
	if finding.Review.Title == "" {
		return finding, errDeliveryInvalid
	}
	if !selection.IncludeNote {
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
	rows, err := tx.QueryContext(ctx, `
SELECT id::text,source,detection,prevention,to_char(observed AT TIME ZONE 'Asia/Seoul','YYYY-MM-DD HH24:MI')||' KST'
FROM (
    (SELECT id,'manual' source,detection,prevention,observed_at observed
     FROM finding_defense_validations WHERE finding_id=$1 ORDER BY observed_at DESC,id DESC LIMIT 2)
    UNION ALL
    (SELECT id,'assessed' source,detection,prevention,created_at observed
     FROM finding_defense_assessments WHERE finding_id=$1 ORDER BY created_at DESC,id DESC LIMIT 2)
) related ORDER BY observed,source`, id)
	if err != nil {
		return finding, err
	}
	defer rows.Close()
	for rows.Next() {
		var observation report.DeliveryDefense
		if err := rows.Scan(&observation.ID, &observation.Source, &observation.Detection, &observation.Prevention, &observation.Date); err != nil {
			return finding, err
		}
		finding.Defense = append(finding.Defense, observation)
	}
	return finding, rows.Err()
}

func deliveryReadReports(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, id string) {
	// Compare release snapshots to current metadata for internal reviewers only.
	const changed = `NOT EXISTS (SELECT 1` + deliveryFindingScope + `
AND f.id::text=entry->>'id' AND ` + deliveryReviewRevision + `=entry->>'review_revision'
AND f.evidence_version::text=entry->>'evidence_version'
AND `+deliveryStatus+`=entry->>'status' AND `+deliverySeverity+`=entry->>'severity')`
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
'stale',CASE WHEN $2 THEN false ELSE EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.snapshot->'findings') entry WHERE `+changed+`) END)
FROM delivery_reports r WHERE r.project_id=$1
AND (NOT $2 OR r.published_at IS NOT NULL) ORDER BY r.created_at DESC,r.id LIMIT 50 OFFSET $3`, a.Project, a.Role == "customer", offset)
		return
	}
	if !deliveryUUID(id) {
		deliveryBadInput(w, "invalid report ID")
		return
	}
	var result json.RawMessage
	err := pg.QueryRowContext(r.Context(), `SELECT jsonb_build_object('snapshot',snapshot,'published_at',published_at)
FROM delivery_reports WHERE project_id=$1 AND id=$2 AND ($3 OR published_at IS NOT NULL)`, a.Project, id, a.Role != "customer").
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
	}
	if !deliveryDecode(w, r, &approval) || !approval.Reviewed {
		deliveryBadInput(w, "publication requires preview approval")
		return
	}
	ctx := r.Context()
	err := deliveryTx(ctx, pg, a, "report.published", id, func(tx *sql.Tx) error {
		var body []byte
		err := tx.QueryRowContext(ctx, `SELECT snapshot FROM delivery_reports WHERE project_id=$1 AND id=$2 AND published_at IS NULL FOR UPDATE`,
			a.Project, id).Scan(&body)
		if err != nil {
			return err
		}
		var snapshot report.DeliverySnapshot
		if err := json.Unmarshal(body, &snapshot); err != nil {
			return err
		}
		for _, finding := range snapshot.Findings {
			var evidence, status, severity, revision string
			err := tx.QueryRowContext(ctx, `SELECT f.evidence_version::text,`+deliveryStatus+`,`+deliverySeverity+`,`+deliveryReviewRevision+
				deliveryFindingScope+` AND f.id=$2 FOR SHARE OF f`, a.Project, finding.ID).Scan(&evidence, &status, &severity, &revision)
			if errors.Is(err, sql.ErrNoRows) {
				return errDeliveryConflict
			}
			if err != nil {
				return err
			}
			if evidence != finding.EvidenceVersion || status != finding.Status || severity != finding.Severity || revision != finding.ReviewRevision {
				return errDeliveryConflict
			}
		}
		published := time.Now().UTC()
		file, err := report.DeliveryDOCX(snapshot, published)
		if err != nil {
			return err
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
		return tx.QueryRowContext(ctx, `SELECT docx FROM delivery_reports WHERE project_id=$1 AND id=$2 AND published_at IS NOT NULL`,
			a.Project, id).Scan(&file)
	})
	if err != nil {
		deliveryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Disposition", `attachment; filename="artex-report-`+id+`.docx"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file)
}
