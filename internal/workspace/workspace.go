// Package workspace implements workspace-aware engineering: project inspection, relevant-file retrieval,
// search/replace change sets with unified diffs, conflict detection, backups/rollback and build/test commands.
// Every path is validated against the authorized workspace roots (symlink-aware, no traversal).
package workspace

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apex-agent/apex/internal/security"
)

var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, "__pycache__": true, ".venv": true,
	"venv": true, ".dart_tool": true, "target": true, ".idea": true, ".pytest_cache": true, "coverage": true}

var langByExt = map[string]string{".go": "go", ".py": "python", ".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".ts": "typescript",
	".tsx": "typescript", ".jsx": "javascript", ".dart": "dart", ".c": "c", ".h": "c", ".cpp": "cpp", ".cc": "cpp", ".hpp": "cpp", ".sql": "sql",
	".sh": "bash", ".html": "html", ".css": "css", ".rs": "rust", ".java": "java"}

// Info describes a project.
type Info struct {
	Root       string              `json:"root"`
	Files      []string            `json:"files"`
	FileCount  int                 `json:"file_count"`
	Truncated  bool                `json:"truncated"`
	Languages  map[string]int      `json:"languages"`
	Frameworks []string            `json:"frameworks"`
	Commands   map[string][]string `json:"commands"` // build/test/lint argv
	Git        map[string]any      `json:"git,omitempty"`
	Manifests  map[string]string   `json:"manifests,omitempty"` // manifest file → short excerpt (dependencies)
}

// Manager operates on authorized workspaces.
type Manager struct {
	Guard     *security.PathGuard
	BackupDir string
	mu        sync.Mutex
	pending   map[string]*ChangeSet
}

// NewManager creates a manager; backups live under backupDir.
func NewManager(guard *security.PathGuard, backupDir string) *Manager {
	return &Manager{Guard: guard, BackupDir: backupDir, pending: map[string]*ChangeSet{}}
}

// Root resolves and validates a workspace directory.
func (m *Manager) Root(path string) (string, error) {
	p, err := m.Guard.Resolve(path)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("workspace %q is not a directory", path)
	}
	return p, nil
}

// Inspect scans the project.
func (m *Manager) Inspect(ctx context.Context, path string) (*Info, error) {
	root, err := m.Root(path)
	if err != nil {
		return nil, err
	}
	info := &Info{Root: root, Languages: map[string]int{}, Commands: map[string][]string{}, Manifests: map[string]string{}}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		info.FileCount++
		rel, _ := filepath.Rel(root, p)
		if len(info.Files) < 1500 {
			info.Files = append(info.Files, rel)
		} else {
			info.Truncated = true
		}
		if l, ok := langByExt[strings.ToLower(filepath.Ext(p))]; ok {
			info.Languages[l]++
		}
		return nil
	})
	has := func(f string) bool { _, err := os.Stat(filepath.Join(root, f)); return err == nil }
	excerpt := func(f string) string {
		b, _ := os.ReadFile(filepath.Join(root, f))
		if len(b) > 1500 {
			b = b[:1500]
		}
		return string(b)
	}
	if has("go.mod") {
		info.Frameworks = append(info.Frameworks, "go-module")
		info.Manifests["go.mod"] = excerpt("go.mod")
		info.Commands["build"] = []string{"go", "build", "./..."}
		info.Commands["test"] = []string{"go", "test", "./..."}
		info.Commands["lint"] = []string{"go", "vet", "./..."}
	}
	if has("package.json") {
		info.Frameworks = append(info.Frameworks, "node")
		info.Manifests["package.json"] = excerpt("package.json")
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
			Deps    map[string]string `json:"dependencies"`
			DevDeps map[string]string `json:"devDependencies"`
		}
		b, _ := os.ReadFile(filepath.Join(root, "package.json"))
		_ = json.Unmarshal(b, &pkg)
		for _, fw := range []string{"react", "vue", "express", "next", "vite", "typescript", "jest", "vitest"} {
			if _, ok := pkg.Deps[fw]; ok {
				info.Frameworks = append(info.Frameworks, fw)
			} else if _, ok := pkg.DevDeps[fw]; ok {
				info.Frameworks = append(info.Frameworks, fw)
			}
		}
		if _, ok := pkg.Scripts["test"]; ok && (len(pkg.Deps)+len(pkg.DevDeps) == 0 || has("node_modules")) {
			info.Commands["test"] = []string{"npm", "test", "--silent"}
		} else {
			info.Commands["test"] = []string{"node", "--test"}
		}
		if _, ok := pkg.Scripts["build"]; ok {
			info.Commands["build"] = []string{"npm", "run", "build", "--silent"}
		}
	}
	if has("pyproject.toml") || has("requirements.txt") || has("setup.py") || info.Languages["python"] > 0 && !has("go.mod") && !has("package.json") {
		info.Frameworks = append(info.Frameworks, "python")
		for _, f := range []string{"pyproject.toml", "requirements.txt"} {
			if has(f) {
				info.Manifests[f] = excerpt(f)
			}
		}
		if _, ok := info.Commands["test"]; !ok {
			info.Commands["test"] = []string{"python3", "-m", "unittest", "discover", "-v"}
		}
		info.Commands["lint"] = []string{"python3", "-m", "compileall", "-q", "."}
	}
	if has("pubspec.yaml") {
		info.Frameworks = append(info.Frameworks, "dart")
		info.Manifests["pubspec.yaml"] = excerpt("pubspec.yaml")
		info.Commands["test"] = []string{"dart", "test"}
	}
	if has("Makefile") {
		info.Frameworks = append(info.Frameworks, "make")
		if _, ok := info.Commands["test"]; !ok {
			info.Commands["test"] = []string{"make", "test"}
		}
	}
	info.Git = gitStatus(ctx, root)
	return info, nil
}

func gitStatus(ctx context.Context, root string) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain=v1", "--branch").Output()
	if err != nil {
		return nil
	}
	g := map[string]any{"is_repo": true}
	var changed []string
	for i, l := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if i == 0 && strings.HasPrefix(l, "## ") {
			g["branch"] = strings.TrimPrefix(l, "## ")
			continue
		}
		if l != "" {
			changed = append(changed, l)
		}
	}
	g["uncommitted"] = changed
	g["clean"] = len(changed) == 0
	return g
}

// RelevantFile is a retrieved file.
type RelevantFile struct {
	Path    string  `json:"path"`
	Score   float64 `json:"score"`
	Content string  `json:"content"`
	Lines   int     `json:"lines"`
}

var wordRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{2,}`)

// Relevant ranks source files by overlap with the query (identifiers, path words) and returns their contents within a budget.
func (m *Manager) Relevant(ctx context.Context, path, query string, maxFiles, budget int) ([]RelevantFile, error) {
	info, err := m.Inspect(ctx, path)
	if err != nil {
		return nil, err
	}
	terms := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(query), -1) {
		terms[w] = true
	}
	var out []RelevantFile
	for _, rel := range info.Files {
		if _, ok := langByExt[strings.ToLower(filepath.Ext(rel))]; !ok && !strings.HasSuffix(rel, ".md") && !strings.HasSuffix(rel, ".json") && !strings.HasSuffix(rel, ".toml") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(info.Root, rel))
		if err != nil || len(b) > 200_000 {
			continue
		}
		content := string(b)
		lc := strings.ToLower(content)
		score := 0.0
		for t := range terms {
			if strings.Contains(strings.ToLower(rel), t) {
				score += 3
			}
			if c := strings.Count(lc, t); c > 0 {
				score += 1 + float64(min(c, 10))*0.2
			}
		}
		if strings.Contains(rel, "_test.") || strings.HasPrefix(filepath.Base(rel), "test_") || strings.Contains(rel, ".test.") {
			score += 0.5 // tests describe expected behaviour
		}
		out = append(out, RelevantFile{Path: rel, Score: score, Content: content, Lines: strings.Count(content, "\n") + 1})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	var picked []RelevantFile
	used := 0
	for _, f := range out {
		if len(picked) >= maxFiles {
			break
		}
		if used+len(f.Content) > budget {
			continue
		}
		used += len(f.Content)
		picked = append(picked, f)
	}
	return picked, nil
}

// ---------------- change sets ----------------

// Edit is one parsed change.
type Edit struct {
	Op      string `json:"op"` // replace|create|delete
	Path    string `json:"path"`
	Search  string `json:"search,omitempty"`
	Replace string `json:"replace,omitempty"`
	Content string `json:"content,omitempty"`
}

// FileChange is the computed effect on one file.
type FileChange struct {
	Path      string `json:"path"`
	Op        string `json:"op"` // create|modify|delete
	OldHash   string `json:"old_hash"`
	NewHash   string `json:"new_hash"`
	Diff      string `json:"diff"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	old, new_ string
	abs       string
}

// ChangeSet is a previewed, not-yet-applied set of changes.
type ChangeSet struct {
	ID        string       `json:"id"`
	Root      string       `json:"root"`
	Files     []FileChange `json:"files"`
	Deletes   int          `json:"deletes"`
	CreatedAt time.Time    `json:"created_at"`
	Applied   bool         `json:"applied"`
	BackupDir string       `json:"backup_dir,omitempty"`
}

var (
	fileHdr   = regexp.MustCompile(`(?m)^(?:FILE|NEW FILE|DELETE FILE):\s*(.+?)\s*$`)
	blockRe   = regexp.MustCompile("(?s)<<<<<<< SEARCH\n(.*?)\n?=======\n(.*?)\n?>>>>>>> REPLACE")
	fenceBody = regexp.MustCompile("(?s)```[A-Za-z0-9_+-]*\n(.*?)\n?```")
)

// ParseEdits parses the model's edit format:
//
//	FILE: path            followed by one or more SEARCH/REPLACE blocks
//	NEW FILE: path        followed by a fenced code block with the full content
//	DELETE FILE: path
func ParseEdits(text string) ([]Edit, error) {
	idx := fileHdr.FindAllStringSubmatchIndex(text, -1)
	if len(idx) == 0 {
		return nil, errors.New("no FILE:/NEW FILE:/DELETE FILE: sections found")
	}
	var edits []Edit
	for i, m := range idx {
		header := text[m[0]:m[1]]
		path := strings.Trim(text[m[2]:m[3]], "`'\" ")
		end := len(text)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		body := text[m[1]:end]
		switch {
		case strings.HasPrefix(header, "DELETE FILE"):
			edits = append(edits, Edit{Op: "delete", Path: path})
		case strings.HasPrefix(header, "NEW FILE"):
			fb := fenceBody.FindStringSubmatch(body)
			if fb == nil {
				return nil, fmt.Errorf("NEW FILE %s has no fenced content", path)
			}
			edits = append(edits, Edit{Op: "create", Path: path, Content: fb[1] + "\n"})
		default:
			blocks := blockRe.FindAllStringSubmatch(body, -1)
			if len(blocks) == 0 {
				return nil, fmt.Errorf("FILE %s has no SEARCH/REPLACE blocks", path)
			}
			for _, b := range blocks {
				edits = append(edits, Edit{Op: "replace", Path: path, Search: b[1], Replace: b[2]})
			}
		}
	}
	return edits, nil
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "cs_" + hex.EncodeToString(b)
}

// Preview validates paths, applies edits in memory and produces diffs. Nothing is written.
func (m *Manager) Preview(path string, edits []Edit) (*ChangeSet, error) {
	root, err := m.Root(path)
	if err != nil {
		return nil, err
	}
	files := map[string]*FileChange{}
	var order []string
	for _, e := range edits {
		if filepath.IsAbs(e.Path) || strings.Contains(e.Path, "..") || strings.ContainsRune(e.Path, 0) {
			return nil, fmt.Errorf("%w: edit path %q must be relative and inside the workspace", security.ErrPathDenied, e.Path)
		}
		abs, err := m.Guard.Resolve(filepath.Join(root, e.Path))
		if err != nil || !(abs == root || strings.HasPrefix(abs, root+string(os.PathSeparator))) {
			return nil, fmt.Errorf("%w: %s", security.ErrPathDenied, e.Path)
		}
		fc := files[e.Path]
		if fc == nil {
			b, rerr := os.ReadFile(abs)
			exists := rerr == nil
			fc = &FileChange{Path: e.Path, abs: abs, old: string(b)}
			if exists {
				fc.OldHash, fc.Op = hash(fc.old), "modify"
			} else {
				fc.Op = "create"
			}
			fc.new_ = fc.old
			files[e.Path] = fc
			order = append(order, e.Path)
		}
		switch e.Op {
		case "delete":
			if fc.OldHash == "" {
				return nil, fmt.Errorf("cannot delete %s: file does not exist", e.Path)
			}
			fc.Op, fc.new_ = "delete", ""
		case "create":
			if fc.OldHash != "" {
				return nil, fmt.Errorf("NEW FILE %s already exists; use FILE with SEARCH/REPLACE to modify it", e.Path)
			}
			fc.new_ = e.Content
		case "replace":
			if fc.Op == "create" && fc.old == "" && fc.new_ == "" {
				return nil, fmt.Errorf("FILE %s does not exist", e.Path)
			}
			n := strings.Count(fc.new_, e.Search)
			if e.Search == "" || n == 0 {
				return nil, fmt.Errorf("SEARCH block not found in %s (it must match the file exactly)", e.Path)
			}
			if n > 1 {
				return nil, fmt.Errorf("SEARCH block matches %d places in %s; include more context", n, e.Path)
			}
			fc.new_ = strings.Replace(fc.new_, e.Search, e.Replace, 1)
		default:
			return nil, fmt.Errorf("unknown edit op %q", e.Op)
		}
	}
	cs := &ChangeSet{ID: newID(), Root: root, CreatedAt: time.Now()}
	for _, p := range order {
		fc := files[p]
		if fc.Op == "modify" && fc.new_ == fc.old {
			continue
		}
		fc.NewHash = hash(fc.new_)
		fc.Diff, fc.Added, fc.Removed = UnifiedDiff(p, fc.old, fc.new_)
		if fc.Op == "delete" {
			cs.Deletes++
		}
		cs.Files = append(cs.Files, *fc)
	}
	if len(cs.Files) == 0 {
		return nil, errors.New("the edits change nothing")
	}
	m.mu.Lock()
	m.pending[cs.ID] = cs
	m.mu.Unlock()
	return cs, nil
}

// ErrConflict means a file changed on disk after the preview (e.g. edited by the user).
var ErrConflict = errors.New("file changed since the preview; not overwriting user modifications")

// Apply writes a previewed change set after re-checking every file, backing up originals first.
func (m *Manager) Apply(id string) (*ChangeSet, error) {
	m.mu.Lock()
	cs := m.pending[id]
	m.mu.Unlock()
	if cs == nil {
		return nil, fmt.Errorf("unknown change set %s", id)
	}
	if cs.Applied {
		return cs, nil
	}
	for _, f := range cs.Files {
		b, err := os.ReadFile(f.abs)
		cur := ""
		if err == nil {
			cur = hash(string(b))
		}
		if cur != f.OldHash {
			return nil, fmt.Errorf("%w: %s", ErrConflict, f.Path)
		}
	}
	cs.BackupDir = filepath.Join(m.BackupDir, cs.ID)
	if err := os.MkdirAll(cs.BackupDir, 0o700); err != nil {
		return nil, err
	}
	manifest := []map[string]string{}
	for i, f := range cs.Files {
		// Hashes let Rollback refuse to overwrite edits made after the apply (and skip files never written).
		entry := map[string]string{"path": f.Path, "op": f.Op, "old_hash": f.OldHash, "new_hash": f.NewHash}
		if f.Op == "delete" {
			entry["new_hash"] = ""
		}
		if f.Op != "create" {
			bk := filepath.Join(cs.BackupDir, fmt.Sprintf("%03d.orig", i))
			if err := os.WriteFile(bk, []byte(f.old), 0o600); err != nil {
				return nil, err
			}
			entry["backup"] = bk
		}
		manifest = append(manifest, entry)
	}
	mb, _ := json.MarshalIndent(map[string]any{"root": cs.Root, "files": manifest, "created_at": cs.CreatedAt}, "", "  ")
	if err := os.WriteFile(filepath.Join(cs.BackupDir, "manifest.json"), mb, 0o600); err != nil {
		return nil, err
	}
	for _, f := range cs.Files {
		var err error
		switch f.Op {
		case "delete":
			err = os.Remove(f.abs)
		default:
			if err = os.MkdirAll(filepath.Dir(f.abs), 0o755); err == nil {
				err = writeAtomic(f.abs, f.new_)
			}
		}
		if err != nil {
			_ = m.Rollback(cs.ID)
			return nil, fmt.Errorf("apply %s failed (rolled back): %w", f.Path, err)
		}
	}
	cs.Applied = true
	return cs, nil
}

func writeAtomic(path, content string) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp := path + ".apex-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Rollback restores the files of an applied change set from its backup manifest.
func (m *Manager) Rollback(id string) error {
	dir := filepath.Join(m.BackupDir, filepath.Base(id))
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return fmt.Errorf("no rollback point for %s", id)
	}
	var man struct {
		Root  string              `json:"root"`
		Files []map[string]string `json:"files"`
	}
	if err := json.Unmarshal(b, &man); err != nil {
		return err
	}
	if _, err := m.Root(man.Root); err != nil {
		return err
	}
	// Check every file before touching any: a file edited after the apply is a conflict (nothing is written).
	skip := map[int]bool{}
	for i, f := range man.Files {
		abs, err := m.Guard.Resolve(filepath.Join(man.Root, f["path"]))
		if err != nil {
			return err
		}
		newH, hasNew := f["new_hash"]
		if !hasNew {
			continue // manifest from before hashes were recorded
		}
		cur := ""
		if b, err := os.ReadFile(abs); err == nil {
			cur = hash(string(b))
		}
		switch cur {
		case newH:
		case f["old_hash"]:
			skip[i] = true // already in its original state (e.g. never written by a failed apply)
		default:
			return fmt.Errorf("%w: %s was modified after the change was applied; not rolling back", ErrConflict, f["path"])
		}
	}
	for i, f := range man.Files {
		if skip[i] {
			continue
		}
		abs, err := m.Guard.Resolve(filepath.Join(man.Root, f["path"]))
		if err != nil {
			return err
		}
		switch f["op"] {
		case "create":
			_ = os.Remove(abs)
		default:
			orig, err := os.ReadFile(f["backup"])
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return err
			}
			if err := writeAtomic(abs, string(orig)); err != nil {
				return err
			}
		}
	}
	m.mu.Lock()
	if cs := m.pending[id]; cs != nil {
		cs.Applied = false
	}
	m.mu.Unlock()
	return nil
}

// Pending returns a previewed change set.
func (m *Manager) Pending(id string) *ChangeSet {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending[id]
}

// ---------------- unified diff ----------------

// UnifiedDiff returns a unified diff (3 lines of context) and added/removed counts.
func UnifiedDiff(path, a, b string) (string, int, int) {
	al, bl := splitLines(a), splitLines(b)
	ops := lcsDiff(al, bl)
	added, removed := 0, 0
	for _, o := range ops {
		if o.k == '+' {
			added++
		} else if o.k == '-' {
			removed++
		}
	}
	var sb strings.Builder
	from, to := "a/"+path, "b/"+path
	if a == "" {
		from = "/dev/null"
	}
	if b == "" {
		to = "/dev/null"
	}
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", from, to)
	const ctx = 3
	i := 0
	for i < len(ops) {
		if ops[i].k == ' ' {
			i++
			continue
		}
		start := max(0, i-ctx)
		end := i
		for end < len(ops) {
			if ops[end].k != ' ' {
				end++
				continue
			}
			j := end
			for j < len(ops) && ops[j].k == ' ' && j-end < 2*ctx {
				j++
			}
			if j < len(ops) && ops[j].k != ' ' && j-end < 2*ctx {
				end = j
				continue
			}
			end = min(len(ops), end+ctx)
			break
		}
		aStart, bStart, aN, bN := 0, 0, 0, 0
		for _, o := range ops[:start] {
			if o.k != '+' {
				aStart++
			}
			if o.k != '-' {
				bStart++
			}
		}
		for _, o := range ops[start:end] {
			if o.k != '+' {
				aN++
			}
			if o.k != '-' {
				bN++
			}
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", aStart+1, aN, bStart+1, bN)
		for _, o := range ops[start:end] {
			sb.WriteByte(o.k)
			sb.WriteString(o.s)
			sb.WriteByte('\n')
		}
		i = end
	}
	return sb.String(), added, removed
}

type dop struct {
	k byte
	s string
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func lcsDiff(a, b []string) []dop {
	n, m := len(a), len(b)
	if n*m > 8_000_000 { // very large files: whole-file replacement diff
		var out []dop
		for _, x := range a {
			out = append(out, dop{'-', x})
		}
		for _, y := range b {
			out = append(out, dop{'+', y})
		}
		return out
	}
	dp := make([][]int32, n+1)
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []dop
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			out = append(out, dop{' ', a[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			out = append(out, dop{'-', a[i]})
			i++
		default:
			out = append(out, dop{'+', b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, dop{'-', a[i]})
	}
	for ; j < m; j++ {
		out = append(out, dop{'+', b[j]})
	}
	return out
}
