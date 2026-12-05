// Command winres generates the Windows resource objects (.syso) for this app:
// the icon, the version resource and the application manifest.
//
// The manifest must request administrator rights. myclash embeds the core in the
// GUI process, so creating a Wintun adapter needs the administrator token of the
// whole process; an asInvoker binary can never enable TUN.
//
// The objects are generated rather than committed because a .syso is an
// architecture-specific COFF object. A single committed amd64 file is silently
// ignored when Go links an arm64 binary, which is how an arm64 installer shipped
// with no UAC prompt and a permanently disabled TUN.
//
//	go run ./internal/winres -arch amd64,arm64
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	rtManifest  = 24
)

// arch describes the COFF machine and the relocation used for a section-
// relative 32-bit address.
type arch struct {
	machine    uint16
	relocation uint16
	file       string
}

var arches = map[string]arch{
	"amd64": {0x8664, 0x0003, "myclash_windows_amd64.syso"}, // IMAGE_REL_AMD64_ADDR32NB
	"arm64": {0xAA64, 0x0002, "myclash_windows_arm64.syso"}, // IMAGE_REL_ARM64_ADDR32NB
	"386":   {0x014C, 0x0007, "myclash_windows_386.syso"},   // IMAGE_REL_I386_DIR32NB
}

type meta struct {
	Name       string `json:"name"`
	Identifier string `json:"identifier"`
	Version    string `json:"version"`
	Icon       string `json:"icon"`
}

var iconSizes = []int{16, 24, 32, 48, 64, 128, 256}

func main() {
	archFlag := flag.String("arch", "amd64", "comma separated GOARCH values")
	dir := flag.String("dir", ".", "module root")
	flag.Parse()

	m, err := readMeta(*dir)
	if err != nil {
		log.Fatal(err)
	}
	images, err := readIcon(*dir, m.Icon)
	if err != nil {
		log.Fatal(err)
	}
	version, err := parseVersion(m.Version)
	if err != nil {
		log.Fatalf("mygo.json version %q: %v", m.Version, err)
	}

	// type -> id -> data, exactly what the resource directory encodes.
	res := map[uint16]map[uint16][]byte{
		rtVersion:  {1: versionInfo(m, version)},
		rtManifest: {1: manifest(m)},
	}
	res[rtIcon] = map[uint16][]byte{}
	var group bytes.Buffer
	_ = binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(images))})
	for i, img := range images {
		id := uint16(i + 1)
		res[rtIcon][id] = img
		dim := byte(iconSizes[i])
		if iconSizes[i] >= 256 {
			dim = 0
		}
		_, _ = group.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&group, binary.LittleEndian, [2]uint16{1, 32})
		_ = binary.Write(&group, binary.LittleEndian, uint32(len(img)))
		_ = binary.Write(&group, binary.LittleEndian, id)
	}
	res[rtGroupIcon] = map[uint16][]byte{1: group.Bytes()}

	for _, name := range strings.Split(*archFlag, ",") {
		name = strings.TrimSpace(name)
		a, ok := arches[name]
		if !ok {
			log.Fatalf("unsupported arch %q", name)
		}
		obj := object(a, res)
		out := filepath.Join(*dir, a.file)
		if err := os.WriteFile(out, obj, 0o644); err != nil {
			log.Fatal(err)
		}
		log.Printf("wrote %s (%d bytes, version %s, requireAdministrator)", out, len(obj), m.Version)
	}
}

func readMeta(dir string) (meta, error) {
	b, err := os.ReadFile(filepath.Join(dir, "mygo.json"))
	if err != nil {
		return meta{}, err
	}
	var m meta
	if err := json.Unmarshal(b, &m); err != nil {
		return meta{}, fmt.Errorf("mygo.json: %w", err)
	}
	if m.Icon == "" {
		m.Icon = "resources/icon.png"
	}
	return m, nil
}

// readIcon re-encodes the source PNG at the sizes Explorer asks for. Each
// RT_ICON entry is itself a PNG file, which is what modern Windows expects.
func readIcon(dir, rel string) ([][]byte, error) {
	f, err := os.Open(filepath.Join(dir, rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("icon: %w", err)
	}
	var out [][]byte
	for _, size := range iconSizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, resizeNearest(src, size)); err != nil {
			return nil, err
		}
		out = append(out, buf.Bytes())
	}
	return out, nil
}

func resizeNearest(src image.Image, size int) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		sy := b.Min.Y + y*b.Dy()/size
		for x := 0; x < size; x++ {
			sx := b.Min.X + x*b.Dx()/size
			r, g, bl, al := src.At(sx, sy).RGBA()
			i := dst.PixOffset(x, y)
			dst.Pix[i+0] = uint8(r >> 8)
			dst.Pix[i+1] = uint8(g >> 8)
			dst.Pix[i+2] = uint8(bl >> 8)
			dst.Pix[i+3] = uint8(al >> 8)
		}
	}
	return dst
}

func parseVersion(v string) ([4]uint16, error) {
	var out [4]uint16
	v, _, _ = strings.Cut(v, "-")
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 4)
	if len(parts) > 4 {
		return out, fmt.Errorf("too many components")
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 65535 {
			return out, fmt.Errorf("component %q is not a 16-bit number", p)
		}
		out[i] = uint16(n)
	}
	return out, nil
}

func manifest(m meta) []byte {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			return r
		}
		return -1
	}, m.Identifier)
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="%s" version="1.0.0.0" processorArchitecture="*"/>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="requireAdministrator" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
      <activeCodePage xmlns="http://schemas.microsoft.com/SMI/2019/WindowsSettings">UTF-8</activeCodePage>
    </windowsSettings>
  </application>
</assembly>
`, name))
}

// object encodes the resource tree and wraps it in a COFF object. The resource
// data entry offsets are section-relative virtual addresses, so each needs an
// ADDR32NB relocation against the section symbol; the linker fills them in.
func object(a arch, res map[uint16]map[uint16][]byte) []byte {
	types := sortedKeys(res)
	dirSize := func(n int) int { return 16 + 8*n }

	size := dirSize(len(types))
	for _, t := range types {
		size += dirSize(len(res[t])) + len(res[t])*dirSize(1)
	}
	count := 0
	for _, t := range types {
		count += len(res[t])
	}
	dataAt := size + 16*count

	raw := make([]byte, dataAt)
	le := binary.LittleEndian
	le.PutUint16(raw[14:], uint16(len(types))) // NumberOfIdEntries

	var relocs []uint32
	var data bytes.Buffer
	next := dirSize(len(types))
	entry := size
	for i, t := range types {
		le.PutUint32(raw[16+8*i:], uint32(t))
		le.PutUint32(raw[16+8*i+4:], uint32(next)|0x80000000)

		ids := sortedKeys(res[t])
		idDir := next
		le.PutUint16(raw[idDir+14:], uint16(len(ids)))
		next += dirSize(len(ids))
		for j, id := range ids {
			le.PutUint32(raw[idDir+16+8*j:], uint32(id))
			le.PutUint32(raw[idDir+16+8*j+4:], uint32(next)|0x80000000)
			le.PutUint16(raw[next+14:], 1)
			le.PutUint32(raw[next+16:], 0x0409) // language
			le.PutUint32(raw[next+20:], uint32(entry))
			next += dirSize(1)

			for data.Len()%8 != 0 {
				data.WriteByte(0)
			}
			le.PutUint32(raw[entry:], uint32(dataAt+data.Len())) // patched by relocation
			le.PutUint32(raw[entry+4:], uint32(len(res[t][id])))
			relocs = append(relocs, uint32(entry))
			entry += 16
			_, _ = data.Write(res[t][id])
		}
	}
	raw = append(raw, data.Bytes()...)
	for len(raw)%4 != 0 {
		raw = append(raw, 0)
	}

	var out bytes.Buffer
	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(raw)
	symbolsAt := relocAt + 10*len(relocs)

	write := func(v any) { _ = binary.Write(&out, le, v) }
	// COFF file header.
	write(struct {
		Machine, Sections                   uint16
		Time, Symbols, SymbolCount          uint32
		OptionalHeaderSize, Characteristics uint16
	}{a.machine, 1, 0, uint32(symbolsAt), 1, 0, 0})
	// One section: .rsrc, initialized data, read-only.
	write(struct {
		Name                                        [8]byte
		VirtualSize, VirtualAddress, RawSize, RawAt uint32
		RelocAt, LineNumbersAt                      uint32
		Relocs, LineNumbers                         uint16
		Characteristics                             uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(raw)), uint32(rawAt), uint32(relocAt), 0, uint16(len(relocs)), 0, 0x40000040})
	out.Write(raw)
	for _, r := range relocs {
		write(r)         // VirtualAddress
		write(uint32(0)) // SymbolTableIndex: the section symbol
		write(a.relocation)
	}
	// Section symbol, then the mandatory string table (length only).
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	write(uint32(0))        // Value
	write(uint16(1))        // SectionNumber
	write(uint16(0))        // Type
	out.Write([]byte{3, 0}) // IMAGE_SYM_CLASS_STATIC, no aux records
	write(uint32(4))
	return out.Bytes()
}

func sortedKeys[V any](m map[uint16]V) []uint16 {
	keys := make([]uint16, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

type vsBlock struct {
	key   string
	value uint16
	text  string
	kids  []*vsBlock
	bin   []byte
}

func versionInfo(m meta, v [4]uint16) []byte {
	fixed := make([]byte, 52)
	le := binary.LittleEndian
	le.PutUint32(fixed[0:], 0xFEEF04BD)                     // signature
	le.PutUint32(fixed[4:], 0x00010000)                     // struct version
	le.PutUint32(fixed[8:], uint32(v[0])<<16|uint32(v[1]))  // file version MS
	le.PutUint32(fixed[12:], uint32(v[2])<<16|uint32(v[3])) // file version LS
	le.PutUint32(fixed[16:], uint32(v[0])<<16|uint32(v[1]))
	le.PutUint32(fixed[20:], uint32(v[2])<<16|uint32(v[3]))
	le.PutUint32(fixed[24:], 0x3F)       // file flags mask
	le.PutUint32(fixed[32:], 0x00040004) // VOS_NT_WINDOWS32
	le.PutUint32(fixed[36:], 0x00000001) // VFT_APP

	ver := fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3])
	root := &vsBlock{bin: fixed, kids: []*vsBlock{
		{key: "StringFileInfo", kids: []*vsBlock{
			{key: "040904B0", kids: []*vsBlock{
				{key: "CompanyName", text: "zcg"},
				{key: "FileDescription", text: m.Name},
				{key: "FileVersion", text: ver},
				{key: "InternalName", text: m.Name},
				{key: "OriginalFilename", text: m.Name + ".exe"},
				{key: "ProductName", text: m.Name},
				{key: "ProductVersion", text: ver},
			}},
		}},
		{key: "VarFileInfo", kids: []*vsBlock{
			{key: "Translation", value: 0x0409, text: "\x09\x04\xb0\x04"},
		}},
	}}
	var buf bytes.Buffer
	writeVSBlock(&buf, root)
	return buf.Bytes()
}

func writeVSBlock(b *bytes.Buffer, n *vsBlock) {
	start := b.Len()
	b.Write(make([]byte, 8)) // header placeholder
	if n.bin != nil {
		b.Write(n.bin)
	}
	writeUTF16(b, n.key)
	if n.value != 0 {
		b.Write([]byte{byte(n.value), byte(n.value >> 8), 0, 0})
	}
	if n.text != "" {
		writeUTF16(b, n.text)
	}
	for _, k := range n.kids {
		pad4(b)
		writeVSBlock(b, k)
	}
	pad4(b)
	out := b.Bytes()[start:]
	le := binary.LittleEndian
	le.PutUint16(out[0:], uint16(len(out)))
	le.PutUint16(out[2:], uint16((len(out)+3)/4)) // length in words
	le.PutUint16(out[4:], uint16(1))              // wValueLength: text is in words
	le.PutUint16(out[6:], 1)                      // wType: text
	if n.bin != nil {
		le.PutUint16(out[4:], 52) // fixed part is binary and 52 bytes long
		le.PutUint16(out[6:], 0)
	}
}

func writeUTF16(b *bytes.Buffer, s string) {
	for _, r := range s {
		b.Write([]byte{byte(r), byte(r >> 8)})
	}
	b.Write([]byte{0, 0})
}

func pad4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}
