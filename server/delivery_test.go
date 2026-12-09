package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestDeliveryPublicationAndProjectIsolation(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("isolated PostgreSQL unavailable: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	s := &Server{m: m}
	admin, shared := http.NewServeMux(), http.NewServeMux()
	s.registerDelivery(admin, shared)
	call := func(handler http.Handler, method, path, body, token string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	field := func(body, name string) string {
		t.Helper()
		var payload map[string]string
		if err := json.Unmarshal([]byte(body), &payload); err != nil || payload[name] == "" {
			t.Fatalf("missing response field %q: %v", name, err)
		}
		return payload[name]
	}
	createProject := func(suffix string) (string, string, string) {
		t.Helper()
		name := fmt.Sprintf("delivery fixture %d %s", time.Now().UnixNano(), suffix)
		company, _, err := m.pg.Companies().UpsertCompany(name, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.pg.Companies().DeleteCompany(company) })
		task, err := m.CreateTask(name, "fixture", nil, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		taskID := mustTaskID(t, task.ID)
		t.Cleanup(func() { _ = m.pg.DeleteTask(taskID) })
		if _, err := m.pg.Exec(`INSERT INTO task_scope(task_id,kind,company_id,source) VALUES($1,'company',$2,'manual')`, taskID, company); err != nil {
			t.Fatal(err)
		}
		id := field(call(admin, "POST", "/api/delivery/projects",
			fmt.Sprintf(`{"name":%q,"company_id":"%d","task_id":"%d"}`, name, company, taskID), "", 201), "id")
		finding, err := m.pg.AddFinding(taskID, 0, name, name, db.SeverityHigh, "internal summary", "private raw evidence", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = m.pg.DeleteFinding(finding) })
		if _, err := m.pg.SetFindingStatus(finding, db.FindingConfirmed); err != nil {
			t.Fatal(err)
		}
		var asset int64
		if err := m.pg.QueryRow(`INSERT INTO assets(type,company_id,app_name) VALUES('app',$1,$2) RETURNING id`,
			company, name).Scan(&asset); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM assets WHERE id=$1`, asset) })
		return "/api/delivery/" + id, strconv.FormatInt(finding, 10), strconv.FormatInt(asset, 10)
	}

	project, finding, asset := createProject("A")
	other, foreignFinding, foreignAsset := createProject("B")
	customer := field(call(admin, "POST", project+"/members", `{"name":"Customer","role":"customer"}`, "", 201), "token")
	analyst := field(call(admin, "POST", project+"/members", `{"name":"Analyst","role":"analyst"}`, "", 201), "token")
	foreign := field(call(admin, "POST", other+"/members", `{"name":"Foreign","role":"customer"}`, "", 201), "token")
	const portal = "/api/report-access"
	call(shared, "GET", portal+"/identity", "", "", 401)
	call(shared, "GET", portal+"/identity", "", customer, 200)
	call(shared, "GET", portal+"/findings", "", customer, 404)
	call(shared, "POST", portal+"/documents/extract?format=pdf", "invalid PDF", customer, 404)
	call(shared, "POST", portal+"/documents/extract?format=pdf", "invalid PDF", analyst, 422)
	call(shared, "GET", portal+"/findings/"+foreignFinding, "", analyst, 404)
	call(s.requireAuth(admin), "GET", project+"/reports", "", customer, 401)
	call(shared, "GET", portal+"/findings/"+finding, "", analyst, 404)
	attribution := fmt.Sprintf(`{"asset_id":%q}`, asset)
	call(shared, "PUT", portal+"/attributions/"+finding, attribution, analyst, 404)
	call(admin, "PUT", project+"/attributions/"+finding, fmt.Sprintf(`{"asset_id":%q}`, foreignAsset), "", 409)
	call(admin, "PUT", project+"/attributions/"+finding, attribution, "", 200)
	if got := call(shared, "GET", portal+"/findings", "", analyst, 200); !strings.Contains(got, `"id":"`+finding+`"`) ||
		strings.Contains(got, "private raw evidence") {
		t.Fatalf("unexpected project finding list: %s", got)
	}

	review := `{"title":"검토 결과","impact":"영향","remediation":"조치","rationale":"근거","evidence_note":"Cookie: private-token","vector":""}`
	call(shared, "PUT", portal+"/findings/"+finding, review, analyst, 200)
	call(shared, "POST", portal+"/documents", `{"name":"참고 문서","content":"private document body"}`, analyst, 200)
	var docs []struct{ ID string }
	if err := json.Unmarshal([]byte(call(shared, "GET", portal+"/documents?q=private", "", analyst, 200)), &docs); err != nil || len(docs) != 1 {
		t.Fatalf("document search: %d results, %v", len(docs), err)
	}
	call(shared, "POST", portal+"/templates", `{"name":"표지","issuer":"발행처","author":"담당자"}`, analyst, 200)
	draft := fmt.Sprintf(`{"title":"고객 보고서","summary":"요약","template":"표지","template_version":1,"findings":[{"id":%q,"include_note":true}],"citations":[{"id":%q,"version":1}]}`,
		finding, docs[0].ID)
	staleID := field(call(shared, "POST", portal+"/reports", draft, analyst, 201), "id")
	call(shared, "PUT", portal+"/findings/"+finding, strings.ReplaceAll(review, "검토 결과", "최신 검토 결과"), analyst, 200)
	call(admin, "POST", project+"/reports/"+staleID, `{"reviewed":true}`, "", 409)
	id := field(call(shared, "POST", portal+"/reports", draft, analyst, 201), "id")
	call(shared, "GET", portal+"/reports/"+id, "", customer, 404)
	call(shared, "GET", portal+"/preview/"+id, "", customer, 404)
	if preview := call(shared, "GET", portal+"/preview/"+id+"?revision=1", "", analyst, 200); !strings.HasPrefix(preview, "PK") {
		t.Fatal("draft preview is not a DOCX package")
	}
	call(shared, "POST", portal+"/reports/"+id, `{"reviewed":true}`, analyst, 404)
	call(admin, "POST", project+"/reports/"+id, `{"reviewed":false}`, "", 400)
	findingID, err := strconv.ParseInt(finding, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	defense, err := m.pg.SaveDefensePlan(ctx, findingID, db.DefensePlanInput{
		Hypothesis: "Verified logging", RuleFormat: "other", Remediation: "Review access permissions",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.AddDefenseValidation(ctx, findingID, db.DefenseValidationInput{
		PlanRevision: defense.Plan.Revision, ExpectedEvidenceVersion: &defense.EvidenceVersion,
		ExpectedSourceFingerprint: defense.SourceFingerprint, Detection: "detected", Prevention: "not_tested",
		Evidence: "Reviewed log entry", ObservedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	call(admin, "POST", project+"/reports/"+id, `{"reviewed":true,"revision":1}`, "", 409)
	edited := strings.TrimSuffix(draft, "}") + `,"revision":1}`
	call(shared, "PUT", portal+"/reports/"+id, edited, analyst, 200)
	call(shared, "PUT", portal+"/reports/"+id, edited, analyst, 409)
	call(shared, "GET", portal+"/preview/"+id+"?revision=1", "", analyst, 404)
	call(shared, "GET", portal+"/preview/"+id+"?revision=2", "", analyst, 200)
	call(admin, "POST", project+"/reports/"+id, `{"reviewed":true,"revision":1}`, "", 409)
	call(admin, "POST", project+"/reports/"+id, `{"reviewed":true,"revision":2}`, "", 200)
	got := call(shared, "GET", portal+"/reports/"+id, "", customer, 200)
	for _, private := range []string{"private-token", "private document body", "private raw evidence"} {
		if strings.Contains(got, private) {
			t.Fatalf("customer payload leaked %q", private)
		}
	}
	if !strings.Contains(got, `"detection":"detected"`) || strings.Contains(got, `"attribution_revision"`) {
		t.Fatalf("customer payload did not contain the current public observation: %s", got)
	}
	call(shared, "GET", portal+"/download/"+id, "", foreign, 404)
	if got := call(shared, "GET", portal+"/download/"+id, "", customer, 200); !strings.HasPrefix(got, "PK") {
		t.Fatal("download is not a DOCX package")
	}
	if got := call(admin, "GET", project+"/audit", "", "", 200); !strings.Contains(got, "report.downloaded") {
		t.Fatal("customer download was not audited")
	}
	replacement := strings.TrimSuffix(draft, "}") + fmt.Sprintf(`,"replaces_id":%q}`, id)
	newID := field(call(shared, "POST", portal+"/reports", replacement, analyst, 201), "id")
	call(admin, "POST", project+"/reports/"+newID, `{"reviewed":true,"revision":1}`, "", 200)
	call(shared, "GET", portal+"/reports/"+id, "", customer, 404)
	call(shared, "GET", portal+"/download/"+id, "", customer, 404)
	call(admin, "GET", project+"/download/"+id, "", "", 200)
	call(shared, "GET", portal+"/reports/"+newID, "", customer, 200)
	call(shared, "POST", portal+"/withdraw/"+newID, `{"reason":"Incorrect scope"}`, analyst, 404)
	call(admin, "POST", project+"/withdraw/"+newID, `{"reason":"Incorrect scope"}`, "", 200)
	call(shared, "GET", portal+"/reports/"+newID, "", customer, 404)
	call(shared, "GET", portal+"/download/"+newID, "", customer, 404)
	var members []struct{ ID, Name string }
	if err := json.Unmarshal([]byte(call(admin, "GET", project+"/members", "", "", 200)), &members); err != nil {
		t.Fatal(err)
	}
	for _, member := range members {
		if member.Name == "Customer" {
			if _, err := m.pg.Exec(`UPDATE delivery_members SET expires_at=now()-interval '1 day' WHERE id=$1`, member.ID); err != nil {
				t.Fatal(err)
			}
			call(shared, "GET", portal+"/identity", "", customer, 401)
			reissued := call(admin, "POST", project+"/members/"+member.ID, `{"ttl_days":7}`, "", 200)
			_ = field(reissued, "expires_at")
			newKey := field(reissued, "token")
			call(shared, "GET", portal+"/identity", "", customer, 401)
			call(shared, "GET", portal+"/identity", "", newKey, 200)
			call(admin, "DELETE", project+"/members/"+member.ID, "", "", 200)
			call(shared, "GET", portal+"/identity", "", newKey, 401)
		}
	}
	call(shared, "GET", portal+"/identity", "", customer, 401)
}
