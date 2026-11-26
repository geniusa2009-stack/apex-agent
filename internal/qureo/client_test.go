package qureo

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientUsesServiceContractAndBearerToken(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-token" {
			t.Errorf("missing token")
		}
		paths = append(paths, r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "cookie") {
			t.Error("browser secrets must never be forwarded")
		}
		switch r.URL.Path {
		case "/api/v1/service/context":
			io.WriteString(w, `{"matched":true,"lesson":{"id":7,"title":"Variables"},"topics":["variables"],"evidence":[]}`)
		case "/api/v1/service/curriculum/search":
			io.WriteString(w, `{"results":[{"lesson_id":7,"title":"Variables"}]}`)
		case "/api/v1/service/lessons/7/evidence":
			io.WriteString(w, `{"lesson":{"id":7,"title":"Variables"},"topics":[],"exercises":[],"evidence":[]}`)
		case "/api/v1/service/attempts":
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"recorded":true,"fingerprint":"abc","verification_result":"verified","human_mastery":false}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "local-token")
	ctx := context.Background()
	if out, err := c.CurrentContext(ctx, "https://me-tp.qureo.education/lesson/7", "Variables", "visible text"); err != nil || !out.Matched || out.Lesson.ID != 7 {
		t.Fatalf("context: %v %+v", err, out)
	}
	if out, err := c.SearchCurriculum(ctx, "variables", "", 0, 3); err != nil || len(out) != 1 || out[0].LessonID != 7 {
		t.Fatalf("search: %v %+v", err, out)
	}
	if out, err := c.LessonEvidence(ctx, 7, "print"); err != nil || out.Lesson.ID != 7 {
		t.Fatalf("evidence: %v %+v", err, out)
	}
	if out, err := c.RecordAttempt(ctx, Attempt{QuestionText: "q", ProposedSolution: "print(1)", VerificationResult: "verified"}); err != nil || !out.Recorded || out.HumanMastery {
		t.Fatalf("attempt: %v %+v", err, out)
	}
	if len(paths) != 4 {
		t.Fatalf("paths=%v", paths)
	}
}

func TestClientRequiresToken(t *testing.T) {
	if _, err := New("http://127.0.0.1:8080", "").CurrentContext(context.Background(), "", "", ""); err == nil {
		t.Fatal("must require service token")
	}
}
