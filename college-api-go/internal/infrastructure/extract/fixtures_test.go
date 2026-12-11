package extract

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
	"unicode/utf16"
)

// ---- OOXML ----

const (
	ctDocx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
	ctXlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
	ctPptx = "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"
	relDoc = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
)

type part struct{ name, body string }

func zipOf(t testing.TB, parts ...part) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range parts {
		w, err := zw.Create(p.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(p.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func contentTypes(mainPart, ct string) part {
	return part{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/` + mainPart + `" ContentType="` + ct + `"/></Types>`}
}

func rootRels(mainPart string) part {
	return part{"_rels/.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="` + relDoc + `" Target="` + mainPart + `"/></Relationships>`}
}

const wNS = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`

func docxFixture(t testing.TB, body string, extra ...part) []byte {
	parts := append([]part{
		contentTypes("word/document.xml", ctDocx),
		rootRels("word/document.xml"),
		{"word/document.xml", `<?xml version="1.0"?><w:document ` + wNS + `><w:body>` + body + `</w:body></w:document>`},
	}, extra...)
	return zipOf(t, parts...)
}

func xlsxFixture(t testing.TB) []byte {
	return zipOf(t,
		// Content types last and the main part first: mimetype's heuristic
		// alone would miss this package.
		part{"xl/workbook.xml", `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets><sheet name="Notas" sheetId="1" r:id="rId1"/><sheet name="Resumo" sheetId="2" r:id="rId2"/></sheets></workbook>`},
		part{"xl/_rels/workbook.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet2.xml"/>
<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml"/>
</Relationships>`},
		part{"xl/sharedStrings.xml", `<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="3" uniqueCount="3">
<si><t>Aluno</t></si><si><r><t>Mé</t></r><r><t>dia</t></r><rPh><t>ignored</t></rPh></si><si><t>Ana</t></si></sst>`},
		part{"xl/worksheets/sheet1.xml", `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
<row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><v>8.5</v></c><c r="C2" t="b"><v>1</v></c><c r="D2" t="inlineStr"><is><t>aprovada</t></is></c><c r="E2" t="str"><f>A2</f><v>Ana</v></c></row>
</sheetData></worksheet>`},
		part{"xl/worksheets/sheet2.xml", `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
<row r="1"><c r="A1" t="inlineStr"><is><t>Total</t></is></c><c r="B1"><v>1</v></c></row></sheetData></worksheet>`},
		rootRels("xl/workbook.xml"),
		contentTypes("xl/workbook.xml", ctXlsx),
	)
}

func pptxFixture(t testing.TB) []byte {
	slide := func(text string) string {
		return `<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
<p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p><a:p><a:r><a:t>linha 2</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
	}
	return zipOf(t,
		contentTypes("ppt/presentation.xml", ctPptx),
		rootRels("ppt/presentation.xml"),
		// Slide order comes from sldIdLst, not file names.
		part{"ppt/presentation.xml", `<?xml version="1.0"?><p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<p:sldIdLst><p:sldId id="256" r:id="rId7"/><p:sldId id="257" r:id="rId8"/></p:sldIdLst></p:presentation>`},
		part{"ppt/_rels/presentation.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId7" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide2.xml"/>
<Relationship Id="rId8" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/>
</Relationships>`},
		part{"ppt/slides/slide1.xml", slide("Segundo slide")},
		part{"ppt/slides/slide2.xml", slide("Primeiro slide")},
	)
}

// ---- PDF ----

// pdfFixture builds a valid one-page PDF showing text with Helvetica,
// computing the cross-reference offsets.
func pdfFixture(text string) []byte {
	stream := fmt.Sprintf("BT /F1 24 Tf 72 712 Td (%s) Tj ET", text)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

// ---- OLE2 / Compound File Binary ----

// cfb builds a version-3 compound file (512-byte sectors) with the given
// root-level streams. Streams are padded to 4096 bytes so they live in the
// regular FAT, not the mini stream.
func cfb(streams map[string][]byte) []byte {
	const (
		sector     = 512
		freeSect   = 0xFFFFFFFF
		endOfChain = 0xFFFFFFFE
		fatSect    = 0xFFFFFFFD
		noStream   = 0xFFFFFFFF
	)
	names := make([]string, 0, len(streams))
	for n := range streams {
		names = append(names, n)
	}
	// Directory siblings are compared by length, then upper-case value.
	sortCFB(names)

	type placed struct {
		name  string
		data  []byte
		start int
	}
	next := 2 // sector 0: FAT, sector 1: directory
	var ps []placed
	for _, n := range names {
		d := streams[n]
		if len(d) < 4096 {
			d = append(append([]byte{}, d...), make([]byte, 4096-len(d))...)
		}
		ps = append(ps, placed{n, d, next})
		next += (len(d) + sector - 1) / sector
	}
	if next > sector/4 {
		panic("fixture too large for one FAT sector")
	}

	fat := make([]uint32, sector/4)
	for i := range fat {
		fat[i] = freeSect
	}
	fat[0], fat[1] = fatSect, endOfChain
	for _, p := range ps {
		n := (len(p.data) + sector - 1) / sector
		for i := range n {
			fat[p.start+i] = uint32(p.start + i + 1)
		}
		fat[p.start+n-1] = endOfChain
	}

	dir := make([]byte, sector)
	entry := func(i int, name string, typ byte, child, right uint32, start, size uint32) {
		e := dir[i*128 : (i+1)*128]
		u := utf16.Encode([]rune(name))
		for j, c := range u {
			binary.LittleEndian.PutUint16(e[2*j:], c)
		}
		binary.LittleEndian.PutUint16(e[64:], uint16(2*(len(u)+1)))
		e[66], e[67] = typ, 1 // black
		binary.LittleEndian.PutUint32(e[68:], noStream)
		binary.LittleEndian.PutUint32(e[72:], right)
		binary.LittleEndian.PutUint32(e[76:], child)
		binary.LittleEndian.PutUint32(e[116:], start)
		binary.LittleEndian.PutUint32(e[120:], size)
	}
	if len(ps) > 3 {
		panic("fixture supports up to 3 streams")
	}
	entry(0, "Root Entry", 5, 1, noStream, endOfChain, 0)
	for i, p := range ps {
		right := uint32(noStream)
		if i+1 < len(ps) {
			right = uint32(i + 2)
		}
		entry(i+1, p.name, 2, noStream, right, uint32(p.start), uint32(len(p.data)))
	}
	for i := len(ps) + 1; i < 4; i++ {
		e := dir[i*128 : (i+1)*128]
		binary.LittleEndian.PutUint32(e[68:], noStream)
		binary.LittleEndian.PutUint32(e[72:], noStream)
		binary.LittleEndian.PutUint32(e[76:], noStream)
	}

	h := make([]byte, sector)
	copy(h, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	binary.LittleEndian.PutUint16(h[24:], 0x003E)
	binary.LittleEndian.PutUint16(h[26:], 0x0003)
	binary.LittleEndian.PutUint16(h[28:], 0xFFFE)
	binary.LittleEndian.PutUint16(h[30:], 9) // 512-byte sectors
	binary.LittleEndian.PutUint16(h[32:], 6) // 64-byte mini sectors
	binary.LittleEndian.PutUint32(h[44:], 1) // FAT sectors
	binary.LittleEndian.PutUint32(h[48:], 1) // first directory sector
	binary.LittleEndian.PutUint32(h[56:], 4096)
	binary.LittleEndian.PutUint32(h[60:], endOfChain) // mini FAT
	binary.LittleEndian.PutUint32(h[68:], endOfChain) // DIFAT
	binary.LittleEndian.PutUint32(h[76:], 0)          // DIFAT[0] = FAT at sector 0
	for i := 1; i < 109; i++ {
		binary.LittleEndian.PutUint32(h[76+4*i:], freeSect)
	}

	var out bytes.Buffer
	out.Write(h)
	fatBytes := make([]byte, sector)
	for i, v := range fat {
		binary.LittleEndian.PutUint32(fatBytes[4*i:], v)
	}
	out.Write(fatBytes)
	out.Write(dir)
	for _, p := range ps {
		out.Write(p.data)
		if pad := len(p.data) % sector; pad != 0 {
			out.Write(make([]byte, sector-pad))
		}
	}
	return out.Bytes()
}

func sortCFB(names []string) {
	less := func(a, b string) bool {
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return a < b
	}
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && less(names[j], names[j-1]); j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
}

// docFixture builds a Word 97 WordDocument + 1Table pair with a piece table
// of two pieces: one compressed (8-bit) and one UTF-16.
func docFixture(piece1, piece2 string) []byte {
	wd := make([]byte, 2048)
	binary.LittleEndian.PutUint16(wd[0:], 0xA5EC)
	binary.LittleEndian.PutUint16(wd[2:], 0x00C1)
	binary.LittleEndian.PutUint16(wd[0x0A:], 0x0200) // fWhichTblStm → 1Table
	off := 32
	binary.LittleEndian.PutUint16(wd[off:], 14) // csw
	off += 2 + 28
	binary.LittleEndian.PutUint16(wd[off:], 22) // cslw
	off += 2 + 88
	binary.LittleEndian.PutUint16(wd[off:], 93) // cbRgFcLcb (Word 97)
	off += 2
	fcLcb := off
	textStart := fcLcb + 93*8 + 16

	// piece 1: compressed at byte textStart → fc = textStart*2 | 0x40000000
	copy(wd[textStart:], piece1)
	p2Start := textStart + len(piece1) + 8
	u := utf16.Encode([]rune(piece2))
	for i, c := range u {
		binary.LittleEndian.PutUint16(wd[p2Start+2*i:], c)
	}

	var clx bytes.Buffer
	clx.Write([]byte{0x01, 0x02, 0x00, 0xAA, 0xBB}) // a Prc to skip
	n1, n2 := len(piece1), len(u)
	plc := make([]byte, 4*3+8*2)
	binary.LittleEndian.PutUint32(plc[0:], 0)
	binary.LittleEndian.PutUint32(plc[4:], uint32(n1))
	binary.LittleEndian.PutUint32(plc[8:], uint32(n1+n2))
	binary.LittleEndian.PutUint32(plc[12+2:], uint32(textStart*2)|0x40000000)
	binary.LittleEndian.PutUint32(plc[20+2:], uint32(p2Start))
	clx.WriteByte(0x02)
	_ = binary.Write(&clx, binary.LittleEndian, uint32(len(plc)))
	clx.Write(plc)

	table := make([]byte, 100)
	table = append(table, clx.Bytes()...)
	binary.LittleEndian.PutUint32(wd[fcLcb+33*8:], 100)
	binary.LittleEndian.PutUint32(wd[fcLcb+33*8+4:], uint32(clx.Len()))
	return cfb(map[string][]byte{"WordDocument": wd, "1Table": table})
}

func biff(typ uint16, data []byte) []byte {
	b := make([]byte, 4, 4+len(data))
	binary.LittleEndian.PutUint16(b, typ)
	binary.LittleEndian.PutUint16(b[2:], uint16(len(data)))
	return append(b, data...)
}

// cell starts a cell record: row, col, then rest (ixfe first).
func cell(row, col uint16, rest ...byte) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint16(b, row)
	binary.LittleEndian.PutUint16(b[2:], col)
	return append(b, rest...)
}

func u32(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }

// xlsFixture builds a BIFF8 workbook: one sheet "Planilha" with a shared
// string table split by a CONTINUE record in the middle of a string.
func xlsFixture() []byte {
	var globals bytes.Buffer
	bof := func(dt uint16) []byte {
		d := make([]byte, 16)
		binary.LittleEndian.PutUint16(d, 0x0600)
		binary.LittleEndian.PutUint16(d[2:], dt)
		return biff(recBOF, d)
	}
	globals.Write(bof(0x0005))
	// BOUNDSHEET placeholder; position patched below.
	name := "Planilha"
	bs := append(u32(0), 0, 0, byte(len(name)), 0)
	bs = append(bs, name...)
	bsPos := globals.Len()
	globals.Write(biff(recBoundSheet, bs))

	// SST: "Disciplina" (8-bit), then "Cálculo" split: "Cál" here, "culo"
	// in a CONTINUE record that restarts with a UTF-16 flags byte.
	sst := append(u32(2), u32(2)...)
	sst = append(sst, 10, 0, 0)
	sst = append(sst, "Disciplina"...)
	sst = append(sst, 7, 0, 0, 'C', 0xE1, 'l')
	globals.Write(biff(recSST, sst))
	cont := []byte{0x01}
	for _, r := range "culo" {
		cont = append(cont, byte(r), 0)
	}
	globals.Write(biff(recContinue, cont))
	globals.Write(biff(recEOF, nil))

	sheetPos := globals.Len()
	var sheet bytes.Buffer
	sheet.Write(bof(0x0010))
	sheet.Write(biff(recLabelSST, cell(0, 0, append([]byte{0, 0}, u32(0)...)...)))
	sheet.Write(biff(recLabelSST, cell(1, 0, append([]byte{0, 0}, u32(1)...)...)))
	num := make([]byte, 8)
	binary.LittleEndian.PutUint64(num, math.Float64bits(9.5))
	sheet.Write(biff(recNumber, cell(1, 1, append([]byte{0, 0}, num...)...)))
	sheet.Write(biff(recRK, cell(0, 1, append([]byte{0, 0}, u32(uint32(42<<2)|0x02)...)...)))
	label := []byte{0, 0, 5, 0, 0}
	label = append(label, "Prova"...)
	sheet.Write(biff(recLabel, cell(0, 2, label...)))
	sheet.Write(biff(recEOF, nil))

	wb := globals.Bytes()
	binary.LittleEndian.PutUint32(wb[bsPos+4:], uint32(sheetPos))
	wb = append(wb, sheet.Bytes()...)
	return cfb(map[string][]byte{"Workbook": wb})
}
