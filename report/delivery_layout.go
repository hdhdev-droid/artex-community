package report

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

type deliveryDoc struct {
	*bytes.Buffer
	english bool
}

func (d deliveryDoc) tr(ko, en string) string {
	if d.english {
		return en
	}
	return ko
}

func (d deliveryDoc) render(snapshot DeliverySnapshot, published time.Time) {
	if snapshot.Logo != nil {
		d.WriteString(deliveryLogoMarkup(snapshot.Logo))
	}
	d.paragraph("Title", snapshot.Title)
	publicationDate := ""
	if published.IsZero() {
		d.paragraph("Normal", d.tr("발행 전 초안", "Draft preview"))
	} else {
		publicationDate = published.In(time.FixedZone("KST", 9*60*60)).Format("2006-01-02")
	}
	cover := [][2]string{
		{d.tr("프로젝트", "Project"), snapshot.Project},
		{d.tr("발행 기관", "Issued by"), snapshot.Issuer},
		{d.tr("작성자", "Author"), snapshot.Author},
		{d.tr("발행일 (KST)", "Published (KST)"), publicationDate},
	}
	for _, row := range cover {
		if row[1] != "" {
			d.paragraph("Normal", row[0]+" · "+row[1])
		}
	}
	d.pageBreak()

	summary := d.tr("경영진 요약", "Executive summary")
	findings := d.tr("발견 사항", "Findings")
	references := d.tr("참고 문서", "References")
	d.paragraph("Heading1", d.tr("목차", "Table of contents"))
	d.tocEntry(1, summary, false)
	d.tocEntry(2, findings, false)
	for i, finding := range snapshot.Findings {
		d.tocEntry(i+10, deliveryFindingTitle(i, finding), true)
	}
	if len(snapshot.Citations) > 0 {
		d.tocEntry(3, references, false)
	}
	d.pageBreak()

	d.heading(1, "Heading1", summary)
	d.paragraph("Normal", snapshot.Summary)
	d.paragraph("Heading2", d.tr("심각도별 요약", "Severity breakdown"))
	d.severityTable(snapshot.Findings)
	d.heading(2, "Heading1", findings)
	for i, finding := range snapshot.Findings {
		d.heading(i+10, "Heading2", deliveryFindingTitle(i, finding))
		d.findingTable(finding)
	}
	if len(snapshot.Citations) > 0 {
		d.heading(3, "Heading1", references)
		for _, citation := range snapshot.Citations {
			d.paragraph("Normal", fmt.Sprintf("%s · v%d", citation.Name, citation.Version))
		}
	}
}

func deliveryFindingTitle(index int, finding DeliveryFinding) string {
	return fmt.Sprintf("%d. %s", index+1, finding.Review.Title)
}

func (d deliveryDoc) severityTable(findings []DeliveryFinding) {
	counts := make(map[string]int)
	for _, finding := range findings {
		counts[finding.Severity]++
	}
	rows := [][2]string{{d.tr("심각도", "Severity"), d.tr("건수", "Count")}}
	known := 0
	for _, severity := range []string{"critical", "high", "medium", "low", "info"} {
		count := counts[severity]
		known += count
		rows = append(rows, [2]string{d.label(severity), fmt.Sprint(count)})
	}
	if remaining := len(findings) - known; remaining > 0 {
		rows = append(rows, [2]string{d.tr("기타", "Other"), fmt.Sprint(remaining)})
	}
	rows = append(rows, [2]string{d.tr("합계", "Total"), fmt.Sprint(len(findings))})
	d.table(rows)
}

func (d deliveryDoc) findingTable(finding DeliveryFinding) {
	r := finding.Review
	rows := [][2]string{
		{d.tr("항목", "Field"), d.tr("내용", "Details")},
		{d.tr("심각도", "Severity"), d.label(finding.Severity)},
		{d.tr("상태", "Status"), d.label(finding.Status)},
	}
	if r.Score != nil {
		rows = append(rows, [2]string{"CVSS", fmt.Sprintf("%.1f · %s", *r.Score, r.Vector)})
	}
	for _, row := range [][2]string{
		{d.tr("업무 영향", "Business impact"), r.Impact},
		{d.tr("권고 조치", "Recommended action"), r.Remediation},
		{d.tr("판단 근거", "Review rationale"), r.Rationale},
		{d.tr("공개 증거 메모", "Approved evidence note"), r.EvidenceNote},
	} {
		if row[1] != "" {
			rows = append(rows, row)
		}
	}
	for _, evidence := range finding.Evidence {
		description := d.label(evidence.Role)
		if evidence.HTTPStatus != 0 {
			description += fmt.Sprintf(" · HTTP %d", evidence.HTTPStatus)
		}
		if evidence.Caption != "" {
			description += "\n" + evidence.Caption
		}
		rows = append(rows, [2]string{d.tr("증거 ", "Evidence ") + evidence.ID, description})
	}
	for _, defense := range finding.Defense {
		rows = append(rows, [2]string{d.tr("방어 관측", "Defense observation"), fmt.Sprintf("%s · %s / %s · %s",
			d.label(defense.Source), d.label(defense.Detection), d.label(defense.Prevention), defense.Date)})
	}
	d.table(rows)
}

func (d deliveryDoc) label(code string) string {
	if !d.english {
		return deliveryLabel(code)
	}
	switch code {
	case "info":
		return "Informational"
	case "in_progress":
		return "In progress"
	case "false_positive":
		return "False positive"
	case "risk_accepted":
		return "Risk accepted"
	case "not_blocked":
		return "Not blocked"
	case "not_tested":
		return "Not tested"
	case "assessed":
		return "Assessed observation"
	case "manual":
		return "Manual observation"
	}
	if code != "" && code[0] >= 'a' && code[0] <= 'z' {
		return strings.ToUpper(code[:1]) + code[1:]
	}
	return code
}

func (d deliveryDoc) pageBreak() {
	d.WriteString(`<w:p><w:r><w:br w:type="page"/></w:r></w:p>`)
}

func (d deliveryDoc) run(value string) {
	d.WriteString(`<w:r><w:t xml:space="preserve">`)
	_ = xml.EscapeText(d.Buffer, []byte(value))
	d.WriteString(`</w:t></w:r>`)
}

func (d deliveryDoc) paragraph(style, value string) {
	for _, line := range strings.Split(value, "\n") {
		fmt.Fprintf(d, `<w:p><w:pPr><w:pStyle w:val="%s"/></w:pPr>`, style)
		d.run(line)
		d.WriteString(`</w:p>`)
	}
}

func (d deliveryDoc) heading(id int, style, value string) {
	fmt.Fprintf(d, `<w:p><w:pPr><w:pStyle w:val="%s"/></w:pPr><w:bookmarkStart w:id="%d" w:name="section%d"/>`, style, id, id)
	d.run(value)
	fmt.Fprintf(d, `<w:bookmarkEnd w:id="%d"/></w:p>`, id)
}

func (d deliveryDoc) tocEntry(id int, value string, nested bool) {
	d.WriteString(`<w:p>`)
	if nested {
		d.WriteString(`<w:pPr><w:ind w:left="360"/></w:pPr>`)
	}
	fmt.Fprintf(d, `<w:hyperlink w:anchor="section%d" w:history="1">`, id)
	d.run(value)
	d.WriteString(`</w:hyperlink></w:p>`)
}

func (d deliveryDoc) table(rows [][2]string) {
	d.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="5000" w:type="pct"/><w:tblBorders><w:bottom w:val="single" w:sz="4" w:color="D1D9E2"/><w:insideH w:val="single" w:sz="4" w:color="D1D9E2"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="2400"/><w:gridCol w:w="7128"/></w:tblGrid>`)
	for i, row := range rows {
		d.WriteString(`<w:tr>`)
		if i == 0 {
			d.WriteString(`<w:trPr><w:tblHeader/></w:trPr>`)
		}
		for _, cell := range row {
			d.WriteString(`<w:tc>`)
			if i == 0 {
				d.WriteString(`<w:tcPr><w:shd w:val="clear" w:fill="E6EEF6"/></w:tcPr>`)
			}
			d.paragraph("Normal", cell)
			d.WriteString(`</w:tc>`)
		}
		d.WriteString(`</w:tr>`)
	}
	d.WriteString(`</w:tbl>`)
}
