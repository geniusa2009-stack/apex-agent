package security

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactor(t *testing.T) {
	r := NewRedactor("my-super-secret-value")
	in := `key=my-super-secret-value Authorization: Bearer abcdefghijklmnop gsk_ABCDEFGHIJKLMNOPQRSTUV AIzaSyA1234567890123456789012 "api_key": "zzzz1234" password=hunter22`
	out := r.Redact(in)
	for _, leak := range []string{"my-super-secret-value", "abcdefghijklmnop", "gsk_ABCDEF", "AIzaSyA123", "zzzz1234", "hunter22"} {
		if strings.Contains(out, leak) {
			t.Fatalf("leaked %q in %q", leak, out)
		}
	}
}

func TestRedactingLogger(t *testing.T) {
	var buf bytes.Buffer
	r := NewRedactor("sk-livekey-1234567890abcdef")
	log := slog.New(NewRedactingHandler(slog.NewJSONHandler(&buf, nil), r))
	log.Info("calling with sk-livekey-1234567890abcdef", "auth", "Bearer sk-livekey-1234567890abcdef", "err", errors.New("token=sk-livekey-1234567890abcdef"),
		slog.Group("g", "inner", "sk-livekey-1234567890abcdef"))
	if strings.Contains(buf.String(), "livekey") {
		t.Fatalf("secret leaked into log: %s", buf.String())
	}
}

func TestPathGuard(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	g := NewPathGuard([]string{root})
	if _, err := g.Resolve("notes/a.txt"); err != nil {
		t.Fatalf("relative path inside root rejected: %v", err)
	}
	for _, bad := range []string{"../x", "/etc/passwd", filepath.Join(root, "..", "y"), "a\x00b"} {
		if _, err := g.Resolve(bad); !errors.Is(err, ErrPathDenied) {
			t.Fatalf("%q should be denied", bad)
		}
	}
	// Symlink inside the workspace pointing outside must be denied.
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Resolve("escape/secret.txt"); !errors.Is(err, ErrPathDenied) {
		t.Fatal("symlink escape not detected")
	}
}

func TestRiskClassifiers(t *testing.T) {
	for _, s := range []string{"Delete account", "Place order", "Send", "حذف الحساب", "تأكيد الدفع", "Submit order"} {
		if !IsIrreversible(s) {
			t.Fatalf("%q should be irreversible", s)
		}
	}
	for _, s := range []string{"Search", "Next page", "Run code", "Login help"} {
		if IsIrreversible(s) {
			t.Fatalf("%q should not be irreversible", s)
		}
	}
	if !IsCredentialField("Password") || !IsCredentialField("رمز التحقق") || IsCredentialField("Email") {
		t.Fatal("credential classifier wrong")
	}
}
