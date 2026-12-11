package extract

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	"github.com/ledongthuc/pdf"
)

// maxPDFPages bounds the page loop (the page count comes from the file).
const maxPDFPages = 10_000

// pdfSlots bounds concurrent PDF parses. A parse that outlives its deadline
// keeps its slot until it really ends, so a hostile file can occupy at most
// this many cores.
var pdfSlots = make(chan struct{}, 2)

var errPDFTimeout = errors.New("PDF text extraction timed out")

// extractPDF runs the parser under a deadline: content streams are inflated
// inside the library, where their size cannot be capped from outside.
func (e *Extractor) extractPDF(content []byte, s *sink) error {
	deadline := time.NewTimer(e.pdfTimeout)
	defer deadline.Stop()
	select {
	case pdfSlots <- struct{}{}:
	case <-deadline.C:
		return errPDFTimeout
	}

	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-pdfSlots }()
		local := &sink{}
		err := pdfText(content, local)
		done <- result{local.String(), err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return r.err
		}
		s.write(r.text)
		return nil
	case <-deadline.C:
		return errPDFTimeout
	}
}

func pdfText(content []byte, s *sink) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("malformed PDF: %v", p)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return err
	}
	pages := min(r.NumPage(), maxPDFPages)
	for i := 1; i <= pages && !s.full; i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		text, err := p.GetPlainText(nil) // per-page fonts: names are page-local
		if err != nil {
			return err
		}
		s.write(text)
		s.write("\n")
	}
	return nil
}
