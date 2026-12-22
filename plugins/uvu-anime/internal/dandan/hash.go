package dandan

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"os"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
)

// PrefixMD5MaxBytes matches spec/fixtures/dandanplay_signature.json (16 MiB).
const PrefixMD5MaxBytes = config.DefaultPrefixHashMaxBytes

// HashFilePrefixMD5 streams up to 16 MiB of a local file without loading large buffers in RAM
// and returns (totalFileSizeBytes, lowercaseHexMD5).
func HashFilePrefixMD5(filePath string) (int64, string, error) {
	return HashFilePrefixMD5Context(context.Background(), filePath)
}

// HashFilePrefixMD5Context streams up to 16 MiB of a local/mounted file while respecting ctx
// cancellation/timeout so slow FUSE/SMB/rclone mounts can never stall playback startup.
func HashFilePrefixMD5Context(ctx context.Context, filePath string) (int64, string, error) {
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	type hashResult struct {
		size int64
		hex  string
		err  error
	}
	resCh := make(chan hashResult, 1)
	go func() {
		f, err := os.Open(filePath)
		if err != nil {
			resCh <- hashResult{err: err}
			return
		}
		defer f.Close()

		st, err := f.Stat()
		if err != nil {
			resCh <- hashResult{err: err}
			return
		}

		h := md5.New()
		buf := make([]byte, 256*1024)
		var remaining int64 = PrefixMD5MaxBytes
		for remaining > 0 {
			if ctx.Err() != nil {
				resCh <- hashResult{err: ctx.Err()}
				return
			}
			chunk := buf
			if int64(len(chunk)) > remaining {
				chunk = buf[:remaining]
			}
			n, rerr := f.Read(chunk)
			if n > 0 {
				_, _ = h.Write(chunk[:n])
				remaining -= int64(n)
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				resCh <- hashResult{err: rerr}
				return
			}
		}
		resCh <- hashResult{size: st.Size(), hex: hex.EncodeToString(h.Sum(nil))}
	}()

	select {
	case <-ctx.Done():
		return 0, "", ctx.Err()
	case r := <-resCh:
		return r.size, r.hex, r.err
	}
}

// HashReaderPrefixMD5 hashes up to maxBytes from r.
func HashReaderPrefixMD5(r io.Reader, maxBytes int64) (string, error) {
	if maxBytes <= 0 {
		maxBytes = PrefixMD5MaxBytes
	}
	h := md5.New()
	if _, err := io.CopyN(h, r, maxBytes); err != nil && err != io.EOF {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
