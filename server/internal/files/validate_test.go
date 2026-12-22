package files

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
)

func picture(t *testing.T, width int) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func multipartRequest(t *testing.T, path, name, kind string, data []byte, extra bool) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	header := textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="` + name + `"`}}
	if kind != "" {
		header.Set("Content-Type", kind)
	}
	if _, err := form.CreatePart(header); err != nil {
		t.Fatal(err)
	}
	split := buf.Len()
	if extra {
		if err := form.WriteField("extra", "ignored"); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	body := io.MultiReader(bytes.NewReader(buf.Bytes()[:split]), bytes.NewReader(data), bytes.NewReader(buf.Bytes()[split:]))
	r := httptest.NewRequest("POST", path, body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	return r
}

func TestMultipartValidation(t *testing.T) {
	pic := picture(t, 2)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, declared string
		data           []byte
		want           string
	}{
		{"猫.PNG", "image/png", pic, "image/png"},
		{"image.jpeg", "application/octet-stream", jpg.Bytes(), "image/jpeg"},
		{"notes.txt", "text/plain; charset=utf-8", []byte("hello\n🌎"), "text/plain"},
		{"doc.pdf", "", []byte("%PDF-1.7\n%%EOF\n"), "application/pdf"},
		{"bad.pdf", "application/pdf", []byte("%PDF-no trailer"), ""},
		{"../name.txt", "", []byte("a"), ""},
		{`c:\dir\file.txt`, "", []byte("a"), ""},
		{"name\u202etxt.txt", "", []byte("a"), ""},
		{strings.Repeat("x", 237) + ".txt", "", []byte("a"), ""},
		{"empty.txt", "text/plain", nil, ""},
		{"broken.txt", "text/plain", []byte{255, 254, 253}, ""},
		{"active.txt", "text/plain", []byte("<html>"), ""},
		{"active.svg", "image/svg+xml", []byte("<svg/>"), ""},
		{"wrong.png", "image/jpeg", pic, ""},
		{"fake.jpg", "", pic, ""},
		{"broken.png", "image/png", pic[:len(pic)-12], ""},
		{"wide.png", "", picture(t, 8193), ""},
	} {
		r := multipartRequest(t, "/", tc.name, tc.declared, tc.data, false)
		meta, data, err := readFile(httptest.NewRecorder(), r)
		if (err == nil) != (tc.want != "") || meta.MediaType != tc.want || err == nil && !bytes.Equal(data, tc.data) {
			t.Errorf("%q: %q, %v", tc.name, meta.MediaType, err)
		}
	}
	r := multipartRequest(t, "/", "file.txt", "", []byte("hello"), true)
	if _, _, err := readFile(httptest.NewRecorder(), r); err == nil {
		t.Fatal("accepted second part")
	}
}

func TestMultipartByteLimit(t *testing.T) {
	data := bytes.Repeat([]byte{'x'}, maxFile+1)
	for _, n := range []int{maxFile, maxFile + 1} {
		r := multipartRequest(t, "/", "file.txt", "", data[:n], false)
		// No Content-Length: the part reader itself must enforce the cap.
		meta, _, err := readFile(httptest.NewRecorder(), r)
		if n == maxFile && (err != nil || meta.Size != maxFile) || n > maxFile && !errors.Is(err, errTooLarge) {
			t.Fatalf("size %d: %v", n, err)
		}
	}
}

func TestFromEnvIsExplicitAndOffline(t *testing.T) {
	t.Setenv("STILL_S3_ENDPOINT", "")
	if s, err := FromEnv(); err != nil || s != nil {
		t.Fatal("expected disabled storage")
	}
	t.Setenv("STILL_S3_ENDPOINT", "http://rustfs.invalid:9000")
	t.Setenv("STILL_S3_BUCKET", "test-bucket")
	t.Setenv("STILL_S3_ACCESS_KEY", "synthetic")
	t.Setenv("STILL_S3_SECRET_KEY", "")
	if _, err := FromEnv(); err == nil {
		t.Fatal("accepted incomplete credentials")
	}
	t.Setenv("STILL_S3_SECRET_KEY", "synthetic")
	s, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	options := s.(*rustFS).client.Options()
	if options.Region != "us-east-1" || !options.UsePathStyle {
		t.Fatal("unexpected RustFS client configuration")
	}
	t.Setenv("STILL_S3_ENDPOINT", "http://synthetic@rustfs.invalid:9000")
	if _, err := FromEnv(); err == nil || strings.Contains(err.Error(), "synthetic") {
		t.Fatal("unsafe endpoint handling")
	}
}
