package symbol

// Saab XWD rear drive control module (RDCM, Haldex generation 4 with eLSD):
// ST10F27x, little endian. Reads and writes the operational SPS module as
// GlobalTIS ships it, or a flat image of flash 0x00000-0x4FFFF.
//
// The module header at 0x4FE00 lists the (address, length) ranges the module
// file is cut into, the header first. On the 9-3 the calibration (0x600C-0x7FF7)
// is one of the ranges; on GM builds it is a module of its own.
//
// There are no symbols in the firmware. Every curve goes through one lookup
// whose call sites give the whole definition (descriptor, axis, data, rows);
// those definitions are mined from the code and embedded per software part.
// The firmware stores a curve's axis descending, with sentinels at both ends;
// curves are presented ascending (axis and data reversed together) and stored
// back descending. A curve with one row per vehicle variant comes out as one
// symbol per row (_v0, _v1).
//
// Symbols hold their values big endian, like every other ECU here; they are
// swapped from and back to the little endian image when loading and saving.

import (
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const (
	rdcmImageSize = 0x50000
	rdcmHeader    = 0x4FE00
	rdcmAppStart  = 0x18000
	rdcmAppEnd    = 0x4FE00
	rdcmAppFixup  = 0x4FDB0 // makes the application sum to rdcmAppSum
	rdcmAppSum    = 0xFFD5  // 16-bit little endian word sum of rdcmAppStart-rdcmAppEnd
	rdcmOpTag     = 0x23
)

//go:embed rdcm_12827612AA.json
var rdcm12827612AA []byte

var rdcmDefinitions = map[string][]byte{
	"12827612AA": rdcm12827612AA,
}

type rdcmRange struct{ addr, length uint32 }

type rdcmCurve struct {
	Name        string `json:"name"`
	Desc        uint32 `json:"desc"`
	Axis        uint32 `json:"axis"`
	Data        uint32 `json:"data"`
	Points      int    `json:"points"`
	Rows        int    `json:"rows"`
	AxisType    string `json:"axisType"`
	DataType    string `json:"dataType"`
	Description string `json:"description"`
	Input       string `json:"input"`
}

type rdcmTable struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Data    uint32 `json:"data"`
	Rows    int    `json:"rows"`
	Cols    int    `json:"cols"`
	Type    string `json:"type"`
	RowAxis uint32 `json:"rowAxis"`
	ColAxis uint32 `json:"colAxis"`
	ColUnit string `json:"colUnit"`
}

type rdcmScalar struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Addr        uint32 `json:"addr"`
	Size        int    `json:"size"`
}

type rdcmDefs struct {
	Part           string       `json:"part"`
	Variants       int          `json:"variants"`
	Curves         []rdcmCurve  `json:"curves"`
	Tables         []rdcmTable  `json:"tables"`
	Scalars        []rdcmScalar `json:"scalars"`
	VariantScalars []rdcmScalar `json:"variantScalars"`
}

type RDCMFile struct {
	image    []byte
	module   bool // loaded from, and saved as, an SPS module file
	ranges   []rdcmRange
	part     string
	reversed map[*Symbol]bool // values in the opposite order to the image
	*Collection
}

// parseRDCMHeader reads an operational module header: part number, revision
// and the ranges the module is cut into. GM builds mark the range count with a
// 0xFFFF word first and list the calibration modules they take after the
// ranges; the Saab 9-3 build has the count straight after the revision.
func parseRDCMHeader(b []byte) (string, []rdcmRange, error) {
	if len(b) < 16 || b[4] != rdcmOpTag {
		return "", nil, ErrMagicBytesNotFound
	}
	part := fmt.Sprintf("%d%s", binary.BigEndian.Uint32(b[6:]), b[10:12])
	n, off := int(binary.BigEndian.Uint16(b[12:])), 14
	if n == 0xFFFF {
		n, off = int(binary.BigEndian.Uint16(b[14:])), 16
	}
	if n < 2 || n > 8 || len(b) < off+8*n {
		return "", nil, ErrMagicBytesNotFound
	}
	ranges := make([]rdcmRange, n)
	for i := range ranges {
		r := rdcmRange{binary.BigEndian.Uint32(b[off+8*i:]), binary.BigEndian.Uint32(b[off+8*i+4:])}
		if r.length == 0 || r.addr+r.length > rdcmImageSize {
			return "", nil, ErrMagicBytesNotFound
		}
		ranges[i] = r
	}
	if ranges[0].addr != rdcmHeader {
		return "", nil, ErrMagicBytesNotFound
	}
	return part, ranges, nil
}

func rdcmModuleLength(ranges []rdcmRange) int {
	n := 0
	for _, r := range ranges {
		n += int(r.length)
	}
	return n
}

func beWordSum(b []byte) uint16 {
	var s uint16
	for i := 0; i+1 < len(b); i += 2 {
		s += binary.BigEndian.Uint16(b[i:])
	}
	return s
}

func IsRDCMFile(data []byte) error {
	if len(data) == rdcmImageSize {
		_, _, err := parseRDCMHeader(data[rdcmHeader:])
		return err
	}
	_, ranges, err := parseRDCMHeader(data)
	if err != nil {
		return err
	}
	if rdcmModuleLength(ranges) != len(data) {
		return ErrInvalidLength
	}
	if beWordSum(data) != 0 {
		return ErrChecksumMismatch
	}
	return nil
}

func NewRDCMFile(data []byte, printFunc func(string)) (FirmwareFile, error) {
	if err := IsRDCMFile(data); err != nil {
		return nil, err
	}
	f := &RDCMFile{image: make([]byte, rdcmImageSize)}
	if len(data) == rdcmImageSize {
		copy(f.image, data)
		f.part, f.ranges, _ = parseRDCMHeader(data[rdcmHeader:])
	} else {
		for i := range f.image {
			f.image[i] = 0xFF
		}
		f.module = true
		f.part, f.ranges, _ = parseRDCMHeader(data)
		off := 0
		for _, r := range f.ranges {
			copy(f.image[r.addr:], data[off:off+int(r.length)])
			off += int(r.length)
		}
	}
	raw, ok := rdcmDefinitions[f.part]
	if !ok {
		return nil, fmt.Errorf("no RDCM definition for software %s", f.part)
	}
	var defs rdcmDefs
	if err := json.Unmarshal(raw, &defs); err != nil {
		return nil, err
	}
	symbols, axisInfo, reversed := rdcmSymbols(f.image, &defs)
	f.reversed = reversed
	axisTranslator[ECU_RDCM] = axisInfo
	f.Collection = NewCollection(symbols...)
	if printFunc != nil {
		printFunc(fmt.Sprintf("RDCM software %s: %d curves, %d tables, %d scalars", f.part, len(defs.Curves), len(defs.Tables), len(defs.Scalars)+len(defs.VariantScalars)))
	}
	return f, nil
}

func rdcmSymbols(image []byte, defs *rdcmDefs) ([]*Symbol, AxisInformation, map[*Symbol]bool) {
	var symbols []*Symbol
	axisInfo := make(AxisInformation)
	reversed := make(map[*Symbol]bool)
	add := func(name string, addr uint32, count int, typ string, rev bool) {
		s := rdcmSymbol(image, name, len(symbols), addr, count, typ, rev)
		if rev {
			reversed[s] = true
		}
		symbols = append(symbols, s)
	}
	for _, c := range defs.Curves {
		as, ds := rdcmTypeSize(c.AxisType), rdcmTypeSize(c.DataType)
		for row := range c.Rows {
			name := c.Name
			if name == "" {
				name = fmt.Sprintf("T%04X", c.Desc)
			}
			if c.Rows > 1 {
				name += fmt.Sprintf("_v%d", row)
			}
			add(name+".x", c.Axis+uint32(row*c.Points*as), c.Points, c.AxisType, true)
			add(name, c.Data+uint32(row*c.Points*ds), c.Points, c.DataType, true)
			axisInfo[name] = Axis{X: name + ".x", Z: name, XDescription: c.Input, ZDescription: c.Description}
		}
	}
	for _, t := range defs.Tables {
		add(t.ID+".temperature", t.ColAxis, t.Cols, t.Type, false)
		add(t.ID+".request", t.RowAxis, t.Rows, t.Type, false)
		add(t.ID, t.Data, t.Rows*t.Cols, t.Type, false)
		axisInfo[t.ID] = Axis{
			X: t.ID + ".temperature", Y: t.ID + ".request", Z: t.ID,
			XDescription: "temperature, " + t.ColUnit, YDescription: "request", ZDescription: t.Name + ", mA",
		}
	}
	scalar := func(s rdcmScalar, suffix string, addr uint32) {
		name := s.Name
		if name == "" {
			name = fmt.Sprintf("C%04X", s.Addr)
		}
		name += suffix
		add(name, addr, 1, rdcmScalarType(s.Size), false)
		if s.Description != "" {
			axisInfo[name] = Axis{Z: name, ZDescription: s.Description}
		}
	}
	for _, s := range defs.Scalars {
		scalar(s, "", s.Addr)
	}
	for _, s := range defs.VariantScalars {
		for v := range defs.Variants {
			scalar(s, fmt.Sprintf("_v%d", v), s.Addr+uint32(v*s.Size))
		}
	}
	return symbols, axisInfo, reversed
}

func rdcmTypeSize(t string) int {
	switch t {
	case "u8", "s8":
		return 1
	case "u32", "s32":
		return 4
	}
	return 2
}

func rdcmScalarType(size int) string {
	if size == 1 {
		return "u8"
	}
	return "u16"
}

func rdcmSymbol(image []byte, name string, number int, addr uint32, count int, typ string, rev bool) *Symbol {
	size := rdcmTypeSize(typ)
	var flags uint8
	switch size {
	case 1:
		flags = CHAR
	case 4:
		flags = LONG
	}
	if strings.HasPrefix(typ, "s") {
		flags |= SIGNED
	}
	s := &Symbol{
		Name:             name,
		Number:           number,
		Address:          addr,
		Length:           uint16(count * size),
		Type:             flags,
		Correctionfactor: 1,
	}
	b := swapWords(image[addr:addr+uint32(count*size)], size)
	if rev {
		b = reverseValues(b, size)
	}
	s.SetData(b)
	return s
}

// reverseValues returns b with its size-byte values in the opposite order.
func reverseValues(b []byte, size int) []byte {
	out := make([]byte, len(b))
	for i := 0; i+size <= len(b); i += size {
		copy(out[len(b)-i-size:], b[i:i+size])
	}
	return out
}

// swapWords returns b with every size-byte value reversed: little endian image
// to big endian symbol and back.
func swapWords(b []byte, size int) []byte {
	out := make([]byte, len(b))
	for i := 0; i+size <= len(b); i += size {
		for k := range size {
			out[i+k] = b[i+size-1-k]
		}
	}
	return out
}

func (f *RDCMFile) Version() string {
	return f.part
}

func (f *RDCMFile) Byte() ([]byte, error) {
	f.writeBack()
	if f.module {
		return f.moduleBytes(), nil
	}
	out := make([]byte, len(f.image))
	copy(out, f.image)
	return out, nil
}

func (f *RDCMFile) Save(filename string) error {
	b, err := f.Byte()
	if err != nil {
		return err
	}
	return os.WriteFile(filename, b, 0644)
}

// writeBack stores every symbol in the image and sets both checksums: the
// application sum the boot checks (fixed up through rdcmAppFixup) and the
// module checksum, the first word of the header, which makes the big endian
// word sum of the module file zero.
func (f *RDCMFile) writeBack() {
	for _, s := range f.Symbols() {
		b := s.data
		if f.reversed[s] {
			b = reverseValues(b, s.elemSize())
		}
		copy(f.image[s.Address:], swapWords(b, s.elemSize()))
	}
	binary.LittleEndian.PutUint16(f.image[rdcmAppFixup:], 0)
	var sum uint16
	for a := rdcmAppStart; a < rdcmAppEnd; a += 2 {
		sum += binary.LittleEndian.Uint16(f.image[a:])
	}
	binary.LittleEndian.PutUint16(f.image[rdcmAppFixup:], rdcmAppSum-sum)
	binary.BigEndian.PutUint16(f.image[rdcmHeader:], 0)
	binary.BigEndian.PutUint16(f.image[rdcmHeader:], -beWordSum(f.moduleBytes()))
}

func (f *RDCMFile) moduleBytes() []byte {
	out := make([]byte, 0, rdcmModuleLength(f.ranges))
	for _, r := range f.ranges {
		out = append(out, f.image[r.addr:r.addr+r.length]...)
	}
	return out
}
