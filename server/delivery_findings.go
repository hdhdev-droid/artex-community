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
const deliveryTaskFindingScope = ` FROM delivery_projects p
JOIN findings f ON f.task_id=p.task_id
WHERE p.id=$1 AND EXISTS (
    SELECT 1 FROM task_scope ts WHERE ts.task_id=p.task_id AND ts.kind='company' AND ts.company_id=p.company_id
) AND NOT EXISTS (
    SELECT 1 FROM task_scope ts WHERE ts.task_id=p.task_id AND ts.kind='company' AND ts.company_id<>p.company_id
)`

const deliveryAttributedAsset = `(SELECT a.asset_id FROM delivery_attributions a
    JOIN assets asset ON asset.id=a.asset_id AND asset.company_id=p.company_id
    WHERE a.project_id=p.id AND a.finding_id=f.id)`
const deliveryAttributionRevision = `md5(jsonb_build_array(f.asset_ids, CASE WHEN f.asset_ids='[]'::jsonb THEN ` + deliveryAttributedAsset + ` END)::text)`
const deliveryFindingScope = deliveryTaskFindingScope + ` AND jsonb_typeof(f.asset_ids)='array'
AND ((f.asset_ids='[]'::jsonb AND ` + deliveryAttributedAsset + ` IS NOT NULL) OR
 (f.asset_ids<>'[]'::jsonb AND NOT EXISTS (
    SELECT 1 FROM jsonb_array_elements_text(
        CASE WHEN jsonb_typeof(f.asset_ids)='array' THEN f.asset_ids ELSE '[]'::jsonb END
    ) AS linked(asset_id)
    LEFT JOIN assets asset ON asset.id::text=linked.asset_id
    WHERE asset.company_id IS DISTINCT FROM p.company_id
)))`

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
		var review, evidence json.RawMessage
		var title, remediation string
		err := pg.QueryRowContext(r.Context(), `SELECT `+deliveryReviewJSON+`,`+deliveryEvidenceJSON+
			`,CASE WHEN f.status='confirmed' THEN left(COALESCE(NULLIF(f.name,''),f.vulnclass),160) ELSE '' END,
			CASE WHEN f.status='confirmed' THEN COALESCE((SELECT left(plan.remediation,2000)
			 FROM finding_defense_plans plan WHERE plan.finding_id=f.id),'') ELSE '' END`+
			deliveryFindingScope+` AND f.id=$2`, a.Project, id).Scan(&review, &evidence, &title, &remediation)
		if err != nil {
			deliveryError(w, err)
			return
		}
		if !deliveryPublicText(&title, 160, false) {
			title = ""
		}
		if !deliveryPublicText(&remediation, 2000, false) {
			remediation = ""
		}
		writeJSON(w, 200, map[string]any{"review": review, "evidence": evidence,
			"suggested_title": title, "suggested_remediation": remediation})
		return
	}
	status := r.URL.Query().Get("status")
	if status == "" {
		status = db.FindingConfirmed
	}
	unattributed := status == "unattributed" && a.Role == "admin"
	if !unattributed && status != "all" && !db.ValidFindingStatus(status) {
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
	scope := deliveryFindingScope
	if unattributed {
		scope = deliveryTaskFindingScope + ` AND f.asset_ids='[]'::jsonb AND ` + deliveryAttributedAsset + ` IS NULL`
		status = "all"
	}
	deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('id',f.id::text,'name',COALESCE(NULLIF(f.name,''),f.vulnclass),
 'status',`+deliveryStatus+`,'severity',`+deliverySeverity+`,'reviewed',`+deliveryReviewJSON+` ? 'title')`+scope+`
AND ($2='all' OR `+deliveryStatus+`=$2) AND ($3='' OR strpos(lower(f.name||' '||f.vulnclass||' '||f.id::text),lower($3))>0)
AND ($4::bigint=0 OR f.id<$4) ORDER BY f.id DESC LIMIT 50`, a.Project, status, query, before)
}

func deliveryAttribution(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, item string) {
	if r.Method == http.MethodGet && item == "" {
		search := r.URL.Query().Get("q")
		if !deliveryText(&search, 160, false) {
			deliveryBadInput(w, "invalid asset search")
			return
		}
		const label = `COALESCE(NULLIF(asset.url,''),NULLIF(asset.domain,''),NULLIF(asset.ip,''),NULLIF(asset.app_name,''),asset.id::text)`
		deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('id',asset.id::text,'label',`+label+`)
FROM delivery_projects p JOIN assets asset ON asset.company_id=p.company_id
WHERE p.id=$1 AND ($2='' OR strpos(lower(`+label+`),lower($2))>0 OR asset.id::text=$2)
ORDER BY asset.id LIMIT 50`, a.Project, search)
		return
	}
	if r.Method == http.MethodPut && item != "" {
		id, ok := deliveryNumericID(item)
		var input struct {
			Asset string `json:"asset_id"`
		}
		if !ok || !deliveryDecode(w, r, &input) {
			deliveryBadInput(w, "invalid finding or asset")
			return
		}
		assetID, ok := deliveryNumericID(input.Asset)
		if !ok {
			deliveryBadInput(w, "invalid asset")
			return
		}
		ctx := r.Context()
		err := deliveryTx(ctx, pg, a, "finding.attributed", item, func(tx *sql.Tx) error {
			result, err := tx.ExecContext(ctx, `INSERT INTO delivery_attributions(project_id,finding_id,asset_id)
SELECT p.id,f.id,$3`+deliveryTaskFindingScope+` AND f.id=$2 AND f.asset_ids='[]'::jsonb
AND EXISTS(SELECT 1 FROM assets WHERE id=$3 AND company_id=p.company_id)
ON CONFLICT(project_id,finding_id) DO UPDATE SET asset_id=EXCLUDED.asset_id`, a.Project, id, assetID)
			return deliveryChanged(result, err)
		})
		deliveryResult(w, err)
		return
	}
	writeErr(w, 404, "delivery resource unavailable")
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
