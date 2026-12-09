package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

// A project is bound to a single company's task. Findings explicitly attributed
// to another company, or to assets whose attribution is unknown, are excluded.
const deliveryFindingScope = ` FROM delivery_projects p
JOIN findings f ON f.task_id=p.task_id
WHERE p.id=$1 AND EXISTS (
    SELECT 1 FROM task_scope ts WHERE ts.task_id=p.task_id AND ts.kind='company' AND ts.company_id=p.company_id
) AND NOT EXISTS (
    SELECT 1 FROM task_scope ts WHERE ts.task_id=p.task_id AND ts.kind='company' AND ts.company_id<>p.company_id
) AND jsonb_typeof(f.asset_ids)='array' AND NOT EXISTS (
    SELECT 1 FROM jsonb_array_elements_text(
        CASE WHEN jsonb_typeof(f.asset_ids)='array' THEN f.asset_ids ELSE '[]'::jsonb END
    ) AS linked(asset_id)
    LEFT JOIN assets asset ON asset.id::text=linked.asset_id
    WHERE asset.company_id IS DISTINCT FROM p.company_id
)`

const deliveryReviewJSON = `COALESCE((SELECT details FROM delivery_triage dr WHERE dr.project_id=p.id AND dr.finding_id=f.id), '{}'::jsonb)`
const deliveryReviewRevision = `COALESCE((SELECT revision::text FROM delivery_triage dr WHERE dr.project_id=p.id AND dr.finding_id=f.id), '')`
const deliveryStatus = `CASE WHEN f.status IN ('pending','in_progress','confirmed','resolved','fixed',
    'false_positive','ignored','duplicate','risk_accepted') THEN f.status ELSE 'pending' END`
const deliverySeverity = `CASE WHEN f.severity IN ('critical','high','medium','low') THEN f.severity ELSE 'info' END`
const deliveryEvidenceJSON = `COALESCE((SELECT jsonb_agg(jsonb_build_object('id',b.id::text,'role',b.role,
    'http_status',CASE WHEN snap.status BETWEEN 100 AND 599 THEN snap.status ELSE 0 END) ORDER BY b.position,b.id)
    FROM finding_traffic_bindings b JOIN traffic_evidence_snapshots snap ON snap.id=b.snapshot_id
    WHERE b.finding_id=f.id AND b.role IN ('baseline','proof','verification','supporting')), '[]'::jsonb)`

func deliveryReadFindings(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, item string) {
	if item != "" {
		id, ok := deliveryNumericID(item)
		if !ok {
			deliveryBadInput(w, "invalid finding ID")
			return
		}
		var body json.RawMessage
		err := pg.QueryRowContext(r.Context(), `SELECT jsonb_build_object('review',`+deliveryReviewJSON+
			`,'evidence',`+deliveryEvidenceJSON+`)`+deliveryFindingScope+` AND f.id=$2`, a.Project, id).Scan(&body)
		if err != nil {
			deliveryError(w, err)
			return
		}
		writeJSON(w, 200, body)
		return
	}
	status := r.URL.Query().Get("status")
	if status == "" {
		status = db.FindingConfirmed
	}
	if status != "all" && !db.ValidFindingStatus(status) {
		deliveryBadInput(w, "invalid finding status")
		return
	}
	query := r.URL.Query().Get("q")
	if !deliveryText(&query, 160, false) {
		deliveryBadInput(w, "invalid finding search")
		return
	}
	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		var ok bool
		before, ok = deliveryNumericID(raw)
		if !ok {
			deliveryBadInput(w, "invalid finding page")
			return
		}
	}
	deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('id',f.id::text,'name',COALESCE(NULLIF(f.name,''),f.vulnclass),
 'status',`+deliveryStatus+`,'severity',`+deliverySeverity+`,'reviewed',`+deliveryReviewJSON+` ? 'title')`+deliveryFindingScope+`
AND ($2='all' OR `+deliveryStatus+`=$2) AND ($3='' OR strpos(lower(f.name||' '||f.vulnclass||' '||f.id::text),lower($3))>0)
AND ($4::bigint=0 OR f.id<$4) ORDER BY f.id DESC LIMIT 50`, a.Project, status, query, before)
}

func deliverySaveTriage(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, item string) {
	id, ok := deliveryNumericID(item)
	var review report.DeliveryReview
	if !ok || !deliveryDecode(w, r, &review) ||
		!deliveryPublicText(&review.Title, 160, true) || !deliveryPublicText(&review.Impact, 2000, true) ||
		!deliveryPublicText(&review.Remediation, 2000, true) || !deliveryPublicText(&review.Rationale, 2000, true) ||
		!deliveryPublicText(&review.EvidenceNote, 1600, false) {
		deliveryBadInput(w, "title, impact, remediation and rationale are required")
		return
	}
	review.Vector = strings.TrimSpace(review.Vector)
	score, err := report.DeliveryCVSS(review.Vector)
	if err != nil {
		deliveryBadInput(w, err.Error())
		return
	}
	review.Score = score
	payload, err := json.Marshal(review)
	if err != nil {
		deliveryError(w, err)
		return
	}
	ctx := r.Context()
	err = deliveryTx(ctx, pg, a, "finding.reviewed", item, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `INSERT INTO delivery_triage(project_id,finding_id,details)
SELECT p.id,f.id,$3::jsonb`+deliveryFindingScope+` AND f.id=$2
ON CONFLICT(project_id,finding_id) DO UPDATE SET details=EXCLUDED.details,
    revision=delivery_triage.revision + (delivery_triage.details IS DISTINCT FROM EXCLUDED.details)::int`, a.Project, id, string(payload))
		return deliveryChanged(result, err)
	})
	deliveryResult(w, err)
}
