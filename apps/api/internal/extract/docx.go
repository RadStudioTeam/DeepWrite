package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxDOCXXMLBytes caps the uncompressed size of word/document.xml so a zip
// bomb cannot exhaust memory. 64 MB of WordprocessingML is far beyond the
// 20 MB upload limit's realistic text content.
const maxDOCXXMLBytes = 64 << 20

// DOCX extracts the visible text of a .docx file by parsing word/document.xml.
// Paragraphs become newlines, tabs become tabs, and line breaks become
// newlines. Headers, footers and comments are intentionally ignored.
func DOCX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("extract: cannot open DOCX: %w", err)
	}
	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return "", errors.New("extract: DOCX has no word/document.xml")
	}
	if docFile.UncompressedSize64 > maxDOCXXMLBytes {
		return "", errors.New("extract: DOCX document.xml is too large")
	}
	rc, err := docFile.Open()
	if err != nil {
		return "", fmt.Errorf("extract: cannot read DOCX document.xml: %w", err)
	}
	defer rc.Close()
	xmlBytes, err := io.ReadAll(io.LimitReader(rc, maxDOCXXMLBytes+1))
	if err != nil {
		return "", fmt.Errorf("extract: cannot read DOCX document.xml: %w", err)
	}
	if len(xmlBytes) > maxDOCXXMLBytes {
		return "", errors.New("extract: DOCX document.xml is too large")
	}

	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	dec.Strict = false
	var b strings.Builder
	inText := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("extract: malformed DOCX XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText++
			case "tab":
				b.WriteByte('\t')
			case "br", "cr":
				b.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				if inText > 0 {
					inText--
				}
			case "p":
				b.WriteString("\n\n")
			}
		case xml.CharData:
			if inText > 0 {
				b.Write(t)
			}
		}
	}
	return Normalize(b.String()), nil
}
