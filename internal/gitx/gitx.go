// Package gitx runs git for Ortel: blobless bare clones, tree listings, and batched blob reads. It shells out to
// the git binary so it behaves exactly like git does for partial clones, credentials and proxies.
package gitx

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Repo is a bare clone on disk.
type Repo struct {
	Dir string
}

// Run runs git with args in dir and returns its standard output. Errors include git's own message.
func Run(dir string, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	// Never prompt: a missing credential should fail with git's message, not hang.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s: %s", args[0], msg)
	}
	return out.Bytes(), nil
}

func (r *Repo) git(stdin io.Reader, args ...string) ([]byte, error) {
	return Run(r.Dir, stdin, args...)
}

// Open returns the bare clone in dir, or an error if there isn't one.
func Open(dir string) (*Repo, error) {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		return nil, fmt.Errorf("no clone at %s", dir)
	}
	return &Repo{Dir: dir}, nil
}

// CloneOrFetch makes dir a blobless bare clone of url, or brings an existing one up to date. Blob contents are
// fetched later, only for the files that are read.
func CloneOrFetch(url, dir string) (r *Repo, cloned bool, err error) {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
		r = &Repo{Dir: dir}
		_, err = r.git(nil, "fetch", "--quiet", "--prune", "--filter=blob:none", "origin",
			"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")
		return r, false, err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, false, err
	}
	if _, err := Run(filepath.Dir(dir), nil, "clone", "--quiet", "--bare", "--filter=blob:none", url, dir); err != nil {
		os.RemoveAll(dir)
		return nil, false, err
	}
	return &Repo{Dir: dir}, true, nil
}

// DefaultBranch is the branch the clone's HEAD points at.
func (r *Repo) DefaultBranch() (string, error) {
	out, err := r.git(nil, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Resolve turns a revision (branch, tag, sha, HEAD~3…) into a commit sha and its root tree sha.
func (r *Repo) Resolve(rev string) (commit, tree string, err error) {
	if strings.HasPrefix(rev, "-") {
		return "", "", fmt.Errorf("bad revision %q", rev)
	}
	// No --end-of-options: git before 2.44 echoes it back from rev-parse. The check above does its job.
	out, err := r.git(nil, "rev-parse", rev+"^{commit}", rev+"^{tree}")
	if err != nil {
		return "", "", fmt.Errorf("can't find revision %q in the clone", rev)
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return "", "", fmt.Errorf("unexpected rev-parse output for %q", rev)
	}
	return f[0], f[1], nil
}

// Entry is one blob in a tree listing.
type Entry struct {
	Path string
	Mode string
	Sha  string
}

// ListBlobs lists every blob under tree with its path, sorted by path. Submodules and trees are left out.
// It reads only tree objects, so it works in a blobless clone without fetching anything.
func (r *Repo) ListBlobs(tree string) ([]Entry, error) {
	out, err := r.git(nil, "ls-tree", "-r", "-z", "--full-tree", tree)
	if err != nil {
		return nil, err
	}
	var es []Entry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, path, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok {
			return nil, fmt.Errorf("unexpected ls-tree line %q", rec)
		}
		f := strings.Fields(string(meta))
		if len(f) != 3 || f[1] != "blob" {
			continue
		}
		es = append(es, Entry{Path: string(path), Mode: f[0], Sha: f[2]})
	}
	return es, nil
}

// missingUnder returns the shas of objects under tree whose contents aren't in the clone. It never fetches.
func (r *Repo) missingUnder(tree string) (map[string]bool, error) {
	out, err := r.git(nil, "rev-list", "--objects", "--missing=print", tree)
	if err != nil {
		return nil, err
	}
	miss := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "?") {
			miss[strings.TrimPrefix(line, "?")] = true
		}
	}
	return miss, nil
}

// Prefetch downloads, in one request, the contents of those blobs from list that live under tree and aren't in
// the clone yet. It returns how many it fetched.
func (r *Repo) Prefetch(tree string, shas []string) (int, error) {
	missing, err := r.missingUnder(tree)
	if err != nil {
		return 0, err
	}
	var want []string
	seen := map[string]bool{}
	for _, s := range shas {
		if missing[s] && !seen[s] {
			seen[s] = true
			want = append(want, s)
		}
	}
	if len(want) == 0 {
		return 0, nil
	}
	_, err = r.git(strings.NewReader(strings.Join(want, "\n")+"\n"),
		"-c", "fetch.negotiationAlgorithm=noop", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head",
		"--recurse-submodules=no", "--filter=blob:none", "--stdin", "origin")
	if err != nil {
		return 0, err
	}
	return len(want), nil
}

// ErrTooLarge is returned by ReadBlobs for a blob over the size limit; its contents are not read.
var ErrTooLarge = errors.New("too large")

// Blob is one result of ReadBlobs.
type Blob struct {
	Size int64
	Data []byte // nil when Err is set
	Err  error
}

// ReadBlobs reads the contents of blobs through one git process. Blobs larger than maxSize get ErrTooLarge.
// Call Prefetch first in a blobless clone, or git fetches missing blobs one by one.
func (r *Repo) ReadBlobs(shas []string, maxSize int64) (map[string]Blob, error) {
	res := make(map[string]Blob, len(shas))
	if len(shas) == 0 {
		return res, nil
	}
	sizes, err := r.sizes(shas)
	if err != nil {
		return nil, err
	}
	var want []string
	for _, s := range shas {
		sz, ok := sizes[s]
		switch {
		case !ok:
			res[s] = Blob{Err: errors.New("missing from the clone")}
		case sz > maxSize:
			res[s] = Blob{Size: sz, Err: ErrTooLarge}
		default:
			want = append(want, s)
		}
	}
	if len(want) == 0 {
		return res, nil
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(strings.Join(want, "\n") + "\n")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(stdout, 1<<16)
	for range want {
		hdr, err := br.ReadString('\n')
		if err != nil {
			cmd.Wait()
			return nil, fmt.Errorf("git cat-file: %v", err)
		}
		f := strings.Fields(hdr)
		if len(f) != 3 {
			cmd.Wait()
			return nil, fmt.Errorf("git cat-file: unexpected header %q", hdr)
		}
		n, _ := strconv.ParseInt(f[2], 10, 64)
		buf := make([]byte, n+1) // contents plus the trailing newline
		if _, err := io.ReadFull(br, buf); err != nil {
			cmd.Wait()
			return nil, fmt.Errorf("git cat-file: %v", err)
		}
		res[f[0]] = Blob{Size: n, Data: buf[:n]}
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("git cat-file: %v", err)
	}
	return res, nil
}

func (r *Repo) sizes(shas []string) (map[string]int64, error) {
	cmd := exec.Command("git", "cat-file", "--batch-check=%(objectname) %(objecttype) %(objectsize)")
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "LC_ALL=C") // git ≥ 2.44; older git fetches lazily
	cmd.Stdin = strings.NewReader(strings.Join(shas, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %v", err)
	}
	m := map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[1] == "blob" {
			n, _ := strconv.ParseInt(f[2], 10, 64)
			m[f[0]] = n
		}
	}
	return m, nil
}
