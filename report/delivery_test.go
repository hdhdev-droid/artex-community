package report

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"image"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"
)

func TestDeliveryCVSSAndMasking(t *testing.T) {
	for _, test := range []struct {
		vector string
		score  float64
	}{
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", 9.8},
		{"CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:C/C:L/I:L/A:N", 6.4},
		{"CVSS:3.1/AV:P/AC:H/PR:H/UI:R/S:U/C:N/I:N/A:N", 0},
	} {
		got, err := DeliveryCVSS(test.vector)
		if err != nil || got == nil || *got != test.score {
			t.Fatalf("DeliveryCVSS(%q) = %v, %v; want %.1f", test.vector, got, err, test.score)
		}
	}
	if _, err := DeliveryCVSS("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/I:H"); err == nil {
		t.Fatal("accepted a repeated CVSS metric")
	}
	const input = "내용 유지\nCookie: test-session\n{\"password\":\"test-password\"}\nreviewer@example.com\n010-1234-5678"
	masked := MaskDeliveryText(input)
	for _, secret := range []string{"test-session", "test-password", "reviewer@example.com", "010-1234-5678"} {
		if strings.Contains(masked, secret) {
			t.Errorf("publication masking left %q", secret)
		}
	}
	if !strings.Contains(masked, "내용 유지") {
		t.Fatal("publication masking removed the surrounding text")
	}
}


func TestDeliveryDOCXEnglishTemplate(t *testing.T) {
	got, err := DeliveryDOCX(DeliverySnapshot{
		Language: "en", Title: "Reviewed report",
		Findings: []DeliveryFinding{
			{Severity: "high", Status: "confirmed", Review: DeliveryReview{Title: "Access review", Remediation: "Reduce privileges"},
				Evidence: []DeliveryEvidence{{ID: "1", Role: "verification", Caption: "Reviewed observation"}}},
			{Severity: "high", Status: "fixed", Review: DeliveryReview{Title: "Audit review"}},
		},
	}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(got), int64(len(got)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"Table of contents", "Severity breakdown", "Recommended action", "Reduce privileges", "Confirmed", "Reviewed observation"} {
		if !strings.Contains(string(body), value) {
			t.Errorf("document does not contain %q", value)
		}
	}
}

func TestDeliveryDOCXContainsReviewedKoreanSnapshot(t *testing.T) {
	var logoBytes bytes.Buffer
	if err := png.Encode(&logoBytes, image.NewRGBA(image.Rect(0, 0, 16, 8))); err != nil {
		t.Fatal(err)
	}
	logo, err := NormalizeDeliveryLogo(base64.StdEncoding.EncodeToString(logoBytes.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := DeliverySnapshot{
		Title: "보안 보고서 <연구>",
		Summary: "고객 요약",
		Logo:    logo,
		Findings: []DeliveryFinding{{
			Status: "confirmed", Severity: "low",
			Review: DeliveryReview{Title: "검토 완료", EvidenceNote: "[가림]"},
			Evidence: []DeliveryEvidence{{ID: "1", Role: "verification"}},
			Defense: []DeliveryDefense{{Source: "manual", Detection: "detected", Prevention: "blocked", Date: "2026-12-01"}},
		}},
		Citations: []DeliveryCitation{{Name: "운영 지침", Version: 2}},
	}
	file, err := DeliveryDOCX(snapshot, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	var document string
	var foundLogo bool
	for _, part := range z.File {
		f, err := part.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if part.Name == "word/media/logo.png" {
			config, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil || config.Width != 16 || config.Height != 8 {
				t.Fatalf("invalid cover logo: %+v, %v", config, err)
			}
			foundLogo = true
			continue
		}
		decoder := xml.NewDecoder(bytes.NewReader(raw))
		for {
			_, err := decoder.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s is not XML: %v", part.Name, err)
			}
		}
		if part.Name == "word/document.xml" {
			document = string(raw)
		}
	}
	if !foundLogo {
		t.Fatal("document is missing the cover logo part")
	}
	if strings.Count(document, "<w:tbl>") != 2 || !strings.Contains(document, `w:anchor="section10"`) ||
		!strings.Contains(document, `w:name="section10"`) {
		t.Fatal("document is missing its summary table, finding table, or linked contents")
	}
	for _, text := range []string{"보안 보고서 &lt;연구&gt;", "검토 완료", "방어 관측", "[가림]", "운영 지침 · v2"} {
		if !strings.Contains(document, text) {
			t.Errorf("document does not contain %q", text)
		}
	}
}
