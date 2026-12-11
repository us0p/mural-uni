package extract

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
)

func TestDetect(t *testing.T) {
	e := New()
	docx := docxFixture(t, `<w:p><w:r><w:t>Olá</w:t></w:r></w:p>`)
	macro := zipOf(t,
		contentTypes("word/document.xml", "application/vnd.ms-word.document.macroEnabled.main+xml"),
		rootRels("word/document.xml"),
		part{"word/document.xml", "<w:document/>"})
	cases := []struct {
		name    string
		content []byte
		file    string
		want    string
	}{
		{"pdf", pdfFixture("x"), "a.pdf", TypePDF},
		{"pdf named txt", pdfFixture("x"), "a.txt", TypePDF},
		{"png", pngBytes, "a.png", TypePNG},
		{"jpeg", jpegBytes, "foto.jpg", TypeJPEG},
		{"docx", docx, "a.docx", TypeDOCX},
		{"docx without extension", docx, "a", TypeDOCX},
		{"xlsx (main part first)", xlsxFixture(t), "a.xlsx", TypeXLSX},
		{"pptx", pptxFixture(t), "a.pptx", TypePPTX},
		{"docm is not docx", macro, "a.docx", "application/x-tika-ooxml"},
		{"plain zip", zipOf(t, part{"a.txt", "hi"}), "a.zip", "application/zip"},
		{"doc", docFixture("Hello", ""), "a.doc", TypeDOC},
		{"doc named xls", docFixture("Hello", ""), "a.xls", TypeDOC},
		{"xls", xlsFixture(), "a.xls", TypeXLS},
		{"xls named doc", xlsFixture(), "a.doc", TypeXLS},
		{"word+excel streams, .doc", cfb(map[string][]byte{"WordDocument": {1}, "Workbook": {1}}), "x.doc", TypeDOC},
		{"word+excel streams, .xls", cfb(map[string][]byte{"WordDocument": {1}, "Workbook": {1}}), "x.xls", TypeXLS},
		{"ppt", cfb(map[string][]byte{"PowerPoint Document": {1}}), "a.ppt", "application/vnd.ms-powerpoint"},
		{"other ole", cfb(map[string][]byte{"Foo": {1}}), "a.doc", "application/x-tika-msoffice"},
		{"utf-8 text", []byte("Olá, mundo — ünïcödé\n"), "notas.txt", TypeText},
		{"latin-1 text", []byte("Ol\xe1 mundo\n"), "notas.txt", TypeText},
		{"text without extension", []byte("hello"), "README", TypeText},
		{"json content named txt", []byte(`{"a": 1}`), "data.txt", TypeText},
		{"csv", []byte("a,b\n1,2\n"), "data.csv", "text/csv"},
		{"html", []byte("<!DOCTYPE html><html><body>x</body></html>"), "page.txt", "text/html"},
		{"binary garbage named pdf", []byte{0, 1, 2, 3, 0xff, 0xfe, 0, 0}, "x.pdf", "application/octet-stream"},
		{"empty txt", nil, "a.txt", TypeText},
		{"empty pdf", nil, "a.pdf", "application/octet-stream"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := e.Detect(c.content, c.file); got != c.want {
				t.Fatalf("Detect = %q, want %q", got, c.want)
			}
		})
	}
}

func extract(t *testing.T, content []byte, ct string) string {
	t.Helper()
	got, err := New().Extract(content, ct)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestExtractDOCX(t *testing.T) {
	body := `<w:p><w:pPr><w:tabs><w:tab w:val="left" w:pos="720"/></w:tabs></w:pPr>
<w:r><w:t>Regulamento</w:t></w:r><w:r><w:tab/><w:t xml:space="preserve"> do curso</w:t></w:r></w:p>
<w:p><w:r><w:t>Linha</w:t><w:br/><w:t>quebrada</w:t></w:r><w:del><w:r><w:delText>apagado</w:delText></w:r></w:del>
<w:r><w:instrText>PAGE</w:instrText></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	got := extract(t, docxFixture(t, body), TypeDOCX)
	want := "Regulamento\t do curso\nLinha\nquebrada\nA\n\tB\n\t"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestExtractXLSX(t *testing.T) {
	got := extract(t, xlsxFixture(t), TypeXLSX)
	want := "Notas\nAluno\tMédia\nAna\t8.5\tTRUE\taprovada\tAna\n\nResumo\nTotal\t1\n\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestExtractPPTX(t *testing.T) {
	got := extract(t, pptxFixture(t), TypePPTX)
	want := "Primeiro slide\nlinha 2\n\nSegundo slide\nlinha 2\n\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestExtractPDF(t *testing.T) {
	got := extract(t, pdfFixture("Hello PDF World"), TypePDF)
	if !strings.Contains(got, "Hello PDF World") {
		t.Fatalf("got %q", got)
	}
}

func TestExtractDOC(t *testing.T) {
	// Field code (0x13..0x14) dropped, result kept; \r → \n; cell mark → \t.
	got := extract(t, docFixture("Ementa\r\x13 PAGE \x141\x15 fim\x07", "Avaliação\r"), TypeDOC)
	want := "Ementa\n1 fim\tAvaliação\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestExtractXLS(t *testing.T) {
	got := extract(t, xlsFixture(), TypeXLS)
	want := "Planilha\nDisciplina\t42\tProva\nCálculo\t9.5\n\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestExtractText(t *testing.T) {
	cases := map[string]struct {
		in   []byte
		want string
	}{
		"utf8":     {[]byte("Olá\x00 mundo"), "Olá mundo"},
		"utf8 bom": {[]byte("\xef\xbb\xbfOlá"), "Olá"},
		"cp1252":   {[]byte("Ol\xe1 \x93aspas\x94 \x80"), "Olá “aspas” €"},
		"utf16le":  {append([]byte{0xFF, 0xFE}, utf16le("Olá")...), "Olá"},
	}
	for name, c := range cases {
		if got := extract(t, c.in, TypeText); got != c.want {
			t.Errorf("%s: got %q want %q", name, got, c.want)
		}
	}
}

func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

func TestExtractImagesYieldNoText(t *testing.T) {
	if got := extract(t, pngBytes, TypePNG); got != "" {
		t.Fatal(got)
	}
	if got := extract(t, jpegBytes, TypeJPEG); got != "" {
		t.Fatal(got)
	}
}

func TestExtractUnsupported(t *testing.T) {
	if _, err := New().Extract([]byte("x"), "application/zip"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestExtractTruncatesAtTikaWriteLimit(t *testing.T) {
	got := extract(t, []byte(strings.Repeat("a", MaxChars+500)), TypeText)
	if len(got) != MaxChars {
		t.Fatalf("len %d", len(got))
	}
	// Counted in UTF-16 units; a surrogate pair is never split.
	got = extract(t, []byte("a"+strings.Repeat("😀", MaxChars/2)), TypeText)
	if n := len(utf16.Encode([]rune(got))); n != MaxChars-1 {
		t.Fatalf("units %d", n)
	}
	// OOXML stops reading once the limit is reached.
	body := strings.Repeat(`<w:p><w:r><w:t>`+strings.Repeat("b", 999)+`</w:t></w:r></w:p>`, 150)
	if got := extract(t, docxFixture(t, body), TypeDOCX); len(got) != MaxChars {
		t.Fatalf("docx len %d", len(got))
	}
}

func TestExtractZipBomb(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range []part{contentTypes("word/document.xml", ctDocx), rootRels("word/document.xml")} {
		w, _ := zw.Create(p.name)
		_, _ = w.Write([]byte(p.body))
	}
	w, _ := zw.Create("word/document.xml")
	_, _ = w.Write([]byte("<w:document " + wNS + "><w:body>"))
	// 12 MB of whitespace compresses to ~12 KB and yields no text, so only
	// the decompression budget (8 MB here, 100 MB in production) stops it.
	chunk := bytes.Repeat([]byte(" "), 1<<20)
	for range 12 {
		_, _ = w.Write(chunk)
	}
	_ = zw.Close()
	if buf.Len() > 1<<20 {
		t.Fatalf("fixture is %d bytes", buf.Len())
	}
	e := New()
	e.zipBudget = 8 << 20
	_, err := e.Extract(buf.Bytes(), TypeDOCX)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestExtractMalformedInputsFailCleanly(t *testing.T) {
	junk := []byte("this is not a document at all")
	for _, ct := range []string{TypePDF, TypeDOCX, TypeXLSX, TypePPTX, TypeDOC, TypeXLS} {
		if _, err := New().Extract(junk, ct); err == nil {
			t.Errorf("%s: want error", ct)
		}
	}
	// A truncated PDF.
	pdf := pdfFixture("Hello")
	if _, err := New().Extract(pdf[:len(pdf)/2], TypePDF); err == nil {
		t.Error("truncated PDF accepted")
	}
	// OLE container without Word streams.
	if _, err := New().Extract(cfb(map[string][]byte{"Foo": {1}}), TypeDOC); err == nil {
		t.Error("doc without WordDocument accepted")
	}
}

func TestPDFTimeout(t *testing.T) {
	e := &Extractor{pdfTimeout: time.Nanosecond}
	// Occupy every slot so the call cannot even start.
	for range cap(pdfSlots) {
		pdfSlots <- struct{}{}
	}
	defer func() {
		for range cap(pdfSlots) {
			<-pdfSlots
		}
	}()
	if _, err := e.Extract(pdfFixture("x"), TypePDF); !errors.Is(err, errPDFTimeout) {
		t.Fatalf("got %v", err)
	}
}

func FuzzExtract(f *testing.F) {
	f.Add(docxFixture(f, `<w:p><w:r><w:t>x</w:t></w:r></w:p>`), 0)
	f.Add(xlsxFixture(f), 1)
	f.Add(pptxFixture(f), 2)
	f.Add(docFixture("abc", "def"), 3)
	f.Add(xlsFixture(), 4)
	f.Add(pdfFixture("Hello"), 5)
	types := []string{TypeDOCX, TypeXLSX, TypePPTX, TypeDOC, TypeXLS, TypePDF, TypeText}
	e := New()
	f.Fuzz(func(t *testing.T, content []byte, kind int) {
		ct := types[(kind%len(types)+len(types))%len(types)]
		_ = e.Detect(content, "f")
		got, err := e.Extract(content, ct)
		if err == nil && len(utf16.Encode([]rune(got))) > MaxChars {
			t.Fatal("over the write limit")
		}
		if strings.ContainsRune(got, 0) {
			t.Fatal("NUL in output")
		}
	})
}
