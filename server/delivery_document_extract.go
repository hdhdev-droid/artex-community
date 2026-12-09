package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	deliveryUploadLimit = 4 << 20
	deliveryXMLLimit    = 8 << 20
	deliveryTextLimit   = 50_000
)

var deliveryPDFSlots = make(chan struct{}, 2)

func deliveryExtractDocument(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format != "docx" && format != "pdf" {
		writeErr(w, http.StatusUnsupportedMediaType, "unsupported document format")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, deliveryUploadLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "document upload exceeds 4 MiB")
		} else {
			writeErr(w, http.StatusBadRequest, "could not read document")
		}
		return
	}
	var content string
	if format == "docx" {
		content, err = deliveryReadDOCX(raw)
	} else {
		if !bytes.HasPrefix(raw, []byte("%PDF-")) {
			writeErr(w, http.StatusUnprocessableEntity, "invalid PDF")
			return
		}
		select {
		case deliveryPDFSlots <- struct{}{}:
			defer func() { <-deliveryPDFSlots }()
		default:
			writeErr(w, http.StatusTooManyRequests, "PDF extraction is busy")
			return
		}
		content, err = deliveryReadPDF(r.Context(), raw)
		if errors.Is(err, exec.ErrNotFound) {
			writeErr(w, http.StatusServiceUnavailable, "PDF extraction requires pdftotext")
			return
		}
	}
	if err != nil || !utf8.ValidString(content) || !deliveryText(&content, deliveryTextLimit, true) {
		writeErr(w, http.StatusUnprocessableEntity, "document must have readable text within 50,000 characters")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

func deliveryReadDOCX(raw []byte) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", err
	}
	for _, part := range z.File {
		if part.Name != "word/document.xml" {
			continue
		}
		if part.UncompressedSize64 > deliveryXMLLimit {
			return "", errors.New("DOCX body exceeds the extraction limit")
		}
		body, err := part.Open()
		if err != nil {
			return "", err
		}
		defer body.Close()
		limited := &io.LimitedReader{R: body, N: deliveryXMLLimit + 1}
		decoder := xml.NewDecoder(limited)
		root, err := decoder.Token()
		for err == nil {
			if element, ok := root.(xml.StartElement); ok {
				const transitional = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
				const strict = "http://purl.oclc.org/ooxml/wordprocessingml/main"
				if element.Name.Local != "document" || (element.Name.Space != transitional && element.Name.Space != strict) {
					break
				}
				text, err := deliveryReadWordText(decoder, element.Name.Space)
				if limited.N == 0 {
					return "", errors.New("DOCX body exceeds the extraction limit")
				}
				return text, err
			}
			root, err = decoder.Token()
		}
		return "", errors.New("invalid DOCX document element")
	}
	return "", errors.New("missing DOCX body")
}

func deliveryReadWordText(decoder *xml.Decoder, namespace string) (string, error) {
	var output bytes.Buffer
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return output.String(), nil
		}
		if err != nil {
			return "", err
		}
		switch node := token.(type) {
		case xml.StartElement:
			if node.Name.Space != namespace {
				continue
			}
			switch node.Name.Local {
			case "t":
				var text string
				if err := decoder.DecodeElement(&text, &node); err != nil {
					return "", err
				}
				output.WriteString(text)
			case "tab":
				output.WriteByte('\t')
			case "br", "cr":
				output.WriteByte('\n')
			}
		case xml.EndElement:
			if node.Name.Space == namespace && node.Name.Local == "p" {
				output.WriteByte('\n')
			}
		}
		if output.Len() > deliveryTextLimit*utf8.UTFMax {
			return "", errors.New("DOCX text exceeds the extraction limit")
		}
	}
}

type deliveryPDFOutput struct{ buffer bytes.Buffer }

func (b *deliveryPDFOutput) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > deliveryTextLimit*utf8.UTFMax {
		return 0, errors.New("PDF text exceeds the extraction limit")
	}
	return b.buffer.Write(p)
}

func deliveryReadPDF(ctx context.Context, raw []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pdftotext", "-enc", "UTF-8", "-nopgbrk", "-", "-")
	cmd.Stdin = bytes.NewReader(raw)
	var output deliveryPDFOutput
	cmd.Stdout = &output
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return output.buffer.String(), nil
}
