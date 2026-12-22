package main

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	switch sub {
	case "keygen":
		runKeygen(args)
	case "pack":
		runPack(args)
	case "build-index":
		runBuildIndex(args)
	case "verify":
		runVerify(args)
	default:
		fmt.Fprintf(os.Stderr, "mpvhub-regtool: unknown subcommand %q\n", sub)
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: mpvhub-regtool <keygen|pack|build-index|verify> [flags]")
}

func runKeygen(args []string) {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	keyID := fs.String("key-id", "mpvhub-2026-main", "key identifier")
	outDir := fs.String("out-dir", ".", "directory to write key files")
	_ = fs.Parse(args)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		fatal(err)
	}
	pubObj := registry.TrustedKey{
		KeyID:        *keyID,
		PublicKeyHex: hex.EncodeToString(pub),
	}
	pubRaw, _ := json.MarshalIndent(pubObj, "", "  ")
	pubPath := filepath.Join(*outDir, *keyID+".pub.json")
	privPath := filepath.Join(*outDir, *keyID+".key.hex")
	if err := os.WriteFile(pubPath, append(pubRaw, '\n'), 0o644); err != nil {
		fatal(err)
	}
	if err := os.WriteFile(privPath, []byte(hex.EncodeToString(priv)+"\n"), 0o600); err != nil {
		fatal(err)
	}
	fmt.Printf("Generated Ed25519 keypair:\n  public:  %s (%s)\n  private: %s (0600)\n", pubPath, pubObj.PublicKeyHex, privPath)
}

func runPack(args []string) {
	fs := flag.NewFlagSet("pack", flag.ExitOnError)
	srcDir := fs.String("src", "", "source package directory")
	outPath := fs.String("out", "", "output .tar.gz path")
	prefix := fs.String("prefix", "", "optional path prefix inside archive (e.g. scripts)")
	_ = fs.Parse(args)
	if *srcDir == "" || *outPath == "" {
		fatal(fmt.Errorf("--src and --out are required"))
	}

	riskRep, err := registry.ScanDirectory(*srcDir)
	if err != nil {
		fatal(err)
	}
	cleanPrefix := strings.Trim(filepath.ToSlash(strings.TrimSpace(*prefix)), "/")
	if cleanPrefix != "" {
		for i := range riskRep.Findings {
			riskRep.Findings[i].File = cleanPrefix + "/" + strings.TrimLeft(riskRep.Findings[i].File, "/")
		}
	}
	sha, size, err := registry.PackDeterministicTarGzWithPrefix(*srcDir, *outPath, *prefix)
	if err != nil {
		fatal(err)
	}
	out, _ := json.MarshalIndent(map[string]any{
		"archive":    *outPath,
		"sha256":     sha,
		"size":       size,
		"riskReport": riskRep,
	}, "", "  ")
	fmt.Println(string(out))
}

func runBuildIndex(args []string) {
	fs := flag.NewFlagSet("build-index", flag.ExitOnError)
	inputPath := fs.String("input", "", "raw JSON RegistryIndex path")
	outDir := fs.String("out-dir", ".", "directory to write index.v1.json.gz and index.v1.sig.json")
	serial := fs.Int64("serial", 1, "strictly monotonic index serial")
	ttlDays := fs.Int("ttl-days", 21, "signature expiry TTL in days (anti-freeze)")
	var keys multiFlag
	fs.Var(&keys, "key", "signing key as keyId:privKeyHexOrFile (repeatable for dual-sign rotation)")
	_ = fs.Parse(args)

	if *inputPath == "" || len(keys) == 0 {
		fatal(fmt.Errorf("--input and at least one --key are required"))
	}
	rawIn, err := os.ReadFile(*inputPath)
	if err != nil {
		fatal(err)
	}
	var idx registry.RegistryIndex
	if err := json.Unmarshal(rawIn, &idx); err != nil {
		fatal(fmt.Errorf("parse input index JSON: %w", err))
	}
	if err := registry.ValidateIndex(idx); err != nil {
		fatal(fmt.Errorf("validate input index: %w", err))
	}
	now := time.Now().UTC()
	idx.FormatVersion = 1
	idx.Serial = *serial
	idx.GeneratedAt = now.Unix()

	canonicalJSON, err := json.Marshal(idx)
	if err != nil {
		fatal(err)
	}

	var signers []registry.SignerKey
	for _, spec := range keys {
		parts := strings.SplitN(spec, ":", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			fatal(fmt.Errorf("invalid --key format %q (expected keyId:hexOrPath)", spec))
		}
		rawHex := strings.TrimSpace(parts[1])
		if data, rerr := os.ReadFile(rawHex); rerr == nil {
			rawHex = strings.TrimSpace(string(data))
		}
		privBytes, derr := hex.DecodeString(rawHex)
		if derr != nil || len(privBytes) != ed25519.PrivateKeySize {
			fatal(fmt.Errorf("invalid Ed25519 private key for %s", parts[0]))
		}
		signers = append(signers, registry.SignerKey{
			KeyID:      parts[0],
			PrivateKey: ed25519.PrivateKey(privBytes),
		})
	}

	exp := now.Add(time.Duration(*ttlDays) * 24 * time.Hour)
	env, err := registry.SignIndex(canonicalJSON, *serial, now, exp, signers)
	if err != nil {
		fatal(err)
	}

	var gzBuf bytes.Buffer
	gzw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		fatal(err)
	}
	gzw.Header.ModTime = time.Unix(0, 0).UTC()
	gzw.Header.OS = 255
	if _, err := gzw.Write(canonicalJSON); err != nil {
		fatal(err)
	}
	if err := gzw.Close(); err != nil {
		fatal(err)
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal(err)
	}
	gzPath := filepath.Join(*outDir, "index.v1.json.gz")
	sigPath := filepath.Join(*outDir, "index.v1.sig.json")
	if err := os.WriteFile(gzPath, gzBuf.Bytes(), 0o644); err != nil {
		fatal(err)
	}
	sigRaw, _ := json.MarshalIndent(env, "", "  ")
	if err := os.WriteFile(sigPath, append(sigRaw, '\n'), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("Signed index built:\n  index: %s (%d bytes gz, %d bytes raw, serial=%d)\n  sig:   %s (%d signatures)\n",
		gzPath, gzBuf.Len(), len(canonicalJSON), *serial, sigPath, len(env.Signatures))
}

func runVerify(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	dir := fs.String("dir", ".", "directory containing index.v1.json.gz and index.v1.sig.json")
	minSerial := fs.Int64("min-serial", 0, "minimum accepted serial")
	var pubkeys multiFlag
	fs.Var(&pubkeys, "pubkey", "trusted key as keyId:pubHexOrFile (repeatable)")
	_ = fs.Parse(args)

	gzRaw, err := os.ReadFile(filepath.Join(*dir, "index.v1.json.gz"))
	if err != nil {
		fatal(err)
	}
	sigRaw, err := os.ReadFile(filepath.Join(*dir, "index.v1.sig.json"))
	if err != nil {
		fatal(err)
	}
	var env registry.SignatureEnvelope
	if err := json.Unmarshal(sigRaw, &env); err != nil {
		fatal(err)
	}
	var trusted []registry.TrustedKey
	for _, spec := range pubkeys {
		if data, rerr := os.ReadFile(spec); rerr == nil {
			var tk registry.TrustedKey
			if json.Unmarshal(data, &tk) == nil && tk.KeyID != "" {
				trusted = append(trusted, tk)
				continue
			}
		}
		parts := strings.SplitN(spec, ":", 2)
		if len(parts) == 2 {
			trusted = append(trusted, registry.TrustedKey{KeyID: parts[0], PublicKeyHex: strings.TrimSpace(parts[1])})
		}
	}
	res, err := registry.VerifyIndexBytes(gzRaw, env, trusted, *minSerial, time.Now().UTC(), false)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("OK: verified serial=%d keyId=%s packages=%d recipes=%d expired=%v\n",
		res.Index.Serial, res.VerifiedKeyID, len(res.Index.Packages), len(res.Index.Recipes), res.Expired)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "mpvhub-regtool: %v\n", err)
	os.Exit(1)
}
