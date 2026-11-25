// Package security holds secret redaction, workspace path guards and risk policy.
package security

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// ---------- Secret redaction ----------

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._\-]{8,}`),
	regexp.MustCompile(`gsk_[A-Za-z0-9]{16,}`),                // Groq
	regexp.MustCompile(`AIza[0-9A-Za-z_\-]{20,}`),              // Google
	regexp.MustCompile(`sk-[A-Za-z0-9_\-]{16,}`),               // generic OpenAI-style
	regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password|passwd|otp|cookie|session[_-]?id)(["'\s:=]+)([^\s"'&,}]{4,})`),
	regexp.MustCompile(`(?i)x-goog-api-key:\s*\S+`),
}

// Redactor replaces known secret values and secret-looking patterns.
type Redactor struct {
	mu     sync.RWMutex
	values []string
}

// NewRedactor returns a redactor seeded with exact secret values.
func NewRedactor(values ...string) *Redactor {
	r := &Redactor{}
	r.Add(values...)
	return r
}

// Add registers additional exact secret values (ignores short values).
func (r *Redactor) Add(values ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range values {
		if len(v) >= 6 {
			r.values = append(r.values, v)
		}
	}
	sort.Slice(r.values, func(i, j int) bool { return len(r.values[i]) > len(r.values[j]) })
}

// Redact returns s with secrets masked.
func (r *Redactor) Redact(s string) string {
	if r != nil {
		r.mu.RLock()
		for _, v := range r.values {
			s = strings.ReplaceAll(s, v, "[REDACTED]")
		}
		r.mu.RUnlock()
	}
	for i, re := range secretPatterns {
		if i == 4 {
			s = re.ReplaceAllString(s, "$1$2[REDACTED]")
			continue
		}
		s = re.ReplaceAllString(s, "[REDACTED]")
	}
	return s
}

// RedactingHandler wraps a slog.Handler and redacts message and string attributes.
type RedactingHandler struct {
	inner slog.Handler
	r     *Redactor
}

// NewRedactingHandler wraps h.
func NewRedactingHandler(h slog.Handler, r *Redactor) *RedactingHandler {
	return &RedactingHandler{inner: h, r: r}
}

func (h *RedactingHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *RedactingHandler) Handle(ctx context.Context, rec slog.Record) error {
	nr := slog.NewRecord(rec.Time, rec.Level, h.r.Redact(rec.Message), rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		nr.AddAttrs(h.redactAttr(a))
		return true
	})
	return h.inner.Handle(ctx, nr)
}

func (h *RedactingHandler) redactAttr(a slog.Attr) slog.Attr {
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, h.r.Redact(a.Value.String()))
	case slog.KindGroup:
		attrs := a.Value.Group()
		out := make([]any, 0, len(attrs))
		for _, g := range attrs {
			out = append(out, h.redactAttr(g))
		}
		return slog.Group(a.Key, out...)
	case slog.KindAny:
		if err, ok := a.Value.Any().(error); ok {
			return slog.String(a.Key, h.r.Redact(err.Error()))
		}
	}
	return a
}

func (h *RedactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	red := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		red[i] = h.redactAttr(a)
	}
	return &RedactingHandler{inner: h.inner.WithAttrs(red), r: h.r}
}

func (h *RedactingHandler) WithGroup(name string) slog.Handler {
	return &RedactingHandler{inner: h.inner.WithGroup(name), r: h.r}
}

// ---------- Workspace path guard ----------

// ErrPathDenied is returned for paths outside the configured workspace.
var ErrPathDenied = errors.New("path is outside the permitted workspace")

// PathGuard restricts file operations to configured roots.
type PathGuard struct{ roots []string }

// NewPathGuard creates the guard and ensures roots exist.
func NewPathGuard(roots []string) *PathGuard {
	g := &PathGuard{}
	for _, r := range roots {
		abs, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		_ = os.MkdirAll(abs, 0o755)
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			abs = real
		}
		g.roots = append(g.roots, abs)
	}
	return g
}

// Roots returns the permitted roots.
func (g *PathGuard) Roots() []string { return append([]string(nil), g.roots...) }

// Resolve maps p (absolute, or relative to the first root) to a permitted absolute path.
// Symlinks are resolved so a link cannot escape the workspace.
func (g *PathGuard) Resolve(p string) (string, error) {
	if len(g.roots) == 0 {
		return "", ErrPathDenied
	}
	if strings.ContainsRune(p, 0) {
		return "", ErrPathDenied
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(g.roots[0], p)
	}
	p = filepath.Clean(p)
	// Resolve the deepest existing ancestor to defeat symlink escapes.
	check := p
	suffix := ""
	for {
		if real, err := filepath.EvalSymlinks(check); err == nil {
			check = filepath.Join(real, suffix)
			break
		}
		parent := filepath.Dir(check)
		if parent == check {
			break
		}
		suffix = filepath.Join(filepath.Base(check), suffix)
		check = parent
	}
	for _, r := range g.roots {
		if check == r || strings.HasPrefix(check, r+string(os.PathSeparator)) {
			return check, nil
		}
	}
	return "", ErrPathDenied
}

// ---------- Risk policy ----------

// Permission levels for tools, ordered by risk.
const (
	PermRead        = "read"
	PermCompute     = "compute"     // sandboxed execution
	PermNetwork     = "network"     // outbound HTTP reads
	PermWrite       = "write"       // workspace writes
	PermBrowser     = "browser"     // state-changing browser interaction
	PermDestructive = "destructive" // irreversible; always needs approval
)

var irreversible = regexp.MustCompile(`(?i)\b(delete|remove|erase|destroy|drop|pay|purchase|buy|checkout|place order|order now|transfer|send|publish|post|submit order|confirm|unsubscribe|close account|deactivate)\b|حذف|إزالة|ادفع|دفع|شراء|اشتر|إرسال|ارسال|نشر|تأكيد|تحويل`)

// IsIrreversible reports whether a visible control label looks irreversible.
func IsIrreversible(label string) bool { return irreversible.MatchString(label) }

var credentialField = regexp.MustCompile(`(?i)pass(word)?|otp|one[- ]time|2fa|mfa|cvv|card number|ssn|token|secret|كلمة المرور|رمز التحقق`)

// IsCredentialField reports whether a form field label/name refers to credentials.
func IsCredentialField(label string) bool { return credentialField.MatchString(label) }
