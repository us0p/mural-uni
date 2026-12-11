package extract

import (
	"path/filepath"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// Detect returns the bare media type of an upload, matching what
// Tika.detect(bytes, name) returned for the types on the allow-list:
//
//   - magic numbers decide (PDF, PNG, JPEG, ...);
//   - zip packages are classified by their main part's content type, so
//     DOCX/XLSX/PPTX are recognized however their entries are ordered, and
//     macro-enabled or template variants are not mistaken for them;
//   - OLE2 containers are classified by root stream names (.doc vs .xls),
//     the file name only breaking ties;
//   - text is text/plain unless its extension names a more specific text
//     type (e.g. .csv → text/csv), as Tika's glob refinement did.
//
// Deliberate difference: Tika fell back to the file extension when the bytes
// matched nothing (garbage named x.pdf was "application/pdf"); here
// unrecognized binary content is application/octet-stream, so it is rejected.
func (e *Extractor) Detect(content []byte, fileName string) string {
	if len(content) == 0 {
		// Tika named empty files by extension; only plain text is kept.
		if ext := strings.ToLower(filepath.Ext(fileName)); ext == "" || ext == ".txt" {
			return TypeText
		}
		return typeOctet
	}
	m := mimetype.Detect(content)
	switch {
	case descends(m, "application/zip"):
		if t, ok := detectOOXML(content); ok {
			return t
		}
		return bare(m.String())
	case descends(m, "application/x-ole-storage"):
		return detectOLE(content, fileName)
	case descends(m, "text/plain"):
		switch t := bare(m.String()); t {
		// Types Tika also recognizes from content (magic), whatever the name.
		case "text/html", "text/xml", "image/svg+xml", "text/rtf", "application/x-php":
			return t
		}
		return textExtension(fileName)
	default:
		return bare(m.String())
	}
}

// descends reports whether m is mime or one of its subtypes in the
// mimetype detection tree.
func descends(m *mimetype.MIME, mime string) bool {
	for p := m; p != nil; p = p.Parent() {
		if p.Is(mime) {
			return true
		}
	}
	return false
}

func bare(t string) string {
	t, _, _ = strings.Cut(t, ";")
	return strings.TrimSpace(t)
}

// textTypes are text extensions Tika reports with a more specific type
// than text/plain (none of them is on the allow-list).
var textTypes = map[string]string{
	".csv":        "text/csv",
	".tsv":        "text/tab-separated-values",
	".htm":        "text/html",
	".html":       "text/html",
	".xhtml":      "application/xhtml+xml",
	".xml":        "application/xml",
	".json":       "application/json",
	".md":         "text/x-web-markdown",
	".markdown":   "text/x-web-markdown",
	".js":         "text/javascript",
	".css":        "text/css",
	".svg":        "image/svg+xml",
	".rtf":        "application/rtf",
	".yaml":       "text/x-yaml",
	".yml":        "text/x-yaml",
	".sh":         "application/x-sh",
	".py":         "text/x-python",
	".java":       "text/x-java-source",
	".c":          "text/x-csrc",
	".h":          "text/x-chdr",
	".go":         "text/x-go",
	".sql":        "text/x-sql",
	".log":        "text/x-log",
	".ini":        "text/x-ini",
	".properties": "text/x-java-properties",
	".ics":        "text/calendar",
	".vcf":        "text/vcard",
	".eml":        "message/rfc822",
	".php":        "text/x-php",
	".tex":        "application/x-tex",
	".srt":        "application/x-subrip",
	".vtt":        "text/vtt",
}

func textExtension(fileName string) string {
	if t, ok := textTypes[strings.ToLower(filepath.Ext(fileName))]; ok {
		return t
	}
	return TypeText
}
