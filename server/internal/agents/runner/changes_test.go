package runner

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func changeArchive(t *testing.T, files map[string][]byte, order ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, name := range order {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// rawBlock writes one tar entry by hand: the library refuses to write these.
func rawBlock(out *bytes.Buffer, name string, kind byte, body []byte) {
	h := make([]byte, 512)
	copy(h, name)
	copy(h[100:], "0000644\x00")
	copy(h[108:], "0000000\x00")
	copy(h[116:], "0000000\x00")
	copy(h[124:], fmt.Sprintf("%011o\x00", len(body)))
	copy(h[136:], "00000000000\x00")
	h[156] = kind
	copy(h[257:], "ustar\x0000")
	copy(h[148:], "        ")
	sum := 0
	for _, b := range h {
		sum += int(b)
	}
	copy(h[148:], fmt.Sprintf("%06o\x00 ", sum))
	out.Write(h)
	out.Write(body)
	out.Write(make([]byte, (512-len(body)%512)%512))
}

func record(key, value string) string {
	line := " " + key + "=" + value + "\n"
	n := len(line) + 1
	for len(fmt.Sprint(n))+len(line) != n {
		n = len(fmt.Sprint(n)) + len(line)
	}
	return fmt.Sprint(n) + line
}

func TestCraftedArchivesStaySmall(t *testing.T) {
	var sparse bytes.Buffer
	rawBlock(&sparse, "changes", '0', []byte(strings.Repeat("x", 10)))
	for i := range 100 {
		rawBlock(&sparse, "PaxHeaders/x", 'x', []byte(record("GNU.sparse.major", "0")+record("GNU.sparse.minor", "1")+record("GNU.sparse.name", fmt.Sprint(i))+
			record("GNU.sparse.size", "8388608")+record("GNU.sparse.numblocks", "1")+record("GNU.sparse.map", "8388608,0")))
		rawBlock(&sparse, fmt.Sprint(i), '0', nil)
	}
	sparse.Write(make([]byte, 1024))
	// The archive is valid. Without the check it would expand to 800 MB.
	r := tar.NewReader(bytes.NewReader(sparse.Bytes()))
	_, _ = r.Next()
	if h, err := r.Next(); err != nil || h.Size != 8<<20 {
		t.Fatal("the crafted archive is broken", h, err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, _, err := readChanges(sparse.Bytes(), "."); !errors.Is(err, errChanges) {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 20<<20 {
		t.Fatalf("allocated %d MB", grown>>20)
	}

	// Many files that are each allowed, but not together.
	big := bytes.Repeat([]byte("x"), 6<<20)
	files := map[string][]byte{"changes": nil, "0": big, "1": big, "2": big}
	if _, _, err := readChanges(changeArchive(t, files, "changes", "0", "1", "2"), "."); !errors.Is(err, errTooLarge) {
		t.Fatal(err)
	}
	listing := []byte(":000000 100644 0 1 A\x00a\x00:000000 100755 0 1 A\x00b\x00")
	files = map[string][]byte{"changes": listing, "0": big, "1": big}
	if got, skipped, err := readChanges(changeArchive(t, files, "changes", "0", "1"), "."); err != nil || len(got["."]) != 2 || len(got["."][1].Content) != len(big) || len(skipped) != 0 {
		t.Fatal(len(got), len(skipped), err)
	}
}

func TestAllowedDomains(t *testing.T) {
	if len(packageDomains) < 20 || len(packageDomains) > 90 {
		t.Fatal(packageDomains)
	}
	for _, domain := range packageDomains {
		// Anyone can store a file there, so the code could leave through them.
		for _, open := range []string{"github", "googleapis", "amazonaws", "gitlab", "*"} {
			if strings.Contains(domain, open) || strings.ContainsAny(domain, " /#") {
				t.Fatal(domain)
			}
		}
	}
}
