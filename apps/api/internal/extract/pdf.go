package extract

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/ledongthuc/pdf"
)

// maxPDFTextBytes caps how much text is read out of a PDF so a hostile or
// gigantic document cannot exhaust memory during ingestion.
const maxPDFTextBytes = 32 << 20

// PDF extracts the text layer of a PDF. Scanned/image-only PDFs yield empty
// text and are reported as ErrEmpty by the ingestion service; no OCR is done.
func PDF(data []byte) (text string, err error) {
	if len(data) == 0 {
		return "", errors.New("extract: empty PDF")
	}
	defer func() {
		if r := recover(); r != nil {
			text, err = "", fmt.Errorf("extract: malformed PDF: %v", r)
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("extract: cannot open PDF: %w", err)
	}
	plain, err := reader.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("extract: cannot read PDF text: %w", err)
	}
	b, err := io.ReadAll(io.LimitReader(plain, maxPDFTextBytes+1))
	if err != nil {
		return "", fmt.Errorf("extract: cannot read PDF text: %w", err)
	}
	if len(b) > maxPDFTextBytes {
		b = b[:maxPDFTextBytes]
	}
	return Normalize(string(b)), nil
}
