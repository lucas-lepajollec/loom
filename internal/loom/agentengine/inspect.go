package agentengine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ---------- Git ----------

type gitFile struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"` // staged | unstaged | untracked | conflict
	Index    string `json:"index,omitempty"`
	Worktree string `json:"worktree,omitempty"`
}

type gitCommit struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
}

type gitStatus struct {
	State         string      `json:"state"`
	Error         string      `json:"error,omitempty"`
	RepoRoot      string      `json:"repoRoot"`
	Branch        string      `json:"branch,omitempty"`
	Upstream      string      `json:"upstream,omitempty"`
	Ahead         int         `json:"ahead"`
	Behind        int         `json:"behind"`
	Files         []gitFile   `json:"files"`
	Counts        gitCounts   `json:"counts"`
	Unpushed      []gitCommit `json:"unpushed"`
	UnpushedCount int         `json:"unpushedCount"`
	Truncated     bool        `json:"filesTruncated,omitempty"`
}

type gitCounts struct {
	Staged      int `json:"staged"`
	Unstaged    int `json:"unstaged"`
	Untracked   int `json:"untracked"`
	Uncommitted int `json:"uncommitted"`
}

type gitRepo struct {
	Name   string    `json:"name"`
	Path   string    `json:"path"`
	Status gitStatus `json:"status"`
}

var gitEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C"}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return gitWithStdin(ctx, dir, nil, args...)
}

func gitWithStdin(ctx context.Context, dir string, stdin io.Reader, args ...string) (string, error) {
	base := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "diff.external=", "-c", "log.showSignature=false", "-c", "core.quotepath=false"}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.Env = append(os.Environ(), gitEnv...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errors.New(redactCredentials(msg))
	}
	return out.String(), nil
}

var credRe = regexp.MustCompile(`://[^/@\s]+@`)

func redactCredentials(s string) string { return credRe.ReplaceAllString(s, "://***@") }

func repoRoot(ctx context.Context, dir string) string {
	out, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	root := strings.TrimSpace(out)
	home, _ := os.UserHomeDir()
	if root == home || root == "/" {
		return ""
	}
	return root
}

var skipDirs = map[string]bool{"node_modules": true, "vendor": true, "dist": true, "build": true, "target": true, "__pycache__": true}

// findRepos lists repositories up to two levels below dir.
func findRepos(dir string, max int) []string {
	var out []string
	level := []string{dir}
	for depth := 1; depth <= 2 && len(level) > 0 && len(out) < max; depth++ {
		var next []string
		for _, d := range level {
			ents, err := os.ReadDir(d)
			if err != nil {
				continue
			}
			for _, en := range ents {
				name := en.Name()
				if !en.IsDir() || strings.HasPrefix(name, ".") || skipDirs[name] {
					continue
				}
				p := filepath.Join(d, name)
				if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
					out = append(out, p)
					if len(out) >= max {
						return out
					}
					continue
				}
				next = append(next, p)
			}
		}
		level = next
	}
	return out
}

var gitCache = struct {
	sync.Mutex
	m map[string]gitCacheEntry
}{m: map[string]gitCacheEntry{}}

type gitCacheEntry struct {
	at    time.Time
	repos []gitRepo
}

// GitStatus reports the repositories of a session's folder.
func (e *Engine) GitStatus(id string, fresh bool) (map[string]any, error) {
	s, ok := e.Session(id)
	if !ok {
		return nil, errNotFound
	}
	dir := s.WorkingDir
	gitCache.Lock()
	c, hit := gitCache.m[dir]
	gitCache.Unlock()
	if hit && !fresh && time.Since(c.at) < 4*time.Second {
		return map[string]any{"repos": c.repos, "checkedAt": c.at.UnixMilli(), "workingDir": dir}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var roots []string
	if r := repoRoot(ctx, dir); r != "" {
		roots = []string{r}
	} else {
		roots = findRepos(dir, 12)
	}
	repos := make([]gitRepo, len(roots))
	var wg sync.WaitGroup
	for i, r := range roots {
		wg.Add(1)
		go func(i int, r string) {
			defer wg.Done()
			repos[i] = gitRepo{Name: filepath.Base(r), Path: r, Status: repoStatus(ctx, r)}
		}(i, r)
	}
	wg.Wait()
	now := time.Now()
	gitCache.Lock()
	gitCache.m[dir] = gitCacheEntry{at: now, repos: repos}
	gitCache.Unlock()
	return map[string]any{"repos": repos, "checkedAt": now.UnixMilli(), "workingDir": dir}, nil
}

func repoStatus(ctx context.Context, root string) gitStatus {
	st := gitStatus{State: "ok", RepoRoot: root, Files: []gitFile{}, Unpushed: []gitCommit{}}
	out, err := git(ctx, root, "status", "--porcelain=v2", "--branch", "--untracked-files=all")
	if err != nil {
		st.State, st.Error = "error", err.Error()
		return st
	}
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "# branch.head "):
			st.Branch = strings.TrimPrefix(l, "# branch.head ")
			if st.Branch == "(detached)" {
				st.Branch = ""
			}
		case strings.HasPrefix(l, "# branch.upstream "):
			st.Upstream = strings.TrimPrefix(l, "# branch.upstream ")
		case strings.HasPrefix(l, "# branch.ab "):
			f := strings.Fields(strings.TrimPrefix(l, "# branch.ab "))
			if len(f) == 2 {
				st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[0], "+"))
				b, _ := strconv.Atoi(strings.TrimPrefix(f[1], "-"))
				st.Behind = b
			}
		case strings.HasPrefix(l, "1 ") || strings.HasPrefix(l, "2 "):
			f := strings.SplitN(l, " ", 9)
			if len(f) < 9 {
				continue
			}
			xy, path := f[1], f[8]
			if strings.HasPrefix(l, "2 ") {
				parts := strings.SplitN(l, " ", 10)
				if len(parts) == 10 {
					path = strings.SplitN(parts[9], "\t", 2)[0]
				}
			}
			if xy[0] != '.' {
				st.Files = append(st.Files, gitFile{Path: path, Kind: "staged", Index: string(xy[0])})
				st.Counts.Staged++
			}
			if xy[1] != '.' {
				st.Files = append(st.Files, gitFile{Path: path, Kind: "unstaged", Worktree: string(xy[1])})
				st.Counts.Unstaged++
			}
		case strings.HasPrefix(l, "u "):
			f := strings.SplitN(l, " ", 11)
			if len(f) == 11 {
				st.Files = append(st.Files, gitFile{Path: f[10], Kind: "conflict"})
				st.Counts.Unstaged++
			}
		case strings.HasPrefix(l, "? "):
			st.Files = append(st.Files, gitFile{Path: strings.TrimPrefix(l, "? "), Kind: "untracked"})
			st.Counts.Untracked++
		}
	}
	paths := map[string]bool{}
	for _, f := range st.Files {
		paths[f.Path] = true
	}
	st.Counts.Uncommitted = len(paths)
	if len(st.Files) > 500 {
		st.Files, st.Truncated = st.Files[:500], true
	}
	rng := "@{upstream}..HEAD"
	if st.Upstream == "" {
		rng = "HEAD"
		if out, err := git(ctx, root, "for-each-ref", "--format=%(refname)", "refs/remotes"); err == nil && strings.TrimSpace(out) != "" {
			if out2, err := git(ctx, root, "log", "--format=%H\x1f%s", "-n", "50", "HEAD", "--not", "--remotes"); err == nil {
				st.Unpushed = parseCommits(out2)
				st.UnpushedCount = len(st.Unpushed)
			}
		}
		return st
	}
	if out, err := git(ctx, root, "log", "--format=%H\x1f%s", "-n", "50", rng); err == nil {
		st.Unpushed = parseCommits(out)
		st.UnpushedCount = st.Ahead
		if st.UnpushedCount < len(st.Unpushed) {
			st.UnpushedCount = len(st.Unpushed)
		}
	}
	return st
}

func parseCommits(out string) []gitCommit {
	list := []gitCommit{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		h, s, ok := strings.Cut(l, "\x1f")
		if ok {
			list = append(list, gitCommit{Hash: h, Subject: s})
		}
	}
	return list
}

// GitDiff returns the diff of one file of a repository inside the session.
func (e *Engine) GitDiff(id, repo, path, kind string) (map[string]any, error) {
	s, ok := e.Session(id)
	if !ok {
		return nil, errNotFound
	}
	repo = filepath.Clean(repo)
	if !within(s.WorkingDir, repo) && !within(repo, s.WorkingDir) {
		return nil, &apiError{400, "INVALID_INPUT", "repository outside the session folder"}
	}
	if path == "" || filepath.IsAbs(path) || strings.Contains(path, "..") {
		return nil, &apiError{400, "INVALID_INPUT", "invalid path"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out string
	var err error
	switch kind {
	case "staged":
		out, err = gitWithStdin(ctx, repo, strings.NewReader(path+"\x00"), "diff", "--no-ext-diff", "--no-textconv", "--cached", "--pathspec-from-file=-", "--pathspec-file-nul")
	case "untracked":
		full := filepath.Join(repo, path)
		b, rerr := readHead(full, 256<<10)
		if rerr != nil {
			return nil, rerr
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return map[string]any{"diff": "", "binary": true}, nil
		}
		lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		var sb strings.Builder
		sb.WriteString("@@ -0,0 +1," + strconv.Itoa(len(lines)) + " @@\n")
		for _, l := range lines {
			sb.WriteString("+" + l + "\n")
		}
		out = sb.String()
	default:
		out, err = gitWithStdin(ctx, repo, strings.NewReader(path+"\x00"), "diff", "--no-ext-diff", "--no-textconv", "--pathspec-from-file=-", "--pathspec-file-nul")
	}
	if err != nil {
		return nil, err
	}
	binary := strings.Contains(out, "Binary files ")
	trunc := false
	if len(out) > 512<<10 {
		out, trunc = out[:512<<10], true
	}
	return map[string]any{"diff": out, "binary": binary, "truncated": trunc}, nil
}

func readHead(path string, n int64) ([]byte, error) {
	f, err := hostOpen(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

// ---------- files ----------

type fileNode struct {
	Name     string      `json:"name"`
	Path     string      `json:"path"`
	Type     string      `json:"type"`
	Size     int64       `json:"size,omitempty"`
	Children []*fileNode `json:"children,omitempty"`
}

var hiddenTree = map[string]bool{".git": true, "node_modules": true, ".next": true, "dist": true, "build": true, "target": true, "vendor": true, "__pycache__": true, ".venv": true, ".cache": true}

// Files returns the session folder as a tree (bounded).
func (e *Engine) Files(id string) (map[string]any, error) {
	s, ok := e.Session(id)
	if !ok {
		return nil, errNotFound
	}
	count := 0
	var walk func(dir, rel string, depth int) []*fileNode
	walk = func(dir, rel string, depth int) []*fileNode {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		sort.Slice(ents, func(i, j int) bool {
			if ents[i].IsDir() != ents[j].IsDir() {
				return ents[i].IsDir()
			}
			return strings.ToLower(ents[i].Name()) < strings.ToLower(ents[j].Name())
		})
		var out []*fileNode
		for _, en := range ents {
			if count >= 5000 {
				break
			}
			name := en.Name()
			if hiddenTree[name] || (strings.HasPrefix(name, ".") && name != ".github" && name != ".claude") {
				continue
			}
			p := filepath.ToSlash(filepath.Join(rel, name))
			count++
			if en.Type()&os.ModeSymlink != 0 {
				out = append(out, &fileNode{Name: name, Path: p, Type: "file"})
				continue
			}
			if en.IsDir() {
				n := &fileNode{Name: name, Path: p, Type: "directory"}
				if depth < 6 {
					n.Children = walk(filepath.Join(dir, name), p, depth+1)
				}
				out = append(out, n)
				continue
			}
			info, _ := en.Info()
			var size int64
			if info != nil {
				size = info.Size()
			}
			out = append(out, &fileNode{Name: name, Path: p, Type: "file", Size: size})
		}
		return out
	}
	tree := walk(s.WorkingDir, "", 0)
	return map[string]any{"tree": tree, "root": s.WorkingDir, "truncated": count >= 5000}, nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveSessionPath maps a path from the interface to a file inside the
// session folder (or a registered attachment).
func (e *Engine) resolveSessionPath(s Session, p string) (string, error) {
	if p == "" {
		return "", &apiError{400, "INVALID_INPUT", "path is required"}
	}
	full := p
	if !filepath.IsAbs(p) {
		full = filepath.Join(s.WorkingDir, p)
	}
	full = filepath.Clean(full)
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", &apiError{404, "NOT_FOUND", "file not found"}
	}
	root, _ := filepath.EvalSymlinks(s.WorkingDir)
	if within(root, real) || within(s.WorkingDir, real) {
		return real, nil
	}
	if s.PaneCwd != "" && within(s.PaneCwd, real) {
		return real, nil
	}
	if e.uploadsDir() != "" && within(e.uploadsDir(), real) {
		return real, nil
	}
	// Antigravity keeps the plan and task list of a conversation in its own
	// folder: the session may show those artifacts.
	if s.Mode == "antigravity" && s.ResumeSessionID != "" && !strings.ContainsAny(s.ResumeSessionID, `/\`) {
		brain := filepath.Join(antigravityDir(), "brain", s.ResumeSessionID)
		if r, err := filepath.EvalSymlinks(brain); err == nil && within(r, real) {
			return real, nil
		}
	}
	return "", &apiError{403, "FORBIDDEN", "path outside the session folder"}
}

// FileContent reads a text file for the preview.
func (e *Engine) FileContent(id, p string, lines int) (map[string]any, error) {
	s, ok := e.Session(id)
	if !ok {
		return nil, errNotFound
	}
	full, err := e.resolveSessionPath(s, p)
	if err != nil {
		return nil, err
	}
	st, err := hostStat(full)
	if err != nil || st.IsDir() {
		return nil, &apiError{404, "NOT_FOUND", "file not found"}
	}
	b, err := readHead(full, 2<<20)
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(trimPartialRune(b)) {
		return map[string]any{"binary": true, "size": st.Size(), "path": p}, nil
	}
	text := string(trimPartialRune(b))
	trunc := st.Size() > int64(len(b))
	if lines > 0 {
		parts := strings.SplitAfterN(text, "\n", lines+1)
		if len(parts) > lines {
			text = strings.Join(parts[:lines], "")
			trunc = true
		}
	}
	return map[string]any{"content": text, "size": st.Size(), "truncated": trunc, "path": p, "mtime": st.ModTime().UnixMilli()}, nil
}

func trimPartialRune(b []byte) []byte {
	for i := 0; i < 4 && len(b) > 0; i++ {
		if utf8.Valid(b) {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}

// ---------- uploads and attachments ----------

func (e *Engine) uploadsDir() string { return filepath.Join(e.cfg.Home, "uploads") }

// Attachment is a file outside the session folder the user chose to preview.
type Attachment struct {
	ID   string `json:"attachmentId"`
	Path string `json:"path"`
}

var attachments = struct {
	sync.Mutex
	m map[string]Attachment
}{m: map[string]Attachment{}}

func (e *Engine) RegisterAttachment(id, p string) (Attachment, error) {
	s, ok := e.Session(id)
	if !ok {
		return Attachment{}, errNotFound
	}
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(s.WorkingDir, p)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(full))
	if err != nil {
		return Attachment{}, &apiError{404, "NOT_FOUND", "file not found"}
	}
	st, err := hostStat(real)
	if err != nil || st.IsDir() {
		return Attachment{}, &apiError{404, "NOT_FOUND", "file not found"}
	}
	a := Attachment{ID: randomHex(12), Path: real}
	attachments.Lock()
	attachments.m[id+"/"+a.ID] = a
	attachments.Unlock()
	return a, nil
}

func (e *Engine) attachmentPath(id, aid string) (string, bool) {
	attachments.Lock()
	defer attachments.Unlock()
	a, ok := attachments.m[id+"/"+aid]
	return a.Path, ok
}

// SaveUpload stores a file pasted or dropped in the composer and returns
// the path given to the agent.
func (e *Engine) SaveUpload(id, name string, r io.Reader) (string, error) {
	s, ok := e.Session(id)
	if !ok {
		return "", errNotFound
	}
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	base = regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(base, "_")
	if base == "" || base == "." || base == "_" {
		base = "file"
	}
	dir := filepath.Join(s.WorkingDir, ".loom-uploads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		dir = filepath.Join(e.uploadsDir(), s.ID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	} else {
		ensureIgnored(dir)
	}
	dst := filepath.Join(dir, "paste-"+strconv.FormatInt(time.Now().UnixMilli(), 10)+"-"+base)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, cerr := io.Copy(f, io.LimitReader(r, 64<<20))
	if err := f.Close(); cerr == nil {
		cerr = err
	}
	if cerr != nil {
		os.Remove(dst)
		return "", cerr
	}
	return dst, nil
}

// ensureIgnored keeps the uploads folder out of git.
func ensureIgnored(dir string) {
	p := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(p); err == nil {
		return
	}
	_ = os.WriteFile(p, []byte("*\n"), 0o644)
}
