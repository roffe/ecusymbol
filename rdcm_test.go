package symbol

import (
	"bytes"
	"encoding/binary"
	"os"
	"slices"
	"testing"
)

var rdcmTestFiles = []string{
	"/home/roffe/devel/XWD/firmware/sps/saab/ecu9304_12827612_20101222/01_12827612_m9303.AA",
	"/home/roffe/devel/XWD/images/saab_ecu9304_12827612_20101222.bin",
}

func loadRDCM(t *testing.T, path string) ([]byte, *RDCMFile) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skip(err)
	}
	ecu, fw, err := Load(path, data, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if ecu != ECU_RDCM {
		t.Fatalf("detected %s, want RDCM", ecu)
	}
	return data, fw.(*RDCMFile)
}

func TestRDCMRead(t *testing.T) {
	for _, path := range rdcmTestFiles {
		_, f := loadRDCM(t, path)
		if f.Version() != "12827612AA" {
			t.Fatalf("version %q", f.Version())
		}
		for name, want := range map[string][]int{
			"ClutchRefCal.AccelTrqShare_v0.x": {-32768, -3, 0, 3, 6, 14, 28, 80, 32767},
			"ELSDSlipCal.LRDiffAllowSpd":      {51, 51, 2048, 2560},
			"CoilCurrentClutch.request":       {0, 195, 391, 977, 1953, 2930, 3906, 4883, 5859},
		} {
			if got := f.GetByName(name).Ints(); !slices.Equal(got, want) {
				t.Fatalf("%s = %v, want %v", name, got, want)
			}
		}
		if got := f.GetByName("CoilCurrentClutch").Ints()[:7]; !slices.Equal(got, []int{490, 495, 507, 510, 507, 504, 500}) {
			t.Fatalf("CoilCurrentClutch row 0 = %v", got)
		}
		ax := GetInfo(ECU_RDCM, "CoilCurrentClutch")
		x, y, z, _, _, _, err := f.GetXYZ(ax.X, ax.Y, ax.Z)
		if err != nil || len(x)*len(y) != len(z) {
			t.Fatalf("CoilCurrentClutch %dx%d, %d values, %v", len(x), len(y), len(z), err)
		}
		curves := 0
		for _, s := range f.Symbols() {
			if f.GetByName(s.Name) != s {
				t.Errorf("symbol name %s used twice", s.Name)
			}
			ax := GetInfo(ECU_RDCM, s.Name)
			if ax.X == "" || ax.Y != "" {
				continue
			}
			curves++
			if x := f.GetByName(ax.X).Ints(); !slices.IsSorted(x) {
				t.Errorf("%s axis %v does not ascend", s.Name, x)
			}
		}
		if curves != 162 {
			t.Fatalf("%d curves, want 162 (91 definitions, 71 of them with two variant rows)", curves)
		}
	}
}

func TestRDCMSaveUnchanged(t *testing.T) {
	for _, path := range rdcmTestFiles {
		data, f := loadRDCM(t, path)
		out, err := f.Byte()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out, data) {
			t.Fatalf("%s: unchanged save differs", path)
		}
	}
}

func TestRDCMSaveEdited(t *testing.T) {
	for _, path := range rdcmTestFiles {
		data, f := loadRDCM(t, path)
		edit := func(name string, i, delta int) int {
			s := f.GetByName(name)
			v := s.Ints()
			v[i] += delta
			if err := s.SetData(s.EncodeInts(v)); err != nil {
				t.Fatal(err)
			}
			return v[i]
		}
		curve := edit("ClutchRefCal.AccelTrqShare_v0", 2, 10)
		table := edit("CoilCurrentClutch", 0, 1)
		out, err := f.Byte()
		if err != nil {
			t.Fatal(err)
		}

		r, err := NewRDCMFile(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		g := r.(*RDCMFile)
		if beWordSum(g.moduleBytes()) != 0 {
			t.Fatal("module checksum")
		}
		var sum uint16
		for a := rdcmAppStart; a < rdcmAppEnd; a += 2 {
			sum += binary.LittleEndian.Uint16(g.image[a:])
		}
		if sum != rdcmAppSum {
			t.Fatalf("application sum %04X", sum)
		}
		if v := g.GetByName("ClutchRefCal.AccelTrqShare_v0").Ints()[2]; v != curve {
			t.Fatalf("ClutchRefCal.AccelTrqShare_v0[2] = %d after reload, want %d", v, curve)
		}
		if v := g.GetByName("CoilCurrentClutch").Ints()[0]; v != table {
			t.Fatalf("CoilCurrentClutch[0] = %d after reload, want %d", v, table)
		}

		changed := 0
		for i := range out {
			if out[i] != data[i] {
				changed++
			}
		}
		if changed > 2+2+2+2 {
			t.Fatalf("%d bytes changed, want only the two values and the two checksum words", changed)
		}
	}
}
