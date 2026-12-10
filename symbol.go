package symbol

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"math"
	"path/filepath"
	"strconv"
)

type Symbol struct {
	data             []byte
	Name             string
	Number           int
	SramOffset       uint32
	Address          uint32
	Length           uint16
	Mask             uint16
	Type             uint8
	ExtendedType     uint8
	Correctionfactor float64
	Unit             string `json:",omitempty"`
}

func Load(filename string, data []byte, printFunc func(string)) (ECUType, FirmwareFile, error) {
	ecuType, err := DetectType(data)
	if err != nil {
		return ECU_UNKNOWN, nil, err
	}

	printFunc(fmt.Sprintf("Loading %s", filepath.Base(filename)))

	switch ecuType {
	case ECU_T5:
		sym, err := NewT5File(
			data,
			WithT5AutoCorrectChecksum(),
			WithT5PrintFunc(printFunc),
		)
		return ECU_T5, sym, err
	case ECU_T7:
		sym, err := NewT7File(data,
			WithT7AutoFixFooter(),
			WithT7PrintFunc(printFunc),
		)
		return ECU_T7, sym, err
	case ECU_T8:
		sym, err := NewT8File(data,
			WithT8AutoCorrectChecksum(),
			WithT8PrintFunc(printFunc),
		)
		return ECU_T8, sym, err
	case ECU_AW55:
		sym, err := NewAW55File(data, printFunc)
		return ECU_AW55, sym, err
	case ECU_RDCM:
		sym, err := NewRDCMFile(data, printFunc)
		return ECU_RDCM, sym, err
	default:
		return -1, nil, fmt.Errorf("unknown file format: %s", filename)
	}
}

func (s *Symbol) SetData(data []byte) error {
	if len(data) != int(s.Length) {
		return fmt.Errorf("Symbol %s expected %d bytes, got %d", s.Name, s.Length, len(data))
	}
	s.data = data
	return nil
}

func (s *Symbol) Read(r io.Reader) error {
	// Reuse the backing buffer across frames; consumers read s.data
	// synchronously before the next Read overwrites it.
	if cap(s.data) < int(s.Length) {
		s.data = make([]byte, s.Length)
	} else {
		s.data = s.data[:s.Length]
	}
	n, err := io.ReadFull(r, s.data)
	if err != nil {
		return err
	}
	if n != int(s.Length) {
		return fmt.Errorf("symbol expected %d bytes, got %d", s.Length, n)
	}
	return nil
}

func (s *Symbol) Bytes() []byte {
	return s.data
}

func (s *Symbol) String() string {
	return fmt.Sprintf("%s #%d @%08X $%06X type: %02X len: %d", s.Name, s.Number, s.Address, s.SramOffset, s.Type, s.Length)
}

func (s *Symbol) CString() string {
	n := -1
	for i, v := range s.data {
		if v == 0 {
			n = i
			break
		}
	}
	// If there was no null byte, convert the whole slice.
	if n == -1 {
		n = len(s.data)
	}
	return string(s.data[:n])
}

func (s *Symbol) StringValue() string {
	var precission int
	switch s.Correctionfactor {
	case 0.1:
		precission = 1
	case 0.01, 0.0078125, 0.0009765625, 0.00390625, 0.004:
		precission = 2
	case 0.001:
		precission = 3
	default:
		precission = 0
	}
	return strconv.FormatFloat(s.Float64(), 'f', precission, 64)
}

func (s *Symbol) Bool() bool {
	return (s.data)[0] == 1
}

func (s *Symbol) Uint8() uint8 {
	return uint8(s.data[0])
}

func (s *Symbol) Int8() int8 {
	return int8(s.data[0])
}

func (s *Symbol) Uint16() uint16 {
	return binary.BigEndian.Uint16(s.data)
}

func (s *Symbol) Int16() int16 {
	return int16(binary.BigEndian.Uint16(s.data))
}

func (s *Symbol) Uint32() uint32 {
	return binary.BigEndian.Uint32(s.data)
}

func (s *Symbol) Int32() int32 {
	return int32(binary.BigEndian.Uint32(s.data))
}

func (s *Symbol) Uint64() uint64 {
	return binary.BigEndian.Uint64(s.data)
}

func (s *Symbol) Int64() int64 {
	return int64(binary.BigEndian.Uint64(s.data))
}

func (s *Symbol) Float64s() []float64 {
	var floats []float64
	for _, v := range s.Ints() {
		floats = append(floats, (float64(v)*s.Correctionfactor)+T5Offsets[s.Name])
	}
	return floats
}

func (s *Symbol) Float64() float64 {
	if len(s.data) != int(s.Length) {
		return -1
	}
	var val int64
	switch s.Length {
	case 1:
		if s.Type&SIGNED != 0 {
			val = int64(int8(s.data[0]))
		} else {
			val = int64(s.data[0])
		}
	case 2:
		if s.Type&SIGNED != 0 {
			val = int64(int16(binary.BigEndian.Uint16(s.data)))
		} else {
			val = int64(binary.BigEndian.Uint16(s.data))
		}
	case 4:
		if s.Type&SIGNED != 0 {
			val = int64(int32(binary.BigEndian.Uint32(s.data)))
		} else {
			val = int64(binary.BigEndian.Uint32(s.data))
		}
	case 8:
		if s.Type&SIGNED != 0 {
			val = int64(binary.BigEndian.Uint64(s.data))
		} else {
			val = int64(binary.BigEndian.Uint64(s.data))
		}
	default:
		return 0.0
	}
	return float64(val) * s.Correctionfactor
}

func (s *Symbol) Float642() float64 {
	switch {
	case s.Length == 1:
		if len(s.data) != 1 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return float64(s.Int8()) * s.Correctionfactor
		}
		return float64(s.Uint8()) * s.Correctionfactor
	case s.Length == 2:
		if len(s.data) != 2 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return float64(s.Int16()) * s.Correctionfactor
		}
		return float64(s.Uint16()) * s.Correctionfactor
	case s.Length == 4:
		if len(s.data) != 4 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return float64(s.Int32()) * s.Correctionfactor
		}
		return float64(s.Uint32()) * s.Correctionfactor
	case s.Length == 8:
		if len(s.data) != 8 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return float64(s.Int64()) * s.Correctionfactor
		}
		return float64(s.Uint64()) * s.Correctionfactor
	default:
		return 0.0
	}
}

func (s *Symbol) Int() int {
	switch s.Length {
	case 1:
		if len(s.data) != 1 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return int(s.Int8())
		}
		return int(s.Uint8())
	case 2:
		if len(s.data) != 2 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return int(s.Int16())
		}
		return int(s.Uint16())
	case 4:
		if len(s.data) != 4 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return int(s.Int32())
		}
		return int(s.Uint32())
	case 8:
		if len(s.data) != 8 {
			return -1
		}
		if s.Type&SIGNED != 0 {
			return int(s.Int64())
		}
		return int(s.Uint64())
	default:
		return 0.0
	}
}

func (s *Symbol) BytesToFloat64s(data []byte) []float64 {
	var floats []float64
	for _, v := range s.BytesToInts(data) {
		floats = append(floats, (float64(v)*s.Correctionfactor)+T5Offsets[s.Name])
	}
	return floats
}

func (s *Symbol) BytesToInts(data []byte) []int {
	signed := s.Type&SIGNED == SIGNED
	char := s.Type&CHAR == CHAR
	long := s.Type&LONG == LONG
	var ints []int
	r := bytes.NewReader(data)
	switch {
	case signed && char:
		// log.Println("int8")
		x := make([]int8, s.Length)
		if err := binary.Read(r, binary.BigEndian, &x); err != nil {
			log.Println(err)
		}
		for _, v := range x {
			ints = append(ints, int(v))
		}
	case !signed && char:
		// log.Println("uint8")
		x := make([]uint8, s.Length)
		if err := binary.Read(r, binary.BigEndian, &x); err != nil {
			log.Println(err)
		}
		for _, v := range x {
			ints = append(ints, int(v))
		}
	case signed && !char && !long:
		// log.Println("int16")
		x := make([]int16, s.Length/2)
		if err := binary.Read(r, binary.BigEndian, &x); err != nil {
			log.Println(err)
		}
		for _, v := range x {
			ints = append(ints, int(v))
		}
	case !signed && !char && !long:
		// log.Println("uint16")
		x := make([]uint16, s.Length/2)
		if err := binary.Read(r, binary.BigEndian, &x); err != nil {
			log.Println(err)
		}
		for _, v := range x {
			ints = append(ints, int(v))
		}
	case signed && !char && long:
		// log.Println("int32")
		x := make([]uint32, s.Length/4)
		if err := binary.Read(r, binary.BigEndian, &x); err != nil {
			log.Println(err)
		}
		for _, v := range x {
			ints = append(ints, int(v))
		}
	case !signed && !char && long:
		// log.Println("uint32")
		x := make([]uint32, s.Length/4)
		if err := binary.Read(r, binary.BigEndian, &x); err != nil {
			log.Println(err)
		}
		for _, v := range x {
			ints = append(ints, int(v))
		}
	default:
		// log.Println("uint16")
		x := make([]uint16, s.Length/2)
		if err := binary.Read(r, binary.BigEndian, &x); err != nil {
			log.Println(err)
		}
		for _, v := range x {
			ints = append(ints, int(v))
		}
	}
	return ints
}

// elemSize is how many bytes Ints reads per value for the symbol's type.
func (s *Symbol) elemSize() int {
	switch {
	case s.Type&CHAR != 0 && s.Type&LONG == 0:
		return 1
	case s.Type&LONG != 0 && s.Type&CHAR == 0:
		return 4
	}
	return 2
}

// valueRange is the range of the raw values Ints reads for the symbol's type.
func (s *Symbol) valueRange() (lo, hi int) {
	signed := s.Type&SIGNED == SIGNED
	char := s.Type&CHAR == CHAR
	long := s.Type&LONG == LONG
	bits := 16
	switch {
	case char && long:
		signed = true // Ints reads these as int16
	case char:
		bits = 8
	case long:
		bits = 32
	}
	if signed {
		return -1 << (bits - 1), 1<<(bits-1) - 1
	}
	return 0, 1<<bits - 1
}

// EncodeInt encodes a raw value, clamped to what the symbol's type holds.
func (s *Symbol) EncodeInt(input int) []byte {
	lo, hi := s.valueRange()
	input = min(max(input, lo), hi)
	char := s.Type&CHAR == CHAR
	long := s.Type&LONG == LONG
	switch {
	case char && !long:
		return []byte{byte(input)}
	case long && !char:
		return []byte{byte(input >> 24), byte(input >> 16), byte(input >> 8), byte(input)}
	default:
		return []byte{byte(input >> 8), byte(input)}
	}
}

// EncodeFloat64 encodes a scaled value, clamped to what the symbol's type
// holds.
func (s *Symbol) EncodeFloat64(v float64) []byte {
	lo, hi := s.valueRange()
	raw := math.Round((v - T5Offsets[s.Name]) / s.Correctionfactor)
	return s.EncodeInt(int(min(max(raw, float64(lo)), float64(hi))))
}

func (s *Symbol) EncodeInts(input []int) []byte {
	buf := bytes.NewBuffer(nil)
	for _, v := range input {
		buf.Write(s.EncodeInt(v))
	}
	return buf.Bytes()
}

func (s *Symbol) EncodeFloat64s(input []float64) []byte {
	buf := bytes.NewBuffer(nil)
	for _, value := range input {
		buf.Write(s.EncodeFloat64(value))
	}
	return buf.Bytes()
}

func (s *Symbol) Ints() []int {
	signed := s.Type&SIGNED == SIGNED
	// konst := s.Type&KONST == KONST
	char := s.Type&CHAR == CHAR
	long := s.Type&LONG == LONG
	// log.Printf("Ints From Data %s signed: %t konst: %t char: %t long: %t len: %d: type %X", s.Name, signed, konst, char, long, s.Length, s.Type)

	switch {
	case char && !signed:
		// log.Println("uint8")
		return s.Uint8s()
	case char && signed:
		// log.Println("int8")
		return s.Int8s()
	case !char && !long && !signed:
		// log.Println("uint16")
		return s.Uint16s()
	case !char && !long && signed:
		// log.Println("int16")
		return s.Int16s()
	case !char && long && !signed:
		// log.Println("uint32")
		return s.Uint32s()
	case !char && long && signed:
		// log.Println("int32")
		return s.Int32s()
	}
	// log.Println("xint16")
	return s.Int16s()
}

func (s *Symbol) Int8s() []int {
	values := make([]int, 0, len(s.data))
	for _, b := range s.data {
		values = append(values, int(int8(b)))
	}
	return values
}

func (s *Symbol) Uint8s() []int {
	values := make([]int, 0, len(s.data))
	for _, b := range s.data {
		values = append(values, int(uint8(b)))
	}
	return values
}

func (s *Symbol) Uint16s() []int {
	if len(s.data)%2 != 0 {
		log.Panicf("data length is not even: %d", len(s.data))
	}
	values := make([]int, 0, len(s.data)/2)
	for i := 0; i < len(s.data); i += 2 {
		value := binary.BigEndian.Uint16((s.data)[i : i+2])
		values = append(values, int(value))
	}
	return values
}

func (s *Symbol) Int16s() []int {
	if len(s.data)%2 != 0 {
		log.Panicf("data length is not even: %d", len(s.data))
	}
	values := make([]int, 0, len(s.data)/2)
	for i := 0; i < len(s.data); i += 2 {
		value := int16(binary.BigEndian.Uint16((s.data)[i : i+2]))
		values = append(values, int(value))
	}
	return values
}

func (s *Symbol) Uint32s() []int {
	if len(s.data)%4 != 0 {
		log.Panicf("data length is not even: %d", len(s.data))
	}
	values := make([]int, 0, len(s.data)/4)
	for i := 0; i < len(s.data); i += 4 {
		value := binary.BigEndian.Uint32(s.data[i : i+4])
		values = append(values, int(value))
	}
	return values
}

func (s *Symbol) Int32s() []int {
	if len(s.data)%4 != 0 {
		log.Panicf("data length is not even: %d", len(s.data))
	}
	values := make([]int, 0, len(s.data)/4)
	for i := 0; i < len(s.data); i += 4 {
		value := int32(binary.BigEndian.Uint32((s.data)[i : i+4]))
		values = append(values, int(value))
	}
	return values
}
