package releaseartifact

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	fatAlign = 14
	module   = "github.com/flexdinesh/arto"
)

var darwinArches = [...]string{"amd64", "arm64"}

func Universal(thin map[string][]byte) ([]byte, error) {
	const page = 1 << fatAlign
	header := make([]byte, 8+20*len(darwinArches))
	binary.BigEndian.PutUint32(header, macho.MagicFat)
	binary.BigEndian.PutUint32(header[4:], uint32(len(darwinArches)))
	var out bytes.Buffer
	out.Write(header)
	for _, arch := range darwinArches {
		data := thin[arch]
		if len(data) < 12 || binary.LittleEndian.Uint32(data) != macho.Magic64 || len(data) > memberLimit/2 {
			return nil, fmt.Errorf("invalid darwin-%s executable", arch)
		}
		padding := -out.Len() & (page - 1)
		out.Write(make([]byte, padding))
		out.Write(data)
	}
	offset := uint32(page)
	for i, arch := range darwinArches {
		data := thin[arch]
		row := header[8+20*i:]
		for j, field := range []uint32{
			binary.LittleEndian.Uint32(data[4:]), binary.LittleEndian.Uint32(data[8:]),
			offset, uint32(len(data)), fatAlign,
		} {
			binary.BigEndian.PutUint32(row[j*4:], field)
		}
		offset = (offset + uint32(len(data)) + page - 1) &^ (page - 1)
	}
	copy(out.Bytes(), header)
	return out.Bytes(), nil
}

func slices(data []byte, t Target) (map[string][]byte, error) {
	if t.Arch != "universal" {
		return map[string][]byte{t.Arch: data}, nil
	}
	if len(data) < 48 || binary.BigEndian.Uint32(data[:4]) != macho.MagicFat || binary.BigEndian.Uint32(data[4:8]) != 2 {
		return nil, fmt.Errorf("expected a two-slice universal Mach-O")
	}
	fat, err := macho.NewFatFile(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	thin := make(map[string][]byte)
	end := int64(48)
	for i, entry := range fat.Arches {
		arch := darwinArches[i]
		offset := int64(entry.Offset)
		next := offset + int64(entry.Size)
		if entry.Cpu != machCPU(arch) || entry.Cpu != entry.File.Cpu || entry.SubCpu != entry.File.SubCpu ||
			entry.Align != fatAlign || offset < end || offset%(1<<fatAlign) != 0 || next > int64(len(data)) {
			return nil, fmt.Errorf("invalid %s universal Mach-O slice", arch)
		}
		thin[arch] = data[offset:next]
		end = next
	}
	if end != int64(len(data)) {
		return nil, fmt.Errorf("trailing data after universal Mach-O slices")
	}
	return thin, nil
}

func machCPU(arch string) macho.Cpu {
	if arch == "amd64" {
		return macho.CpuAmd64
	}
	return macho.CpuArm64
}

func InspectBinary(data []byte, t Target, kind string, m Manifest) (*buildinfo.BuildInfo, error) {
	r := bytes.NewReader(data)
	info, err := buildinfo.Read(r)
	if err != nil {
		return nil, err
	}
	settings := make(map[string]string)
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	wantPath := module + "/cmd/arto"
	if kind == "desktop" {
		wantPath = module + "/desktop/app"
	}
	if info.Path != wantPath || settings["GOOS"] != t.OS || settings["GOARCH"] != t.Arch || settings["CGO_ENABLED"] != "0" {
		return nil, fmt.Errorf("expected %s for %s with CGO disabled", wantPath, t)
	}
	if err := inspectExecutable(r, t, kind, m.Stamp(kind, t)); err != nil {
		return nil, err
	}
	return info, nil
}

func inspectExecutable(r *bytes.Reader, t Target, kind, stamp string) error {
	if t.OS == "linux" {
		f, err := elf.NewFile(r)
		if err != nil {
			return err
		}
		cpu := elf.EM_X86_64
		if t.Arch == "arm64" {
			cpu = elf.EM_AARCH64
		}
		if f.Machine != cpu || f.Class != elf.ELFCLASS64 || f.Type != elf.ET_EXEC {
			return fmt.Errorf("expected a 64-bit %s ELF executable", t.Arch)
		}
		if kind == "cli" {
			for _, p := range f.Progs {
				if p.Type == elf.PT_INTERP || p.Type == elf.PT_DYNAMIC {
					return fmt.Errorf("headless Linux binary is dynamically linked")
				}
			}
		}
		s := f.Section(".note.go.buildid")
		if s == nil || s.Size > 512 {
			return fmt.Errorf("missing Go build ID note")
		}
		note, err := s.Data()
		if err != nil {
			return err
		}
		if len(note) < 16 || !bytes.Equal(note[12:16], []byte("Go\x00\x00")) ||
			f.ByteOrder.Uint32(note[0:4]) != 4 || f.ByteOrder.Uint32(note[4:8]) != uint32(len(stamp)) ||
			f.ByteOrder.Uint32(note[8:12]) != 4 || len(note) < 16+len(stamp) ||
			string(note[16:16+len(stamp)]) != stamp {
			return fmt.Errorf("build ID does not match %q", stamp)
		}
		return nil
	}

	f, err := macho.NewFile(r)
	if err != nil {
		return err
	}
	if f.Cpu != machCPU(t.Arch) || f.Magic != macho.Magic64 || f.Type != macho.TypeExec {
		return fmt.Errorf("expected a 64-bit %s Mach-O executable", t.Arch)
	}
	var minimum uint32
	for _, load := range f.Loads {
		raw := load.Raw()
		if len(raw) >= 24 && f.ByteOrder.Uint32(raw) == 0x32 && f.ByteOrder.Uint32(raw[8:]) == 1 {
			// LC_BUILD_VERSION for macOS. Match the claimed minimum OS.
			minimum = f.ByteOrder.Uint32(raw[12:])
		}
	}
	if minimum != macosMajor<<16 {
		return fmt.Errorf("expected Mach-O minimum macOS %d.0, got %d.%d", macosMajor, minimum>>16, (minimum>>8)&255)
	}
	if kind == "cli" {
		libraries, err := f.ImportedLibraries()
		if err != nil {
			return err
		}
		for _, library := range libraries {
			if !strings.HasPrefix(library, "/usr/lib/") &&
				!strings.HasPrefix(library, "/System/Library/Frameworks/CoreFoundation.framework/") &&
				!strings.HasPrefix(library, "/System/Library/Frameworks/Security.framework/") {
				return fmt.Errorf("unexpected headless library %s", library)
			}
		}
	}
	s := f.Section("__text")
	if s == nil {
		return fmt.Errorf("missing Mach-O text section")
	}
	data, err := io.ReadAll(io.LimitReader(s.Open(), 32<<10))
	if err != nil {
		return err
	}
	if !bytes.Contains(data, []byte("\xff Go build ID: "+strconv.Quote(stamp)+"\n \xff")) {
		return fmt.Errorf("build ID does not match %q", stamp)
	}
	return nil
}
