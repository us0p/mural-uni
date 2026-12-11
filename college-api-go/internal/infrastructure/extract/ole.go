package extract

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/richardlehane/mscfb"
)

// OLE2 (Compound File Binary) containers: legacy .doc and .xls.

func le16(b []byte, off int) int {
	if off < 0 || off+2 > len(b) {
		return -1
	}
	return int(binary.LittleEndian.Uint16(b[off:]))
}

func le32(b []byte, off int) int64 {
	if off < 0 || off+4 > len(b) {
		return -1
	}
	return int64(binary.LittleEndian.Uint32(b[off:]))
}

// oleRoot lists the root-level entries of a compound file and reads the
// wanted streams (each capped at maxStream).
func oleRoot(content []byte, want ...string) (names map[string]bool, streams map[string][]byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("malformed OLE2 container: %v", p)
		}
	}()
	r, err := mscfb.New(bytes.NewReader(content))
	if err != nil {
		return nil, nil, err
	}
	names = map[string]bool{}
	streams = map[string][]byte{}
	for f, ferr := r.Next(); ferr == nil; f, ferr = r.Next() {
		if len(f.Path) != 0 {
			continue
		}
		names[f.Name] = true
		for _, w := range want {
			if f.Name != w {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(f, maxStream+1))
			if err != nil {
				return nil, nil, err
			}
			if len(data) > maxStream {
				return nil, nil, ErrTooLarge
			}
			streams[w] = data
		}
	}
	return names, streams, nil
}

// detectOLE tells legacy Office formats apart by their root stream names,
// as Tika's POIFSContainerDetector does. The file name only breaks a tie
// between a Word and an Excel stream in the same container.
func detectOLE(content []byte, fileName string) string {
	names, _, err := oleRoot(content)
	if err != nil {
		return "application/x-tika-msoffice"
	}
	word := names["WordDocument"]
	excel := names["Workbook"] || names["WORKBOOK"] || names["Book"]
	switch {
	case word && excel:
		if strings.EqualFold(filepath.Ext(fileName), ".doc") {
			return TypeDOC
		}
		return TypeXLS
	case excel:
		return TypeXLS
	case word:
		return TypeDOC
	case names["PowerPoint Document"]:
		return "application/vnd.ms-powerpoint"
	case names["EncryptedPackage"]:
		return "application/x-tika-ooxml-protected"
	default:
		return "application/x-tika-msoffice"
	}
}

// ---- Word 97-2003 (.doc) ----

// extractDOC reads the document text through the piece table (Clx) of a
// Word 97+ file [MS-DOC 2.4.1]. Older Word 6/95 files and encrypted files
// are rejected.
func extractDOC(content []byte, s *sink) error {
	_, st, err := oleRoot(content, "WordDocument", "0Table", "1Table")
	if err != nil {
		return err
	}
	wd := st["WordDocument"]
	if le16(wd, 0) != 0xA5EC {
		return fmt.Errorf("%w: not a Word document", ErrUnsupported)
	}
	flags := le16(wd, 0x0A)
	if flags&0x0100 != 0 {
		return fmt.Errorf("%w: encrypted Word document", ErrUnsupported)
	}
	table := st["0Table"]
	if flags&0x0200 != 0 {
		table = st["1Table"]
	}
	// FibBase (32 bytes), csw + FibRgW, cslw + FibRgLw, cbRgFcLcb + FibRgFcLcb.
	off := 32
	csw := le16(wd, off)
	if csw < 0 {
		return errors.New("truncated FIB")
	}
	off += 2 + 2*csw
	cslw := le16(wd, off)
	if cslw < 0 {
		return errors.New("truncated FIB")
	}
	off += 2 + 4*cslw
	cbRgFcLcb := le16(wd, off)
	off += 2
	if cbRgFcLcb < 34 { // fcClx is pair 33 of FibRgFcLcb97
		return fmt.Errorf("%w: Word 6/95 document", ErrUnsupported)
	}
	fcClx, lcbClx := le32(wd, off+33*8), le32(wd, off+33*8+4)
	if fcClx < 0 || lcbClx <= 0 || fcClx+lcbClx > int64(len(table)) {
		return errors.New("piece table out of range")
	}
	clx := table[fcClx : fcClx+lcbClx]

	i := 0
	for i < len(clx) && clx[i] == 0x01 { // Prc: skip property modifiers
		cb := le16(clx, i+1)
		if cb < 0 {
			return errors.New("truncated Clx")
		}
		i += 3 + cb
	}
	if i >= len(clx) || clx[i] != 0x02 {
		return errors.New("piece table not found")
	}
	lcb := le32(clx, i+1)
	if lcb < 4 || int64(i)+5+lcb > int64(len(clx)) {
		return errors.New("truncated piece table")
	}
	plc := clx[i+5 : int64(i)+5+lcb]
	n := (len(plc) - 4) / 12
	w := &wordText{s: s}
	for k := 0; k < n && !s.full; k++ {
		cpStart, cpEnd := le32(plc, 4*k), le32(plc, 4*(k+1))
		pcd := 4*(n+1) + 8*k
		fcRaw := le32(plc, pcd+2)
		count := cpEnd - cpStart
		if cpStart < 0 || count <= 0 || fcRaw < 0 {
			continue
		}
		fc := fcRaw & 0x3FFFFFFF
		if fcRaw&0x40000000 != 0 { // 8-bit (Windows-1252) text
			start := fc / 2
			end := min(start+count, int64(len(wd)))
			if start >= end {
				continue
			}
			for _, c := range wd[start:end] {
				w.put(cp1252Rune(c))
			}
			continue
		}
		start := fc
		end := min(start+2*count, int64(len(wd)))
		if start >= end {
			continue
		}
		u := make([]uint16, (end-start)/2)
		for j := range u {
			u[j] = binary.LittleEndian.Uint16(wd[start+int64(2*j):])
		}
		for _, r := range utf16.Decode(u) {
			w.put(r)
		}
	}
	return nil
}

// wordText maps Word's control characters to plain text and keeps only the
// result of fields (between 0x14 and 0x15), not their codes.
type wordText struct {
	s      *sink
	fields []bool // per open field: true once past the separator
	buf    [1]rune
}

func (w *wordText) put(r rune) {
	switch r {
	case 0x13:
		w.fields = append(w.fields, false)
		return
	case 0x14:
		if len(w.fields) > 0 {
			w.fields[len(w.fields)-1] = true
		}
		return
	case 0x15:
		if len(w.fields) > 0 {
			w.fields = w.fields[:len(w.fields)-1]
		}
		return
	}
	for _, inResult := range w.fields {
		if !inResult {
			return // field code
		}
	}
	switch r {
	case '\r', 0x0B, 0x0C, 0x0E:
		r = '\n'
	case 0x07: // table cell / row end
		r = '\t'
	case 0x1E: // non-breaking hyphen
		r = '-'
	case '\t', '\n':
	default:
		if r < 0x20 {
			return // objects, pictures, footnote marks, soft hyphen (0x1F)
		}
	}
	w.buf[0] = r
	w.s.write(string(w.buf[:]))
}

// ---- Excel 97-2003 (.xls, BIFF8) ----

const (
	recFormula    = 0x0006
	recEOF        = 0x000A
	recContinue   = 0x003C
	recBoundSheet = 0x0085
	recMulRK      = 0x00BD
	recSST        = 0x00FC
	recLabelSST   = 0x00FD
	recNumber     = 0x0203
	recLabel      = 0x0204
	recBoolErr    = 0x0205
	recString     = 0x0207
	recRK         = 0x027E
	recBOF        = 0x0809

	maxCells = 500_000
)

type xlsCell struct {
	row, col int
	text     string
}

type xlsRecord struct {
	typ  int
	pos  int
	data []byte
}

func biffRecords(wb []byte) []xlsRecord {
	var out []xlsRecord
	for pos := 0; pos+4 <= len(wb); {
		typ, ln := le16(wb, pos), le16(wb, pos+2)
		end := min(pos+4+ln, len(wb))
		out = append(out, xlsRecord{typ: typ, pos: pos, data: wb[pos+4 : end]})
		pos += 4 + ln
	}
	return out
}

// extractXLS reads cell values of a BIFF8 workbook: shared strings (SST +
// LABELSST), inline labels, numbers, RK values, booleans and cached formula
// results, sheet by sheet in row/column order.
func extractXLS(content []byte, s *sink) error {
	_, st, err := oleRoot(content, "Workbook", "WORKBOOK")
	if err != nil {
		return err
	}
	wb := st["Workbook"]
	if wb == nil {
		wb = st["WORKBOOK"]
	}
	if wb == nil {
		return fmt.Errorf("%w: Excel 5/95 workbook", ErrUnsupported)
	}
	recs := biffRecords(wb)

	var sst []string
	sheetNames := map[int]string{}
	for i, r := range recs {
		switch r.typ {
		case recBoundSheet:
			if pos := le32(r.data, 0); pos >= 0 && len(r.data) >= 8 {
				sheetNames[int(pos)] = shortXLString(r.data[6:])
			}
		case recSST:
			segs := [][]byte{r.data}
			for j := i + 1; j < len(recs) && recs[j].typ == recContinue; j++ {
				segs = append(segs, recs[j].data)
			}
			sst = parseSST(segs)
		}
	}

	var (
		cells   []xlsCell
		inSheet bool
		pending *xlsCell // formula waiting for its STRING record
		total   int
	)
	add := func(row, col int, text string) {
		if text == "" || len(cells) >= maxCells || total > 2*MaxChars {
			return
		}
		total += len(text)
		cells = append(cells, xlsCell{row, col, text})
	}
	for _, r := range recs {
		d := r.data
		switch r.typ {
		case recBOF:
			inSheet = le16(d, 2) == 0x0010
			cells, pending, total = cells[:0], nil, 0
			if inSheet {
				if name := sheetNames[r.pos]; name != "" {
					s.write(name + "\n")
				}
			}
		case recEOF:
			if inSheet {
				writeCells(s, cells)
				s.write("\n")
			}
			inSheet = false
		case recLabelSST:
			if i := le32(d, 6); i >= 0 && i < int64(len(sst)) {
				add(le16(d, 0), le16(d, 2), sst[i])
			}
		case recLabel:
			if len(d) > 6 {
				add(le16(d, 0), le16(d, 2), xlString(d[6:]))
			}
		case recNumber:
			if len(d) >= 14 {
				add(le16(d, 0), le16(d, 2), formatNumber(math.Float64frombits(binary.LittleEndian.Uint64(d[6:]))))
			}
		case recRK:
			if len(d) >= 10 {
				add(le16(d, 0), le16(d, 2), formatNumber(rkValue(binary.LittleEndian.Uint32(d[6:]))))
			}
		case recMulRK:
			row, col := le16(d, 0), le16(d, 2)
			for off := 4; off+6 <= len(d)-2; off += 6 {
				add(row, col, formatNumber(rkValue(binary.LittleEndian.Uint32(d[off+2:]))))
				col++
			}
		case recBoolErr:
			if len(d) >= 8 && d[7] == 0 {
				add(le16(d, 0), le16(d, 2), boolText(d[6] != 0))
			}
		case recFormula:
			pending = nil
			if len(d) < 14 {
				continue
			}
			row, col := le16(d, 0), le16(d, 2)
			if d[12] == 0xFF && d[13] == 0xFF {
				switch d[6] {
				case 0: // string result follows in a STRING record
					pending = &xlsCell{row: row, col: col}
				case 1:
					add(row, col, boolText(d[8] != 0))
				}
				continue
			}
			add(row, col, formatNumber(math.Float64frombits(binary.LittleEndian.Uint64(d[6:]))))
		case recString:
			if pending != nil {
				add(pending.row, pending.col, xlString(d))
				pending = nil
			}
		}
		if s.full {
			return nil
		}
	}
	return nil
}

func writeCells(s *sink, cells []xlsCell) {
	sort.SliceStable(cells, func(i, j int) bool {
		if cells[i].row != cells[j].row {
			return cells[i].row < cells[j].row
		}
		return cells[i].col < cells[j].col
	})
	for i, c := range cells {
		if i > 0 {
			if c.row != cells[i-1].row {
				s.write("\n")
			} else {
				s.write("\t")
			}
		}
		s.write(c.text)
	}
	if len(cells) > 0 {
		s.write("\n")
	}
}

func boolText(b bool) string {
	if b {
		return "TRUE"
	}
	return "FALSE"
}

func formatNumber(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if math.Abs(v) < 1e15 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func rkValue(rk uint32) float64 {
	var v float64
	if rk&0x02 != 0 {
		v = float64(int32(rk) >> 2) //nolint:gosec // RK stores a signed 30-bit integer
	} else {
		v = math.Float64frombits(uint64(rk&0xFFFFFFFC) << 32)
	}
	if rk&0x01 != 0 {
		v /= 100
	}
	return v
}

// decodeChars reads n characters, 8-bit (compressed Latin-1) or UTF-16LE.
func decodeChars(b []byte, n int, high bool) (string, int) {
	if high {
		n = min(n, len(b)/2)
		u := make([]uint16, n)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		return string(utf16.Decode(u)), 2 * n
	}
	n = min(n, len(b))
	r := make([]rune, n)
	for i := range r {
		r[i] = rune(b[i])
	}
	return string(r), n
}

// shortXLString: cch (1 byte), flags (1 byte), characters.
func shortXLString(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	str, _ := decodeChars(b[2:], int(b[0]), b[1]&0x01 != 0)
	return str
}

// xlString (XLUnicodeString): cch (2 bytes), flags (1 byte), characters.
func xlString(b []byte) string {
	if len(b) < 3 {
		return ""
	}
	str, _ := decodeChars(b[3:], le16(b, 0), b[2]&0x01 != 0)
	return str
}

// sstReader reads the SST payload split over CONTINUE records. Characters
// that continue into a new record are preceded by a fresh flags byte.
type sstReader struct {
	segs [][]byte
	seg  int
	pos  int
}

func (r *sstReader) avail() bool {
	for r.seg < len(r.segs) && r.pos >= len(r.segs[r.seg]) {
		r.seg++
		r.pos = 0
	}
	return r.seg < len(r.segs)
}

func (r *sstReader) bytes(n int) ([]byte, bool) {
	out := make([]byte, 0, n)
	for len(out) < n {
		if !r.avail() {
			return out, false
		}
		take := min(n-len(out), len(r.segs[r.seg])-r.pos)
		out = append(out, r.segs[r.seg][r.pos:r.pos+take]...)
		r.pos += take
	}
	return out, true
}

func (r *sstReader) skip(n int) bool {
	for n > 0 {
		if !r.avail() {
			return false
		}
		take := min(n, len(r.segs[r.seg])-r.pos)
		r.pos += take
		n -= take
	}
	return true
}

func (r *sstReader) chars(n int, high bool) (string, bool) {
	var sb strings.Builder
	for n > 0 {
		if r.seg < len(r.segs) && r.pos >= len(r.segs[r.seg]) {
			// The string continues in the next record, which starts with
			// its own flags byte.
			r.seg++
			r.pos = 0
			if r.seg >= len(r.segs) || len(r.segs[r.seg]) == 0 {
				return sb.String(), false
			}
			high = r.segs[r.seg][0]&0x01 != 0
			r.pos = 1
		}
		if r.seg >= len(r.segs) {
			return sb.String(), false
		}
		str, used := decodeChars(r.segs[r.seg][r.pos:], n, high)
		if used == 0 {
			return sb.String(), false
		}
		sb.WriteString(str)
		r.pos += used
		if high {
			n -= used / 2
		} else {
			n -= used
		}
	}
	return sb.String(), true
}

func parseSST(segs [][]byte) []string {
	r := &sstReader{segs: segs}
	head, ok := r.bytes(8)
	if !ok {
		return nil
	}
	unique := int(binary.LittleEndian.Uint32(head[4:]))
	var out []string
	total := 0
	for range unique {
		h, ok := r.bytes(3)
		if !ok {
			break
		}
		cch, flags := int(binary.LittleEndian.Uint16(h)), h[2]
		runs, ext := 0, 0
		if flags&0x08 != 0 {
			b, ok := r.bytes(2)
			if !ok {
				break
			}
			runs = int(binary.LittleEndian.Uint16(b))
		}
		if flags&0x04 != 0 {
			b, ok := r.bytes(4)
			if !ok {
				break
			}
			ext = int(binary.LittleEndian.Uint32(b))
		}
		str, ok := r.chars(cch, flags&0x01 != 0)
		out = append(out, str)
		total += len(str)
		if !ok || !r.skip(4*runs) || !r.skip(ext) || total > maxStream {
			break
		}
	}
	return out
}
