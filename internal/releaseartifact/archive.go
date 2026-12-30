package releaseartifact

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexdinesh/arto/internal/appicon"
)

type PayloadFile struct {
	Data []byte
	Mode int64
}

func (a Artifact) Metadata(m Manifest) (name, contents string) {
	if a.Shell == nil {
		return "", ""
	}
	if a.OS == "linux" {
		// The shell's window class is its executable name (GTK program
		// name), which StartupWMClass ties to this entry and its icon.
		return path.Join(path.Dir(a.Shell.Path), m.Desktop.AppID), fmt.Sprintf(
			"[Desktop Entry]\nType=Application\nName=%s\nExec=%s %%u\nIcon=%s\nStartupWMClass=%s\nTerminal=false\nCategories=Office;\nMimeType=x-scheme-handler/%s;\n",
			m.Desktop.Name, path.Base(a.Shell.Path), strings.TrimSuffix(path.Base(a.IconPath(m)), ".png"),
			path.Base(a.Shell.Path), m.Desktop.Scheme,
		)
	}
	base := path.Dir(path.Dir(a.Shell.Path))
	// CFBundle's two OS-defined version fields take numeric components. The
	// distribution version (including the dev suffix) lives in ArtoVersion.
	numericVersion, _, _ := strings.Cut(m.Version, "-")
	return path.Join(base, "Info.plist"), fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key><string>%s</string>
	<key>CFBundleName</key><string>%s</string>
	<key>CFBundleDisplayName</key><string>%s</string>
	<key>CFBundleExecutable</key><string>%s</string>
	<key>CFBundleIconFile</key><string>AppIcon</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>%s</string>
	<key>CFBundleVersion</key><string>%s</string>
	<key>LSMinimumSystemVersion</key><string>%s</string>
	<key>ArtoVersion</key><string>%s</string>
	<key>ArtoCommit</key><string>%s</string>
	<key>ArtoChannel</key><string>%s</string>
	<key>CFBundleURLTypes</key>
	<array><dict>
		<key>CFBundleURLName</key><string>%s</string>
		<key>CFBundleTypeRole</key><string>Viewer</string>
		<key>CFBundleURLSchemes</key><array><string>%s</string></array>
	</dict></array>
</dict>
</plist>
`, m.Desktop.AppID, m.Desktop.Name, m.Desktop.Name, path.Base(a.Shell.Path),
		numericVersion, numericVersion, m.Desktop.MacOSMinimum, m.Version, m.Commit, m.Channel,
		m.Desktop.AppID, m.Desktop.Scheme)
}

// IconPath is the desktop icon's archive member: `<app ID without .desktop>.png` beside the
// Linux shell, Contents/Resources/AppIcon.icns in the macOS bundle. Empty
// for headless archives.
func (a Artifact) IconPath(m Manifest) string {
	if a.Shell == nil {
		return ""
	}
	if a.OS == "linux" {
		return path.Join(path.Dir(a.Shell.Path), strings.TrimSuffix(m.Desktop.AppID, ".desktop")+".png")
	}
	return path.Join(path.Dir(path.Dir(a.Shell.Path)), "Resources", "AppIcon.icns")
}

// Icon returns the desktop icon member and its bytes, rendered from the
// manifest identity (internal/appicon): stable Arto and Arto Dev differ.
func (a Artifact) Icon(m Manifest) (name string, data []byte, err error) {
	name = a.IconPath(m)
	if name == "" {
		return "", nil, nil
	}
	pngData, icns, err := appicon.Desktop(m.Identity)
	if err != nil {
		return "", nil, err
	}
	if a.OS == "linux" {
		return name, pngData, nil
	}
	return name, icns, nil
}

func (a Artifact) NoticesPath() string {
	dir := path.Dir(a.CLI.Path)
	if a.Shell != nil {
		dir = path.Dir(dir)
	}
	return path.Join(dir, noticeName)
}

func (a Artifact) layout(m Manifest) map[string]int64 {
	files := map[string]int64{a.CLI.Path: 0o755, a.NoticesPath(): 0o644}
	if a.Shell != nil {
		files[a.Shell.Path] = 0o755
		file, _ := a.Metadata(m)
		files[file] = 0o644
		files[a.IconPath(m)] = 0o644
	}
	return files
}

func (a Artifact) signaturePath() string {
	if a.OS == "darwin" && a.Kind == "desktop" && strings.HasPrefix(a.CLI.Path, "Arto.app/") {
		return "Arto.app/Contents/_CodeSignature/CodeResources"
	}
	return ""
}

func Hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func WriteArchive(dst string, files map[string]PayloadFile) (err error) {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	dirs := directories(files)
	names := make([]string, 0, len(dirs)+len(files))
	for name := range dirs {
		names = append(names, name)
	}
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		file, regular := files[name]
		h := &tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(file.Data)), Mode: file.Mode, Format: tar.FormatUSTAR}
		if !regular {
			h.Name, h.Typeflag, h.Mode = name+"/", tar.TypeDir, 0o755
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if _, err := tw.Write(file.Data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func directories[T any](files map[string]T) map[string]bool {
	dirs := make(map[string]bool)
	for name := range files {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	return dirs
}

func ArchiveDigest(f *os.File) (int64, string, error) {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, ArchiveLimit+1))
	if err != nil || n > ArchiveLimit {
		return 0, "", fmt.Errorf("cannot hash archive within size limit: %s", f.Name())
	}
	return n, fmt.Sprintf("%x", h.Sum(nil)), nil
}

func readArchive(r io.Reader, layout map[string]int64, signature string) (map[string]PayloadFile, error) {
	// A byte reader lets gzip stop at the end of its first member without
	// silently consuming a second stream.
	input := bufio.NewReader(r)
	gz, err := gzip.NewReader(input)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	gz.Multistream(false)
	tr := tar.NewReader(gz)
	dirs := directories(layout)
	signatureDir, signatureDirSeen := path.Dir(signature), false
	files := make(map[string]PayloadFile)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(h.Name, "/")
		if h.Typeflag == tar.TypeDir && h.Size == 0 && h.Mode == 0o755 {
			if dirs[name] {
				delete(dirs, name)
				continue
			}
			if signature != "" && name == signatureDir && !signatureDirSeen {
				signatureDirSeen = true
				continue
			}
		}
		mode, expected := layout[h.Name]
		if signature != "" && h.Name == signature {
			mode, expected = 0o644, true
		}
		_, duplicate := files[h.Name]
		if !expected || duplicate || h.Typeflag != tar.TypeReg || h.Size < 1 || h.Size > memberLimit || h.Mode != mode {
			return nil, fmt.Errorf("unexpected archive member %q (type %d, mode %o, size %d)", h.Name, h.Typeflag, h.Mode, h.Size)
		}
		data := make([]byte, h.Size)
		if _, err := io.ReadFull(tr, data); err != nil {
			return nil, err
		}
		files[h.Name] = PayloadFile{data, h.Mode}
	}
	required := len(layout)
	_, signed := files[signature]
	if signed {
		required++
	}
	if len(files) != required || len(dirs) != 0 || signed != signatureDirSeen {
		return nil, fmt.Errorf("archive is missing required members")
	}
	// Read through the gzip trailer and reject trailing compressed or tar data.
	if n, err := io.Copy(io.Discard, io.LimitReader(gz, 1)); err != nil || n != 0 {
		return nil, fmt.Errorf("invalid gzip trailer or trailing tar data")
	}
	if _, err := input.ReadByte(); err != io.EOF {
		return nil, fmt.Errorf("trailing data after gzip member")
	}
	return files, nil
}

func unpack(dir string, files map[string]PayloadFile) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("staging directory must be private: %s", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	actual, statErr := f.Stat()
	entries, readErr := f.ReadDir(1)
	_ = f.Close()
	if statErr != nil || !os.SameFile(info, actual) {
		return fmt.Errorf("staging directory changed while opening: %s", dir)
	}
	if readErr != nil && readErr != io.EOF {
		return readErr
	}
	if len(entries) > 0 {
		return fmt.Errorf("staging directory must be empty: %s", dir)
	}
	for name, file := range files {
		dst := filepath.FromSlash(name)
		if err := root.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := writeStagedFile(root, dst, file); err != nil {
			return err
		}
	}
	return nil
}

func writeStagedFile(root *os.Root, name string, file PayloadFile) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(file.Mode))
	if err != nil {
		return err
	}
	_, writeErr := f.Write(file.Data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
