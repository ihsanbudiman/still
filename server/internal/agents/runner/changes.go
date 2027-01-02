package runner

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"still/internal/github"
)

const (
	maxFiles       = 300
	maxFileBytes   = 8 << 20
	maxChangeBytes = 15 << 20
)

var (
	errChanges  = failure("Still could not read the agent's changes.")
	errTooLarge = failure("The agent's changes are larger than 15 MB. Still did not open a pull request.")
)

func sparse(h *tar.Header) bool {
	for name := range h.PAXRecords {
		if strings.HasPrefix(name, "GNU.sparse.") {
			return true
		}
	}
	return h.Typeflag == tar.TypeGNUSparse
}

// readChanges turns the archive from collect.sh into the change set of each
// repository that has one, by its folder, along with any skipped GitHub Actions
// files. The agent controls the machine it comes from, so every part is checked.
// The limits are for all repositories together.
func readChanges(archive []byte, dirs ...string) (map[string][]github.Change, map[string][]string, error) {
	files := map[string][]byte{}
	var total int64
	r := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, errChanges
		}
		// A sparse file can be tiny in the archive and huge in memory. Git's files
		// are never sparse, so someone else made this one.
		if sparse(h) {
			return nil, nil, errChanges
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > maxFileBytes {
			return nil, nil, failure("The agent changed a file larger than 8 MB. Still did not open a pull request.")
		}
		if total += h.Size; total > maxChangeBytes {
			return nil, nil, errTooLarge
		}
		data, err := io.ReadAll(r)
		if err != nil || len(files) >= maxFiles+len(dirs) {
			return nil, nil, errChanges
		}
		files[path.Clean(h.Name)] = data
	}
	out, skipped, count := map[string][]github.Change{}, map[string][]string{}, 0
	for _, dir := range dirs {
		prefix := ""
		if dir != "." {
			prefix = "repos/" + dir + "/"
		}
		changes, skip, err := repositoryChanges(files, prefix)
		if err != nil {
			return nil, nil, err
		}
		if count += len(changes) + len(skip); count > maxFiles {
			return nil, nil, errChanges
		}
		if len(changes) > 0 {
			out[dir] = changes
		}
		if len(skip) > 0 {
			skipped[dir] = skip
		}
	}
	return out, skipped, nil
}

// repositoryChanges reads one repository's part. prefix is its folder in the archive.
func repositoryChanges(files map[string][]byte, prefix string) ([]github.Change, []string, error) {
	listing, ok := files[prefix+"changes"]
	if !ok {
		return nil, nil, errChanges
	}
	if len(listing) == 0 {
		return nil, nil, nil
	}
	fields := strings.Split(strings.TrimSuffix(string(listing), "\x00"), "\x00")
	if len(fields)%2 != 0 || len(fields)/2 > maxFiles {
		return nil, nil, errChanges
	}
	var out []github.Change
	var skipped []string
	for i := 0; i < len(fields); i += 2 {
		meta, name := strings.Fields(strings.TrimPrefix(fields[i], ":")), fields[i+1]
		if len(meta) != 5 || !utf8.ValidString(name) || name == "" || path.Clean("/"+name) != "/"+name {
			return nil, nil, errChanges
		}
		// A workflow runs with the repository's secrets before anyone reviews it.
		// Skip workflow/action files rather than discarding the rest of the run.
		if lower := strings.ToLower(name); strings.HasPrefix(lower, ".github/workflows/") || strings.HasPrefix(lower, ".github/actions/") {
			skipped = append(skipped, name)
			continue
		}
		change := github.Change{Path: name}
		switch mode := meta[1]; {
		case meta[4] == "D":
			change.Delete = true
		case mode == "100644" || mode == "100755":
			change.Mode = mode
			if change.Content, ok = files[prefix+strconv.Itoa(i/2)]; !ok {
				return nil, nil, errChanges
			}
		default:
			return nil, nil, failure("The agent added a symbolic link or a nested repository. Still did not open a pull request.")
		}
		out = append(out, change)
	}
	return out, skipped, nil
}
