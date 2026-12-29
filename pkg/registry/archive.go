package registry

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ExtractedFile describes one file safely unpacked into staging.
type ExtractedFile struct {
	RelPath    string
	SHA256     string
	Size       int64
	Executable bool
}

// PackOptions controls deterministic .tar.gz archive packing.
type PackOptions struct {
	Prefix         string
	Excludes       []string
	ValidateLayout bool // when true, enforces IsAllowedPackageInstallPath on every entry before packing
}

// PackDeterministicTarGz builds a 100% byte-for-byte reproducible .tar.gz from srcDir
// (mtime=0, uid=gid=0, sorted lexical paths, zero gzip header timestamp).
func PackDeterministicTarGz(srcDir, dstPath string) (string, int64, error) {
	return PackDeterministicTarGzWithOptions(srcDir, dstPath, PackOptions{})
}

// PackDeterministicTarGzWithPrefix packs srcDir into a deterministic .tar.gz, optionally prepending
// a normalized path prefix (e.g. "scripts") to every entry so archives match ~~/ root layout.
func PackDeterministicTarGzWithPrefix(srcDir, dstPath, prefix string) (string, int64, error) {
	return PackDeterministicTarGzWithOptions(srcDir, dstPath, PackOptions{Prefix: prefix})
}

// LoadIgnoreFile reads optional `.mpvhubignore` from srcDir (newline-separated glob patterns;
// blank lines and `#` comments ignored; trailing slashes stripped for directory matching).
func LoadIgnoreFile(srcDir string) []string {
	raw, err := os.ReadFile(filepath.Join(srcDir, ".mpvhubignore")) //nolint:gosec // G304: reads fixed .mpvhubignore inside caller-provided package source dir
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		s = strings.TrimSuffix(filepath.ToSlash(s), "/")
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// MatchesExcludePattern checks whether a slash-normalized relative path matches any exclude glob pattern.
func MatchesExcludePattern(rel string, patterns []string) bool {
	base := path.Base(rel)
	for _, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if ok, _ := path.Match(pat, rel); ok {
			return true
		}
		if ok, _ := path.Match(pat, base); ok {
			return true
		}
		for _, seg := range strings.Split(rel, "/") {
			if ok, _ := path.Match(pat, seg); ok {
				return true
			}
		}
	}
	return false
}

func collectPackRelPaths(srcDir, cleanPrefix string, opts PackOptions) ([]string, error) {
	var rels []string
	err := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == srcDir {
			return nil
		}
		rel, rerr := filepath.Rel(srcDir, p)
		if rerr != nil {
			return rerr
		}
		slashRel := filepath.ToSlash(rel)
		if MatchesExcludePattern(slashRel, opts.Excludes) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in package source: %s", p)
		}
		if d.IsDir() {
			return nil
		}
		entryName := slashRel
		if cleanPrefix != "" {
			entryName = cleanPrefix + "/" + slashRel
		}
		if opts.ValidateLayout && !IsAllowedPackageInstallPath(entryName) {
			return fmt.Errorf("archive entry %q is outside allowed package layout (scripts/, script-opts/, script-modules/, shaders/, fonts/, or top-level LICENSE/README); use --prefix or --exclude", entryName)
		}
		rels = append(rels, slashRel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(rels)
	return rels, nil
}

func writeDeterministicTarEntry(tw *tar.Writer, srcDir, rel, cleanPrefix string) error {
	full := filepath.Join(srcDir, filepath.FromSlash(rel))
	raw, err := os.ReadFile(full) //nolint:gosec // G304: file path collected via WalkDir under srcDir
	if err != nil {
		return err
	}
	st, err := os.Stat(full)
	if err != nil {
		return err
	}
	mode := int64(0o644)
	if st.Mode()&0o111 != 0 {
		mode = 0o755
	}
	entryName := rel
	if cleanPrefix != "" {
		entryName = cleanPrefix + "/" + rel
	}
	hdr := &tar.Header{
		Name:     entryName,
		Mode:     mode,
		Size:     int64(len(raw)),
		ModTime:  time.Unix(0, 0).UTC(),
		Typeflag: tar.TypeReg,
		Uid:      0,
		Gid:      0,
		Uname:    "",
		Gname:    "",
		Format:   tar.FormatPAX,
	}
	if err = tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = tw.Write(raw)
	return err
}

// PackDeterministicTarGzWithOptions packs srcDir with optional prefix, exclude globs, and layout allowlist validation.
func PackDeterministicTarGzWithOptions(srcDir, dstPath string, opts PackOptions) (string, int64, error) {
	cleanPrefix := strings.Trim(filepath.ToSlash(strings.TrimSpace(opts.Prefix)), "/")
	if strings.Contains(cleanPrefix, "..") {
		return "", 0, fmt.Errorf("invalid archive prefix %q", opts.Prefix)
	}
	rels, err := collectPackRelPaths(srcDir, cleanPrefix, opts)
	if err != nil {
		return "", 0, err
	}

	if err = os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return "", 0, err
	}
	outFile, err := os.Create(dstPath) //nolint:gosec // G304: caller-specified output archive path
	if err != nil {
		return "", 0, err
	}
	hasher := sha256.New()
	mw := io.MultiWriter(outFile, hasher)

	gzw, err := gzip.NewWriterLevel(mw, gzip.BestCompression)
	if err != nil {
		_ = outFile.Close()
		return "", 0, err
	}
	gzw.ModTime = time.Unix(0, 0).UTC()
	gzw.OS = 255
	tw := tar.NewWriter(gzw)

	for _, rel := range rels {
		if werr := writeDeterministicTarEntry(tw, srcDir, rel, cleanPrefix); werr != nil {
			_ = tw.Close()
			_ = gzw.Close()
			_ = outFile.Close()
			return "", 0, werr
		}
	}
	if err = tw.Close(); err != nil {
		_ = gzw.Close()
		_ = outFile.Close()
		return "", 0, err
	}
	if err = gzw.Close(); err != nil {
		_ = outFile.Close()
		return "", 0, err
	}
	st, err := outFile.Stat()
	if err != nil {
		_ = outFile.Close()
		return "", 0, err
	}
	if err = outFile.Close(); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), st.Size(), nil
}

// HashFileSHA256 returns the lowercase hex SHA-256 digest of a file.
func HashFileSHA256(p string) (string, error) {
	f, err := os.Open(p) //nolint:gosec // G304: hashes caller-specified archive or installed file path
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var windowsReservedDeviceNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func sanitizeArchiveRelPath(rawName string) (string, error) {
	if rawName == "" {
		return "", errors.New("empty archive entry path")
	}
	if hasControlChar(rawName) {
		return "", fmt.Errorf("archive control characters blocked: %q", rawName)
	}
	s := strings.ReplaceAll(rawName, "\\", "/")
	if strings.HasPrefix(s, "/") {
		return "", fmt.Errorf("archive path-traversal blocked (absolute path): %q", rawName)
	}
	if strings.ContainsRune(s, ':') {
		return "", fmt.Errorf("archive NTFS ADS or drive path blocked: %q", rawName)
	}
	trimmed := strings.TrimRight(s, "/")
	if trimmed == "" {
		return "", errors.New("empty archive entry path")
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("archive Zip-Slip blocked: %q", rawName)
		}
		if seg == "" || seg == "." {
			continue
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return "", fmt.Errorf("archive trailing dot or space segment blocked: %q", rawName)
		}
		base := seg
		if dot := strings.IndexByte(base, '.'); dot >= 0 {
			base = base[:dot]
		}
		if windowsReservedDeviceNames[strings.ToUpper(strings.TrimRight(base, " "))] {
			return "", fmt.Errorf("archive Windows reserved device name blocked: %q", rawName)
		}
	}
	clean := path.Clean(s)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("archive Zip-Slip blocked: %q", rawName)
	}
	return clean, nil
}

// VerifyAndExtract verifies archive SHA-256 first, then unpacks safely into destDir with
// Zip-Slip, symlink/hardlink/device rejection, entry/byte caps, and explicit executable whitelist.
func VerifyAndExtract(archivePath, expectedSHA256, format, destDir string, explicitExecutables []string) ([]ExtractedFile, error) {
	if strings.TrimSpace(expectedSHA256) == "" {
		return nil, errors.New("missing expected archive sha256")
	}
	gotHash, err := HashFileSHA256(archivePath)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(gotHash, strings.TrimSpace(expectedSHA256)) {
		return nil, fmt.Errorf("archive sha256 mismatch: got %s want %s", gotHash, expectedSHA256)
	}

	execSet := make(map[string]bool, len(explicitExecutables))
	for _, e := range explicitExecutables {
		execSet[filepath.ToSlash(filepath.Clean(strings.TrimSpace(e)))] = true
	}

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return nil, err
	}
	fmtLow := strings.ToLower(strings.TrimSpace(format))
	if fmtLow == "" {
		if strings.HasSuffix(strings.ToLower(archivePath), ".zip") {
			fmtLow = "zip"
		} else {
			fmtLow = "tar.gz"
		}
	}
	switch fmtLow {
	case "tar.gz", "tgz":
		return extractTarGz(archivePath, destDir, execSet)
	case "zip":
		return extractZip(archivePath, destDir, execSet)
	default:
		return nil, fmt.Errorf("unsupported archive format %q", format)
	}
}

func extractTarGz(archivePath, destDir string, execSet map[string]bool) ([]ExtractedFile, error) {
	f, err := os.Open(archivePath) //nolint:gosec // G304: opens SHA-256 verified archive path
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gzr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gzr.Close() }()
	tr := tar.NewReader(gzr)

	var out []ExtractedFile
	var totalBytes int64
	seen := make(map[string]bool)
	entries := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		entries++
		if entries > MaxArchiveEntries {
			return nil, fmt.Errorf("archive exceeds max entry limit (%d)", MaxArchiveEntries)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if hdr.Name == "." || hdr.Name == "./" || hdr.Name == ".\\" {
				continue
			}
			if _, serr := sanitizeArchiveRelPath(hdr.Name); serr != nil {
				return nil, serr
			}
			continue
		case tar.TypeSymlink, tar.TypeLink, tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			return nil, fmt.Errorf("archive entry %q rejected (disallowed link/device type %d)", hdr.Name, hdr.Typeflag)
		case tar.TypeReg:
		default:
			continue
		}

		rel, err := sanitizeArchiveRelPath(hdr.Name)
		if err != nil {
			return nil, err
		}
		lowRel := strings.ToLower(rel)
		if seen[lowRel] {
			return nil, fmt.Errorf("duplicate archive entry blocked (archive shadowing): %q", rel)
		}
		seen[lowRel] = true
		if hdr.Size < 0 || hdr.Size > MaxArchiveUnpackedBytes-totalBytes {
			return nil, fmt.Errorf("archive unpacked size exceeds limit (%d bytes)", MaxArchiveUnpackedBytes)
		}
		ef, err := writeSafeExtractedFile(destDir, rel, io.LimitReader(tr, MaxArchiveUnpackedBytes-totalBytes+1), execSet[rel])
		if err != nil {
			return nil, err
		}
		totalBytes += ef.Size
		if totalBytes > MaxArchiveUnpackedBytes {
			return nil, fmt.Errorf("archive unpacked size exceeds limit (%d bytes)", MaxArchiveUnpackedBytes)
		}
		out = append(out, ef)
	}
	return out, nil
}

func extractZip(archivePath, destDir string, execSet map[string]bool) ([]ExtractedFile, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) > MaxArchiveEntries {
		return nil, fmt.Errorf("zip archive exceeds max entry limit (%d)", MaxArchiveEntries)
	}

	var out []ExtractedFile
	var totalBytes int64
	seen := make(map[string]bool)
	for _, zf := range zr.File {
		mode := zf.Mode()
		if mode&(os.ModeSymlink|os.ModeDevice|os.ModeCharDevice|os.ModeNamedPipe|os.ModeSocket) != 0 {
			return nil, fmt.Errorf("zip entry %q rejected (disallowed special file mode %v)", zf.Name, mode)
		}
		if zf.FileInfo().IsDir() {
			if zf.Name == "." || zf.Name == "./" || zf.Name == ".\\" {
				continue
			}
			if _, err := sanitizeArchiveRelPath(zf.Name); err != nil {
				return nil, err
			}
			continue
		}
		rel, err := sanitizeArchiveRelPath(zf.Name)
		if err != nil {
			return nil, err
		}
		lowRel := strings.ToLower(rel)
		if seen[lowRel] {
			return nil, fmt.Errorf("duplicate zip entry blocked (archive shadowing): %q", rel)
		}
		seen[lowRel] = true
		rc, err := zf.Open()
		if err != nil {
			return nil, err
		}
		ef, werr := writeSafeExtractedFile(destDir, rel, io.LimitReader(rc, MaxArchiveUnpackedBytes-totalBytes+1), execSet[rel])
		_ = rc.Close()
		if werr != nil {
			return nil, werr
		}
		totalBytes += ef.Size
		if totalBytes > MaxArchiveUnpackedBytes {
			return nil, fmt.Errorf("zip unpacked size exceeds limit (%d bytes)", MaxArchiveUnpackedBytes)
		}
		out = append(out, ef)
	}
	return out, nil
}

func writeSafeExtractedFile(destDir, rel string, r io.Reader, isExec bool) (ExtractedFile, error) {
	dst := filepath.Clean(filepath.Join(destDir, filepath.FromSlash(rel)))
	relCheck, err := filepath.Rel(destDir, dst)
	if err != nil || strings.HasPrefix(relCheck, "..") || filepath.IsAbs(relCheck) {
		return ExtractedFile{}, fmt.Errorf("zip-slip destination escape blocked: %s", rel)
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return ExtractedFile{}, err
	}
	mode := os.FileMode(0o644)
	if isExec && runtime.GOOS != "windows" {
		mode = 0o755
	}
	outFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return ExtractedFile{}, err
	}
	h := sha256.New()
	n, cerr := io.Copy(io.MultiWriter(outFile, h), r)
	if cerr != nil {
		_ = outFile.Close()
		return ExtractedFile{}, cerr
	}
	if err = outFile.Close(); err != nil {
		return ExtractedFile{}, err
	}
	if isExec && runtime.GOOS != "windows" {
		_ = os.Chmod(dst, 0o755) //nolint:gosec // G302: executable permission required for explicitly declared package binaries
	}
	return ExtractedFile{
		RelPath:    rel,
		SHA256:     hex.EncodeToString(h.Sum(nil)),
		Size:       n,
		Executable: isExec,
	}, nil
}
