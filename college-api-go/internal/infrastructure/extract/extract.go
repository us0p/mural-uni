// Package extract is a pure-Go replacement for the Apache Tika features the
// Java service used: media-type detection of uploads (Tika.detect) and plain
// text extraction (Tika.parseToString) for the upload allow-list: PDF,
// DOCX, XLSX, PPTX, legacy DOC and XLS, plain text and images.
//
// Output is not byte-identical to Tika (whitespace and layout differ), but
// it carries the same words, which is what chunking and embeddings need.
// Legacy DOC and XLS support is best effort (Word 97+ and BIFF8 only).
//
// Every input is untrusted: decompression is capped (zip bombs), output
// stops at Tika's 100,000-character write limit, parsers recover from
// panics, and PDF parsing, which cannot be capped from outside the library,
// runs under a deadline with bounded concurrency.
package extract

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
)

// Media types of the upload allow-list (document.AllowedContentTypes).
const (
	TypePDF   = "application/pdf"
	TypeDOCX  = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	TypeXLSX  = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	TypePPTX  = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	TypeDOC   = "application/msword"
	TypeXLS   = "application/vnd.ms-excel"
	TypeText  = "text/plain"
	TypePNG   = "image/png"
	TypeJPEG  = "image/jpeg"
	typeOctet = "application/octet-stream"
)

// MaxChars is Tika's default write limit for parseToString: the text is
// silently truncated to this many UTF-16 code units (Java chars).
const MaxChars = 100_000

// Limits applied to untrusted containers.
const (
	// maxDecompressed bounds the bytes inflated from one OOXML package.
	maxDecompressed = 100 << 20
	// maxStream bounds one OLE2 stream read into memory.
	maxStream = 64 << 20
)

// ErrTooLarge reports a document whose decompressed content exceeds the limits.
var ErrTooLarge = errors.New("document expands beyond the extraction limit")

// ErrUnsupported reports a content type or format variant that cannot be read.
var ErrUnsupported = errors.New("unsupported document format")

// Extractor detects media types and extracts text. The zero value is not
// usable; call New.
type Extractor struct {
	pdfTimeout time.Duration
	zipBudget  int64 // bytes inflated from one OOXML package
}

// New returns an Extractor.
func New() *Extractor {
	return &Extractor{pdfTimeout: 60 * time.Second, zipBudget: maxDecompressed}
}

// Extract returns the plain text of content, truncated to MaxChars. Images
// yield "" (the Java service had no OCR either). contentType is the bare
// media type returned by Detect.
func (e *Extractor) Extract(content []byte, contentType string) (text string, err error) {
	defer func() {
		if p := recover(); p != nil {
			text, err = "", fmt.Errorf("extract %s: malformed document: %v", contentType, p)
		}
	}()
	s := &sink{}
	switch contentType {
	case TypeText:
		s.write(decodeText(content))
	case TypePDF:
		err = e.extractPDF(content, s)
	case TypeDOCX, TypeXLSX, TypePPTX:
		err = extractOOXML(content, contentType, e.zipBudget, s)
	case TypeDOC:
		err = extractDOC(content, s)
	case TypeXLS:
		err = extractXLS(content, s)
	case TypePNG, TypeJPEG:
		// No OCR, as in Java (Tika without Tesseract returns no text).
	default:
		return "", fmt.Errorf("%w: %s", ErrUnsupported, contentType)
	}
	if err != nil {
		return "", fmt.Errorf("extract %s: %w", contentType, err)
	}
	return s.String(), nil
}

// sink accumulates text up to MaxChars UTF-16 code units, like Tika's
// WriteOutContentHandler. NUL characters are dropped: Postgres TEXT cannot
// store them.
type sink struct {
	b     strings.Builder
	units int
	full  bool
}

func (s *sink) write(str string) {
	if s.full {
		return
	}
	for _, r := range str {
		if r == 0 {
			continue
		}
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		if s.units+n > MaxChars {
			s.full = true
			return
		}
		s.units += n
		s.b.WriteRune(r)
	}
}

func (s *sink) String() string { return s.b.String() }
