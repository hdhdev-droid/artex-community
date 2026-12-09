package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestDeliveryExtractDocument(t *testing.T) {
	var document bytes.Buffer
	writer := zip.NewWriter(&document)
	part, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprint(part, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>점검 범위 &amp; 결과</w:t><w:tab/><w:t>Artex</w:t></w:r></w:p><w:p><w:r><w:t>Second paragraph</w:t></w:r></w:p></w:body></w:document>`)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, format string
		raw          []byte
		status       int
	}{
		{"DOCX with Unicode", "docx", document.Bytes(), http.StatusOK},
		{"invalid DOCX", "docx", []byte("not a ZIP"), http.StatusUnprocessableEntity},
		{"invalid PDF", "pdf", []byte("not a PDF"), http.StatusUnprocessableEntity},
		{"unsupported format", "doc", document.Bytes(), http.StatusUnsupportedMediaType},
		{"oversized request", "docx", make([]byte, deliveryUploadLimit+1), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/documents/extract?format="+tc.format, bytes.NewReader(tc.raw))
			deliveryExtractDocument(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.status == http.StatusOK {
				var result struct{ Content string }
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil ||
					result.Content != "점검 범위 & 결과\tArtex\nSecond paragraph" {
					t.Fatalf("unexpected text: %q, %v", result.Content, err)
				}
			}
		})
	}
}

func TestDeliveryExtractPDF(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext unavailable")
	}
	stream := "BT /F1 12 Tf 36 100 Td (Project scope) Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for i, object := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/documents/extract?format=pdf", &pdf)
	deliveryExtractDocument(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Project scope") {
		t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
	}
}
