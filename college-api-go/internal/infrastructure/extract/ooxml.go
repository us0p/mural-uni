package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// pkg is an OOXML package (a zip) read under a decompression budget.
type pkg struct {
	files  map[string]*zip.File
	budget int64
}

func openPackage(content []byte, budget int64) (*pkg, error) {
	zr, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return nil, err
	}
	p := &pkg{files: make(map[string]*zip.File, len(zr.File)), budget: budget}
	for _, f := range zr.File {
		p.files[strings.TrimPrefix(f.Name, "/")] = f
	}
	return p, nil
}

// budgetReader fails with ErrTooLarge once the package budget is spent.
type budgetReader struct {
	r      io.Reader
	budget *int64
}

func (b *budgetReader) Read(p []byte) (int, error) {
	if *b.budget <= 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > *b.budget {
		p = p[:*b.budget]
	}
	n, err := b.r.Read(p)
	*b.budget -= int64(n)
	return n, err
}

// walk streams the XML part name through fn. A missing part is not an error.
func (p *pkg) walk(name string, fn func(dec *xml.Decoder, tok xml.Token) error) error {
	f, ok := p.files[name]
	if !ok {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	dec := xml.NewDecoder(&budgetReader{r: rc, budget: &p.budget})
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := fn(dec, tok); err != nil {
			return err
		}
	}
}

var errStop = errors.New("stop")

var (
	slidePart = regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)
	sheetPart = regexp.MustCompile(`^xl/worksheets/sheet(\d+)\.xml$`)
)

// relationship is an entry of a .rels part.
type relationship struct {
	ID, Type, Target string
}

// rels returns the relationships of part source ("" for the package root),
// with targets resolved to package paths.
func (p *pkg) rels(source string) (map[string]relationship, []relationship, error) {
	dir, file := path.Split(source)
	relsName := dir + "_rels/" + file + ".rels"
	byID := map[string]relationship{}
	var all []relationship
	err := p.walk(relsName, func(_ *xml.Decoder, tok xml.Token) error {
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			return nil
		}
		var r relationship
		external := false
		for _, a := range se.Attr {
			switch a.Name.Local {
			case "Id":
				r.ID = a.Value
			case "Type":
				r.Type = a.Value
			case "Target":
				r.Target = a.Value
			case "TargetMode":
				external = a.Value == "External"
			}
		}
		if external {
			return nil
		}
		if strings.HasPrefix(r.Target, "/") {
			r.Target = strings.TrimPrefix(path.Clean(r.Target), "/")
		} else {
			r.Target = path.Clean(path.Join(dir, r.Target))
		}
		byID[r.ID] = r
		all = append(all, r)
		return nil
	})
	return byID, all, err
}

// mainPart finds the officeDocument part through _rels/.rels.
func (p *pkg) mainPart(fallback string) string {
	_, all, err := p.rels("")
	if err == nil {
		for _, r := range all {
			if strings.HasSuffix(r.Type, "/officeDocument") {
				return r.Target
			}
		}
	}
	return fallback
}

func extractOOXML(content []byte, contentType string, budget int64, s *sink) error {
	p, err := openPackage(content, budget)
	if err != nil {
		return err
	}
	switch contentType {
	case TypeDOCX:
		return p.docx(s)
	case TypeXLSX:
		return p.xlsx(s)
	default:
		return p.pptx(s)
	}
}

// textWalker emits the character data of <t> elements (w:t, a:t, m:t), a
// newline at the end of each paragraph (<p>), and tabs and breaks inside
// runs. Deleted text (w:delText) and field codes (w:instrText) are skipped.
func textWalker(s *sink) func(*xml.Decoder, xml.Token) error {
	inT, inRun := 0, 0
	return func(_ *xml.Decoder, tok xml.Token) error {
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inT++
			case "r":
				inRun++
			case "tab":
				if inRun > 0 {
					s.write("\t")
				}
			case "br", "cr":
				s.write("\n")
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT--
			case "r":
				inRun--
			case "p":
				s.write("\n")
			case "tc":
				s.write("\t")
			}
		case xml.CharData:
			if inT > 0 {
				s.write(string(t))
			}
		}
		if s.full {
			return errStop
		}
		return nil
	}
}

func ignoreStop(err error) error {
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}

func (p *pkg) docx(s *sink) error {
	main := p.mainPart("word/document.xml")
	return ignoreStop(p.walk(main, textWalker(s)))
}

func (p *pkg) pptx(s *sink) error {
	main := p.mainPart("ppt/presentation.xml")
	byID, _, err := p.rels(main)
	if err != nil {
		return err
	}
	var slides []string
	err = p.walk(main, func(_ *xml.Decoder, tok xml.Token) error {
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sldId" {
			for _, a := range se.Attr {
				if a.Name.Local == "id" && a.Name.Space != "" {
					if r, ok := byID[a.Value]; ok {
						slides = append(slides, r.Target)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(slides) == 0 {
		slides = numbered(p.files, slidePart)
	}
	for _, slide := range slides {
		if err := p.walk(slide, textWalker(s)); err != nil {
			return ignoreStop(err)
		}
		s.write("\n")
	}
	return nil
}

func (p *pkg) xlsx(s *sink) error {
	main := p.mainPart("xl/workbook.xml")
	byID, all, err := p.rels(main)
	if err != nil {
		return err
	}
	type sheet struct{ name, part string }
	var sheets []sheet
	err = p.walk(main, func(_ *xml.Decoder, tok xml.Token) error {
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "sheet" {
			return nil
		}
		var sh sheet
		for _, a := range se.Attr {
			switch {
			case a.Name.Local == "name":
				sh.name = a.Value
			case a.Name.Local == "id" && a.Name.Space != "":
				if r, ok := byID[a.Value]; ok {
					sh.part = r.Target
				}
			}
		}
		if sh.part != "" {
			sheets = append(sheets, sh)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(sheets) == 0 {
		for _, part := range numbered(p.files, sheetPart) {
			sheets = append(sheets, sheet{part: part})
		}
	}

	sstPart := path.Join(path.Dir(main), "sharedStrings.xml")
	for _, r := range all {
		if strings.HasSuffix(r.Type, "/sharedStrings") {
			sstPart = r.Target
		}
	}
	sst, err := p.sharedStrings(sstPart)
	if err != nil {
		return err
	}

	for _, sh := range sheets {
		if sh.name != "" {
			s.write(sh.name + "\n")
		}
		if err := p.walk(sh.part, cellWalker(s, sst)); err != nil {
			return ignoreStop(err)
		}
		s.write("\n")
		if s.full {
			return nil
		}
	}
	return nil
}

// sharedStrings reads xl/sharedStrings.xml: one string per <si>, the
// concatenation of its <t> elements, phonetic runs (<rPh>) excluded.
func (p *pkg) sharedStrings(name string) ([]string, error) {
	var (
		out       []string
		cur       strings.Builder
		inT, inPh int
	)
	err := p.walk(name, func(_ *xml.Decoder, tok xml.Token) error {
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				cur.Reset()
			case "t":
				inT++
			case "rPh":
				inPh++
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				out = append(out, cur.String())
			case "t":
				inT--
			case "rPh":
				inPh--
			}
		case xml.CharData:
			if inT > 0 && inPh == 0 {
				cur.Write(t)
			}
		}
		return nil
	})
	return out, err
}

// cellWalker writes each <row> as its cell values separated by tabs.
func cellWalker(s *sink, sst []string) func(*xml.Decoder, xml.Token) error {
	var (
		cellType  string
		inV, inT  int
		val       strings.Builder
		firstCell bool
	)
	return func(_ *xml.Decoder, tok xml.Token) error {
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				firstCell = true
			case "c":
				cellType = ""
				val.Reset()
				for _, a := range t.Attr {
					if a.Name.Local == "t" {
						cellType = a.Value
					}
				}
			case "v":
				inV++
			case "t":
				inT++
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV--
			case "t":
				inT--
			case "c":
				v := cellValue(cellType, val.String(), sst)
				if v != "" {
					if !firstCell {
						s.write("\t")
					}
					s.write(v)
					firstCell = false
				}
			case "row":
				s.write("\n")
			}
		case xml.CharData:
			if inV > 0 || inT > 0 {
				val.Write(t)
			}
		}
		if s.full {
			return errStop
		}
		return nil
	}
}

func cellValue(typ, raw string, sst []string) string {
	switch typ {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || i < 0 || i >= len(sst) {
			return ""
		}
		return sst[i]
	case "b":
		if strings.TrimSpace(raw) == "1" {
			return "TRUE"
		}
		return "FALSE"
	default: // n, str, inlineStr, e, d
		return raw
	}
}

// numbered lists the files matching re (one numeric group) in numeric order.
func numbered(files map[string]*zip.File, re *regexp.Regexp) []string {
	type item struct {
		n    int
		name string
	}
	var items []item
	for name := range files {
		if m := re.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			items = append(items, item{n, name})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].n < items[j].n })
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.name
	}
	return out
}

// detectOOXML maps a package's main part content type to the media type
// Tika reports. Macro-enabled, template and other variants get a type that
// is not on the allow-list, as with Tika.
func detectOOXML(content []byte) (string, bool) {
	p, err := openPackage(content, 4<<20) // content types and rels are tiny
	if err != nil {
		return "", false
	}
	if _, ok := p.files["[Content_Types].xml"]; !ok {
		return "", false
	}
	main := p.mainPart("")
	var mainType string
	err = p.walk("[Content_Types].xml", func(_ *xml.Decoder, tok xml.Token) error {
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Override" {
			return nil
		}
		var part, ct string
		for _, a := range se.Attr {
			switch a.Name.Local {
			case "PartName":
				part = strings.TrimPrefix(a.Value, "/")
			case "ContentType":
				ct = a.Value
			}
		}
		if main != "" && strings.EqualFold(part, main) {
			mainType = ct
		}
		return nil
	})
	if err != nil {
		return "application/x-tika-ooxml", true
	}
	switch mainType {
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml":
		return TypeDOCX, true
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml":
		return TypeXLSX, true
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml":
		return TypePPTX, true
	case "":
		return "", false
	default:
		return "application/x-tika-ooxml", true
	}
}
