package preview

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"path"
	"strings"
	"unicode"

	"github.com/arara-ide/arara-agent-gateway/internal/github"
)

const MaxBodyBytes = (github.MaxExportTotalBytes+2)/3*4 + (2 << 20)

func archive(files []github.ExportFile) ([]byte, error) {
	if len(files) == 0 || len(files) > github.MaxExportFiles {
		return nil, ErrInvalidFiles
	}
	var buf bytes.Buffer
	writer := tar.NewWriter(&buf)
	seen := make(map[string]bool, len(files))
	total := 0
	for _, file := range files {
		if !validPath(file.Path) || seen[file.Path] || len(file.ContentBase64) > (github.MaxExportFileBytes+2)/3*4 {
			return nil, ErrInvalidFiles
		}
		seen[file.Path] = true
		if strings.ContainsAny(file.ContentBase64, "\r\n") {
			return nil, ErrInvalidFiles
		}
		body, err := base64.StdEncoding.Strict().DecodeString(file.ContentBase64)
		total += len(body)
		if err != nil || len(body) > github.MaxExportFileBytes || total > github.MaxExportTotalBytes {
			return nil, ErrInvalidFiles
		}
		if err := writer.WriteHeader(&tar.Header{Name: file.Path, Mode: 0600, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			return nil, ErrInvalidFiles
		}
		if _, err := writer.Write(body); err != nil {
			return nil, ErrInvalidFiles
		}
	}
	if err := writer.Close(); err != nil {
		return nil, ErrInvalidFiles
	}
	return buf.Bytes(), nil
}

func validPath(value string) bool {
	return value != "" && value != "." && len(value) <= 1024 && !path.IsAbs(value) &&
		!strings.ContainsAny(value, `\%`) && !strings.ContainsFunc(value, unicode.IsControl) &&
		path.Clean(value) == value && value != ".." && !strings.HasPrefix(value, "../")
}
