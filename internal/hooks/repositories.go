package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Repository is an entry of the watch's file, as the doorbell reads it.
type Repository struct {
	ID      string // as the watch keeps it in $work/eI/id
	Name    string // "repository"
	Project string // "project": Azure DevOps'
	Queues  bool   // "QUEUES" given (step 4)
}

// MostRepositoriesBytes is the most the watch's file holds, 64 KiB.
const MostRepositoriesBytes = 64 << 10

// ReadRepositories reads the watch's file for a host, as the watch takes
// its repository and id: 64 KiB, 1 to 100 entries. It reads four keys of
// each entry (id, repository, project and QUEUES) and leaves the rest to
// the watch, which checks every key. A file the watch would refuse for an
// entry's repository or id is refused here.
func ReadRepositories(path, host string) ([]Repository, error) {
	if CheckOf(host) == nil {
		return nil, fmt.Errorf("host %q: want github, gitlab, gitea, bitbucket or azure-devops", host)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("the repositories file can't be read")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MostRepositoriesBytes+1))
	if err != nil {
		return nil, errors.New("the repositories file can't be read")
	}
	return ParseRepositories(b, host)
}

// ParseRepositories is ReadRepositories of a file's bytes.
func ParseRepositories(b []byte, host string) ([]Repository, error) {
	if len(b) > MostRepositoriesBytes {
		return nil, errors.New("the repositories file is more than 64 KiB")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, errors.New("the repositories file isn't JSON of the form {\"repositories\": [...]}")
	}
	raw, ok := top["repositories"]
	if !ok || len(top) != 1 {
		return nil, errors.New("want {\"repositories\": [...]} and nothing else")
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, errors.New("repositories: want a list of objects")
	}
	if len(entries) < 1 || len(entries) > MostWakes {
		return nil, errors.New("want 1 to 100 repositories")
	}
	var out []Repository
	for i, e := range entries {
		if e == nil {
			return nil, fmt.Errorf("repository %d: want an object", i+1)
		}
		r, err := entry(e, host)
		if err != nil {
			return nil, fmt.Errorf("repository %d: %w", i+1, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// plain is what the watch takes a string of its file to be: no control
// character, 1 to 4096 bytes.
func plain(raw json.RawMessage, key string) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) != nil || s == "" || len(s) > 4096 || strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return "", fmt.Errorf("%s: want a name", key)
	}
	return s, nil
}

func entry(e map[string]json.RawMessage, host string) (Repository, error) {
	var r Repository
	rawName, ok := e["repository"]
	if !ok {
		return r, errors.New("want repository and id")
	}
	rawID, ok := e["id"]
	if !ok {
		return r, errors.New("want repository and id")
	}
	name, err := plain(rawName, "repository")
	if err != nil {
		return r, err
	}
	var id string
	if rawID = bytes.TrimSpace(rawID); len(rawID) > 0 && rawID[0] == '"' {
		if id, err = plain(rawID, "id"); err != nil {
			return r, err
		}
	} else if n, ok := numID(rawID); ok {
		id = n
	} else {
		return r, errors.New("id: want the repository's id")
	}
	r.Name = name
	if q, ok := e["QUEUES"]; ok {
		var s string
		if json.Unmarshal(q, &s) == nil && strings.TrimSpace(s) != "" {
			r.Queues = true
		}
	}
	bad := errors.New("repository or id isn't written as the host writes one")
	switch host {
	case "github", "gitea":
		if !slashed(name) || !allDigits(id) {
			return r, bad
		}
	case "gitlab":
		if !gitlabPath(name) || !allDigits(id) {
			return r, bad
		}
	case "bitbucket":
		u, ok := bracedUUID(id)
		if !slashed(name) || !ok {
			return r, bad
		}
		id = u
	case "azure-devops":
		var p string
		if raw, ok := e["project"]; ok {
			if p, err = plain(raw, "project"); err != nil {
				return r, err
			}
		}
		if p == "" || strings.ContainsAny(p+name, "/\\?#%") {
			return r, bad
		}
		g, ok := guid(id)
		if !ok {
			return r, bad
		}
		id, r.Project = g, p
	}
	if !ValidID(id) {
		return r, bad
	}
	r.ID = id
	return r, nil
}

// slashed is the watch's check of OWNER/REPO: one slash, two names of
// letters, digits and . _ -.
func slashed(name string) bool {
	a, b, ok := strings.Cut(name, "/")
	if !ok || a == "" || b == "" || strings.Contains(b, "/") {
		return false
	}
	return nameChars(name)
}

// gitlabPath is the watch's check of GROUP/.../PROJECT: slashes, no
// leading, trailing or doubled one, and at least one.
func gitlabPath(name string) bool {
	return strings.Contains(name, "/") && !strings.HasPrefix(name, "/") && !strings.HasSuffix(name, "/") && !strings.Contains(name, "//") && nameChars(name)
}

func nameChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		case c == '/':
		default:
			return false
		}
	}
	return true
}
