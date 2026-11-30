package fingerprint

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// SampleSize is the number of bytes read from the head and tail of large files (64 KiB).
const SampleSize int64 = 64 * 1024

// ComputeFile computes a fast fingerprint using file size + head 64KB + tail 64KB SHA-256.
// For files <= 128KB, the entire file is hashed.
func ComputeFile(rs io.ReadSeeker, size int64) (string, error) {
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("seek start: %w", err)
	}

	h := sha256.New()
	if size <= SampleSize*2 {
		if _, err := io.Copy(h, rs); err != nil {
			return "", fmt.Errorf("hash small file: %w", err)
		}
		return fmt.Sprintf("f:%d:%s", size, hex.EncodeToString(h.Sum(nil))), nil
	}

	headBuf := make([]byte, SampleSize)
	if _, err := io.ReadFull(rs, headBuf); err != nil {
		return "", fmt.Errorf("read head sample: %w", err)
	}
	_, _ = h.Write(headBuf)

	if _, err := rs.Seek(size-SampleSize, io.SeekStart); err != nil {
		return "", fmt.Errorf("seek tail sample: %w", err)
	}
	tailBuf := make([]byte, SampleSize)
	if _, err := io.ReadFull(rs, tailBuf); err != nil {
		return "", fmt.Errorf("read tail sample: %w", err)
	}
	_, _ = h.Write(tailBuf)

	return fmt.Sprintf("f:%d:%s", size, hex.EncodeToString(h.Sum(nil))), nil
}

// ComputeBDMV computes a deterministic fingerprint from a BDMV folder's internal file paths and sizes.
func ComputeBDMV(files []model.BDMVFile) string {
	sorted := make([]model.BDMVFile, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].RelPath < sorted[j].RelPath
	})

	h := sha256.New()
	var totalSize int64
	for _, f := range sorted {
		totalSize += f.Size
		_, _ = fmt.Fprintf(h, "%s:%d\n", f.RelPath, f.Size)
	}
	return fmt.Sprintf("bdmv:%d:%s", totalSize, hex.EncodeToString(h.Sum(nil)))
}
