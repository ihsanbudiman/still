package files

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"still/internal/change"
)

const maxFile = 25 << 20

var errTooLarge = errors.New("file exceeds 25 MiB")

// metadata is also the logical retry identity. Multipart boundaries and
// client-specific MIME parameters must not affect an otherwise identical retry.
type metadata struct {
	Name, MediaType string
	Size            int64
	Image           bool
	Digest          [sha256.Size]byte
}

func readFile(w http.ResponseWriter, r *http.Request) (metadata, []byte, error) {
	invalid := change.Invalid("Send one multipart file named file.")
	const maxRequest = maxFile + 64<<10
	if r.ContentLength > maxRequest {
		return metadata{}, nil, errTooLarge
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/form-data" || len(r.Header.Values("Content-Type")) != 1 {
		return metadata{}, nil, invalid
	}
	reader, err := r.MultipartReader()
	if err != nil {
		return metadata{}, nil, invalid
	}
	part, err := reader.NextRawPart()
	if err != nil || len(part.Header.Values("Content-Disposition")) != 1 || len(part.Header.Values("Content-Type")) > 1 || len(part.Header.Values("Content-Transfer-Encoding")) != 0 {
		return metadata{}, nil, invalid
	}
	// Part.FileName silently strips paths; reject them instead.
	disposition, fields, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil || disposition != "form-data" || fields["name"] != "file" {
		return metadata{}, nil, invalid
	}
	name := fields["filename"]
	if !safeName(name) {
		return metadata{}, nil, change.Invalid("Use a safe filename of up to 240 characters.")
	}
	var buf bytes.Buffer
	if r.ContentLength > 0 {
		buf.Grow(int(min(r.ContentLength, maxFile+1)) + bytes.MinRead)
	}
	_, err = buf.ReadFrom(io.LimitReader(part, maxFile+1))
	if buf.Len() > maxFile || errors.As(err, new(*http.MaxBytesError)) {
		return metadata{}, nil, errTooLarge
	}
	if err != nil || buf.Len() == 0 {
		return metadata{}, nil, invalid
	}
	if _, err := reader.NextRawPart(); err != io.EOF {
		return metadata{}, nil, invalid
	}
	data := buf.Bytes()
	kind, isImage := detect(name, data, part.Header.Get("Content-Type"))
	return metadata{Name: name, MediaType: kind, Size: int64(len(data)), Image: isImage, Digest: sha256.Sum256(data)}, data, nil
}

func safeName(s string) bool {
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > 240 || strings.TrimSpace(s) != s ||
		strings.HasPrefix(s, ".") || strings.ContainsAny(s, `<>:"/\|?*`) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// detect classifies valid PNG/JPEG images for inline rendering and valid PDF or
// UTF-8 text files by media type. All other files are accepted as inert binary
// downloads (application/octet-stream, never inline).
func detect(name string, data []byte, rawDeclared string) (string, bool) {
	declared := ""
	if rawDeclared != "" {
		if parsed, _, err := mime.ParseMediaType(rawDeclared); err == nil {
			declared = parsed
		}
	}
	kind, _, _ := mime.ParseMediaType(http.DetectContentType(data))
	ext := strings.ToLower(path.Ext(name))
	switch {
	case kind == "text/plain" && ext == ".txt":
		if (declared == "" || declared == "application/octet-stream" || declared == kind) &&
			utf8.Valid(data) && bytes.IndexFunc(data, func(r rune) bool {
			return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
		}) == -1 {
			return kind, false
		}
	case kind == "application/pdf" && ext == ".pdf":
		if (declared == "" || declared == "application/octet-stream" || declared == kind) &&
			bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
			return kind, false
		}
	case kind == "image/png" && ext == ".png", kind == "image/jpeg" && (ext == ".jpg" || ext == ".jpeg"):
		if declared != "" && declared != "application/octet-stream" && declared != kind {
			return "application/octet-stream", false
		}
		// Bound allocation before full decoding. Header-only or truncated
		// images must never become eligible for inline display.
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || "image/"+format != kind || cfg.Width < 1 || cfg.Height < 1 ||
			cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 16<<20 {
			return "application/octet-stream", false
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err == nil && img.Bounds().Dx() == cfg.Width && img.Bounds().Dy() == cfg.Height {
			return kind, true
		}
	}
	return "application/octet-stream", false
}
