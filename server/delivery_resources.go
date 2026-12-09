package server

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
	"github.com/google/uuid"
)

func deliveryDocuments(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, item string) {
	ctx := r.Context()
	switch {
	case r.Method == http.MethodPost && item == "extract":
		deliveryExtractDocument(w, r)
	case r.Method == "GET" && item == "":
		query := r.URL.Query().Get("q")
		if !deliveryText(&query, 160, false) {
			deliveryBadInput(w, "invalid document search")
			return
		}
		deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('id',id::text,'name',name,'version',version,'date',created_at)
FROM delivery_documents WHERE project_id=$1 AND ($2='' OR strpos(lower(name),lower($2))>0 OR strpos(lower(content),lower($2))>0)
ORDER BY created_at DESC,id,version DESC LIMIT 100`, a.Project, query)
	case r.Method == "GET" && deliveryUUID(item):
		version, ok := deliveryNumericID(r.URL.Query().Get("version"))
		if !ok || version > 2147483647 {
			deliveryBadInput(w, "invalid document version")
			return
		}
		var document json.RawMessage
		err := pg.QueryRowContext(ctx, `SELECT jsonb_build_object('name',name,'version',version,'content',content)
FROM delivery_documents WHERE project_id=$1 AND id=$2 AND version=$3`, a.Project, item, version).Scan(&document)
		if err != nil {
			deliveryError(w, err)
			return
		}
		writeJSON(w, 200, document)
	case r.Method == "POST" && (item == "" || deliveryUUID(item)):
		var input struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		}
		if !deliveryDecode(w, r, &input) || !deliveryPublicText(&input.Name, 160, true) ||
			!deliveryText(&input.Content, 50000, true) {
			deliveryBadInput(w, "document name and text are required")
			return
		}
		id := item
		if id == "" {
			id = uuid.NewString()
		}
		err := deliveryTx(ctx, pg, a, "document.saved", id, func(tx *sql.Tx) error {
			result, err := tx.ExecContext(ctx, `INSERT INTO delivery_documents(project_id,id,version,name,content)
SELECT $1::uuid,$2::uuid,COALESCE(MAX(version),0)+1,$3,$4 FROM delivery_documents WHERE project_id=$1 AND id=$2
HAVING NOT $5::boolean OR COUNT(*)>0`, a.Project, id, input.Name, input.Content, item != "")
			return deliveryChanged(result, err)
		})
		deliveryResult(w, err)
	default:
		writeErr(w, 404, "delivery resource unavailable")
	}
}

func deliveryTemplates(w http.ResponseWriter, r *http.Request, pg *db.DB, a deliveryActor, item string) {
	if item != "" {
		writeErr(w, 404, "delivery resource unavailable")
		return
	}
	switch r.Method {
	case "GET":
		deliveryJSONRows(w, r, pg, `SELECT jsonb_build_object('name',name,'version',version,'issuer',issuer,'author',author,'has_logo',logo IS NOT NULL)
FROM delivery_templates WHERE project_id=$1 ORDER BY name,version DESC LIMIT 100`, a.Project)
	case "POST":
		var input struct {
			Name        string  `json:"name"`
			Issuer      string  `json:"issuer"`
			Author      string  `json:"author"`
			Logo        *string `json:"logo"`
			BaseVersion int     `json:"base_version"`
		}
		if !deliveryDecode(w, r, &input) || !deliveryPublicText(&input.Name, 100, true) ||
			!deliveryPublicText(&input.Issuer, 160, true) || !deliveryPublicText(&input.Author, 100, false) ||
			input.BaseVersion < 0 || input.BaseVersion > 2147483647 {
			deliveryBadInput(w, "template name and issuer are required")
			return
		}
		logoJSON := "null"
		if input.Logo != nil {
			logo, err := report.NormalizeDeliveryLogo(*input.Logo)
			if err != nil {
				deliveryBadInput(w, "invalid report logo")
				return
			}
			encoded, err := json.Marshal(logo)
			if err != nil {
				deliveryError(w, err)
				return
			}
			logoJSON = string(encoded)
		}
		ctx := r.Context()
		err := deliveryTx(ctx, pg, a, "template.saved", input.Name, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO delivery_templates(project_id,name,version,issuer,author,logo)
SELECT $1::uuid,$2,COALESCE(MAX(version),0)+1,$3,$4,
    CASE WHEN $5::boolean THEN NULLIF($6::jsonb,'null'::jsonb) ELSE
        (SELECT logo FROM delivery_templates WHERE project_id=$1 AND name=$2 AND ($7::int=0 OR version=$7) ORDER BY version DESC LIMIT 1)
    END
FROM delivery_templates WHERE project_id=$1 AND name=$2`,
				a.Project, input.Name, input.Issuer, input.Author, input.Logo != nil, logoJSON, input.BaseVersion)
			return err
		})
		deliveryResult(w, err)
	default:
		writeErr(w, 404, "delivery resource unavailable")
	}
}
