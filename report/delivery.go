package report

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // supported upload input before normalization to PNG
	"image/png"
	"math"
	"regexp"
	"strings"
	"time"
)

type DeliveryReview struct {
	Title          string   `json:"title"`
	Impact         string   `json:"impact"`
	Remediation    string   `json:"remediation"`
	Rationale      string   `json:"rationale"`
	Vector         string   `json:"vector"`
	Score          *float64 `json:"score,omitempty"`
	EvidenceNote   string   `json:"evidence_note"`
}

type DeliveryEvidence struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Caption    string `json:"caption,omitempty"`
}

type DeliveryDefense struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	Detection  string `json:"detection"`
	Prevention string `json:"prevention"`
	Date       string `json:"date"`
}

type DeliveryFinding struct {
	ID                  string             `json:"id"`
	Status              string             `json:"status"`
	Severity            string             `json:"severity"`
	EvidenceVersion     string             `json:"evidence_version"`
	ReviewRevision      string             `json:"review_revision"`
	AttributionRevision string             `json:"attribution_revision,omitempty"`
	IncludeNote         bool               `json:"include_note,omitempty"`
	Review              DeliveryReview     `json:"review"`
	Evidence            []DeliveryEvidence `json:"evidence"`
	Defense             []DeliveryDefense  `json:"defense"`
}

type DeliveryCitation struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}

type DeliveryLogo struct {
	PNG    []byte `json:"png"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type DeliverySnapshot struct {
	Language        string            `json:"language,omitempty"`
	Project         string             `json:"project"`
	Title           string             `json:"title"`
	Summary         string             `json:"summary"`
	Issuer          string             `json:"issuer"`
	Author          string             `json:"author"`
	Logo            *DeliveryLogo      `json:"logo,omitempty"`
	Template        string             `json:"template"`
	TemplateVersion int                `json:"template_version"`
	Findings        []DeliveryFinding  `json:"findings"`
	Citations       []DeliveryCitation `json:"citations"`
}

func NormalizeDeliveryLogo(encoded string) (*DeliveryLogo, error) {
	if encoded == "" {
		return nil, nil
	}
	const maxBytes = 100_000
	if len(encoded) > base64.StdEncoding.EncodedLen(maxBytes) {
		return nil, errors.New("report logo is too large")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) > maxBytes {
		return nil, errors.New("invalid report logo")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") ||
		config.Width < 1 || config.Width > 1024 || config.Height < 1 || config.Height > 512 {
		return nil, errors.New("invalid report logo dimensions or format")
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var normalized bytes.Buffer
	if err := png.Encode(&normalized, decoded); err != nil {
		return nil, err
	}
	if normalized.Len() > 300_000 {
		return nil, errors.New("normalized report logo is too large")
	}
	return &DeliveryLogo{PNG: normalized.Bytes(), Width: config.Width, Height: config.Height}, nil
}

var deliverySensitiveText = []*regexp.Regexp{
	regexp.MustCompile(`(?im)\b(authorization|proxy-authorization|cookie|set-cookie|x-api-key)\s*:\s*[^\r\n]+`),
	regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`),
	regexp.MustCompile(`(?i)["']?\b(password|passwd|api[_-]?key|client[_-]?secret|access[_-]?token|refresh[_-]?token|session[_-]?id)\b["']?\s*[:=]\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s,;&}]+)`),
	regexp.MustCompile(`(?i)\b[A-Z0-9._%+\-]+@[A-Z0-9.\-]+\.[A-Z]{2,}\b`),
	regexp.MustCompile(`\b(?:01[016789][ -]?\d{3,4}[ -]?\d{4}|\d{6}-[1-8]\d{6}|(?:\d{4}[ -]){3}\d{4})\b`),
}

// MaskDeliveryText applies to human-authored publication copy only.
func MaskDeliveryText(value string) string {
	for _, pattern := range deliverySensitiveText {
		value = pattern.ReplaceAllString(value, "[가림]")
	}
	return value
}

func DeliveryCVSS(vector string) (*float64, error) {
	if vector == "" {
		return nil, nil
	}
	parts := strings.Split(vector, "/")
	if len(parts) != 9 || parts[0] != "CVSS:3.1" {
		return nil, errors.New("expected a CVSS 3.1 base vector")
	}
	values := map[string]map[string]float64{
		"AV": {"N": .85, "A": .62, "L": .55, "P": .2},
		"AC": {"L": .77, "H": .44}, "PR": {"N": .85, "L": .62, "H": .27},
		"UI": {"N": .85, "R": .62}, "S": {"U": 0, "C": 1},
		"C": {"N": 0, "L": .22, "H": .56}, "I": {"N": 0, "L": .22, "H": .56},
		"A": {"N": 0, "L": .22, "H": .56},
	}
	metrics := make(map[string]float64, len(values))
	privileges := ""
	for _, part := range parts[1:] {
		key, label, _ := strings.Cut(part, ":")
		value, valid := values[key][label]
		_, duplicate := metrics[key]
		if !valid || duplicate {
			return nil, errors.New("invalid or repeated CVSS metric")
		}
		metrics[key] = value
		if key == "PR" {
			privileges = label
		}
	}
	iss := 1 - (1-metrics["C"])*(1-metrics["I"])*(1-metrics["A"])
	impact := 6.42 * iss
	multiplier := 1.0
	if metrics["S"] == 1 {
		impact = 7.52*(iss-.029) - 3.25*math.Pow(iss-.02, 15)
		metrics["PR"] = map[string]float64{"N": .85, "L": .68, "H": .5}[privileges]
		multiplier = 1.08
	}
	var score float64
	if impact > 0 {
		exploitability := 8.22 * metrics["AV"] * metrics["AC"] * metrics["PR"] * metrics["UI"]
		raw := math.Min(multiplier*(impact+exploitability), 10)
		score = math.Ceil(math.Round(raw*100000)/10000) / 10
	}
	return &score, nil
}

const deliveryWordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// DeliveryDOCX renders only the reviewed snapshot. It has no access to the
// finding's raw requests, response bodies, agent outputs, or attached documents.
func DeliveryDOCX(snapshot DeliverySnapshot, published time.Time) ([]byte, error) {
	var doc bytes.Buffer
	doc.WriteString(`<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="` + deliveryWordNS +
		`" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>`)
	deliveryDoc{Buffer: &doc, english: snapshot.Language == "en"}.render(snapshot, published)
	lang := "ko-KR"
	if snapshot.Language == "en" {
		lang = "en-US"
	}
	doc.WriteString(`<w:sectPr><w:footerReference w:type="default" r:id="rId2"/><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1191" w:right="1191" w:bottom="1191" w:left="1191" w:header="500" w:footer="500" w:gutter="0"/></w:sectPr></w:body></w:document>`)

	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	documentRels := `<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer.xml"/>`
	if snapshot.Logo != nil {
		documentRels += `<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/logo.png"/>`
		entry, err := archive.Create("word/media/logo.png")
		if err != nil {
			return nil, err
		}
		if _, err = entry.Write(snapshot.Logo.PNG); err != nil {
			return nil, err
		}
	}
	files := []struct{ name, xml string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="png" ContentType="image/png"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/><Override PartName="/word/footer.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`},
		{"_rels/.rels", deliveryRelationships(`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>`)},
		{"word/_rels/document.xml.rels", deliveryRelationships(documentRels)},
		{"word/document.xml", doc.String()},
		{"word/styles.xml", `<w:styles xmlns:w="` + deliveryWordNS + `"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Aptos" w:hAnsi="Aptos" w:eastAsia="Malgun Gothic"/><w:sz w:val="22"/><w:lang w:val="` + lang + `" w:eastAsia="ko-KR"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:pPr><w:spacing w:after="120"/></w:pPr></w:style>` +
			deliveryStyle("Title", 50, "17304D", "") + deliveryStyle("Heading1", 34, "17304D", `<w:outlineLvl w:val="0"/>`) +
			deliveryStyle("Heading2", 26, "245777", `<w:outlineLvl w:val="1"/>`) + `</w:styles>`},
		{"word/footer.xml", `<w:ftr xmlns:w="` + deliveryWordNS + `"><w:p><w:pPr><w:jc w:val="right"/></w:pPr><w:fldSimple w:instr="PAGE"><w:r><w:t>1</w:t></w:r></w:fldSimple></w:p></w:ftr>`},
	}
	for _, file := range files {
		entry, err := archive.Create(file.name)
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write([]byte(file.xml)); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func deliveryLogoMarkup(logo *DeliveryLogo) string {
	scale := math.Min(1, math.Min(240/float64(logo.Width), 100/float64(logo.Height)))
	width, height := int(float64(logo.Width)*scale*9525), int(float64(logo.Height)*scale*9525)
	return fmt.Sprintf(`<w:p><w:r><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing">
<wp:extent cx="%[1]d" cy="%[2]d"/><wp:docPr id="1" name="Logo"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
<a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture">
<pic:nvPicPr><pic:cNvPr id="0" name="Logo"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="rId3"/>
<a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%[1]d" cy="%[2]d"/></a:xfrm>
<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`,
		width, height)
}

func deliveryRelationships(contents string) string {
	return `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + contents + `</Relationships>`
}

func deliveryStyle(id string, size int, color, outline string) string {
	return fmt.Sprintf(`<w:style w:type="paragraph" w:styleId="%s"><w:name w:val="%s"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:before="260" w:after="140"/>%s</w:pPr><w:rPr><w:b/><w:color w:val="%s"/><w:sz w:val="%d"/></w:rPr></w:style>`,
		id, id, outline, color, size)
}

func deliveryLabel(code string) string {
	labels := map[string]string{
		"critical": "심각", "high": "높음", "medium": "중간", "low": "낮음", "info": "정보",
		"pending": "대기", "in_progress": "진행 중", "confirmed": "확인됨", "resolved": "처리됨", "fixed": "조치 완료",
		"false_positive": "오탐", "ignored": "무시", "duplicate": "중복", "risk_accepted": "위험 수용",
		"baseline": "정상 대조", "verification": "조치 확인", "proof": "판정 근거", "supporting": "보조 근거",
		"assessed": "실행 판정", "manual": "수동 관측", "detected": "탐지", "missed": "미탐지",
		"blocked": "차단", "not_blocked": "미차단", "not_tested": "미검증", "inconclusive": "판정 보류",
	}
	if label, ok := labels[code]; ok {
		return label
	}
	return code
}
