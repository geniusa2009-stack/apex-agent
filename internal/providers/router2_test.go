package providers

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func capsMock(name string, c Capabilities, steps ...MockStep) *Mock {
	return NewMock(name, c, steps...)
}

func TestContextWindowExcludesSmallModels(t *testing.T) {
	small := capsMock("small", Capabilities{Code: 0.9, ContextTokens: 1000}, MockStep{Text: "small"})
	big := capsMock("big", Capabilities{Code: 0.5, ContextTokens: 100000}, MockStep{Text: "big"})
	r := NewRouter([]Provider{small, big}, RouterOptions{}, nil, nil, nil)
	long := strings.Repeat("x", 20000)
	resp, err := r.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: long}}, TaskType: TaskCode})
	if err != nil || resp.Provider != "big" || small.CallCount() != 0 {
		t.Fatalf("long prompt must skip the small-context model: %v %+v calls=%d", err, resp, small.CallCount())
	}
}

func TestCostClassLimit(t *testing.T) {
	pricey := capsMock("pricey", Capabilities{Code: 0.95, CostClass: "high"}, MockStep{Text: "p"})
	local := capsMock("local", Capabilities{Code: 0.5, CostClass: "free"}, MockStep{Text: "l"})
	r := NewRouter([]Provider{pricey, local}, RouterOptions{MaxCostClass: "low"}, nil, nil, nil)
	resp, _ := r.Chat(context.Background(), req())
	if resp.Provider != "local" || pricey.CallCount() != 0 {
		t.Fatalf("cost limit violated: %s", resp.Provider)
	}
}

func TestQuotaRejectionFallsBackToTheNextProvider(t *testing.T) {
	// A payment-required rejection (402) is the provider's problem: the request is valid, so the next provider runs.
	paid := capsMock("paid", Capabilities{Code: 0.95}, MockStep{Err: &Error{Class: ClassQuota, Status: 402, Msg: "PAYMENT_METHOD_REQUIRED"}})
	local := capsMock("local", Capabilities{Code: 0.6}, MockStep{Text: "from local"})
	if got := classifyStatus(402); got != ClassQuota {
		t.Fatalf("classifyStatus(402) = %q, want %q", got, ClassQuota)
	}
	r := NewRouter([]Provider{paid, local}, RouterOptions{}, nil, nil, nil)
	resp, err := r.Chat(context.Background(), req())
	if err != nil {
		t.Fatalf("a quota rejection must not abort the chain: %v", err)
	}
	if resp.Provider != "local" {
		t.Fatalf("routed to %q, want the next provider", resp.Provider)
	}
}

func TestInvalidRequestIsNotFannedOut(t *testing.T) {
	a := capsMock("a", Capabilities{Code: 0.9}, MockStep{Err: &Error{Class: ClassBadRequest, Status: 400, Msg: "invalid JSON schema in request"}})
	b := capsMock("b", Capabilities{Code: 0.8}, MockStep{Text: "b"})
	c := capsMock("c", Capabilities{Code: 0.7}, MockStep{Text: "c"})
	r := NewRouter([]Provider{a, b, c}, RouterOptions{}, nil, nil, nil)
	_, err := r.Chat(context.Background(), req())
	if !errors.Is(err, ErrInvalidRequest) || b.CallCount()+c.CallCount() != 0 {
		t.Fatalf("intrinsically invalid request must stop: %v b=%d c=%d", err, b.CallCount(), c.CallCount())
	}
	// Provider-specific rejection (context length) may try exactly one other provider.
	a2 := capsMock("a2", Capabilities{Code: 0.9}, MockStep{Err: &Error{Class: ClassBadRequest, Status: 400, Msg: "maximum context length exceeded"}})
	b2 := capsMock("b2", Capabilities{Code: 0.8}, MockStep{Text: "ok"})
	r2 := NewRouter([]Provider{a2, b2}, RouterOptions{}, nil, nil, nil)
	resp, err := r2.Chat(context.Background(), req())
	if err != nil || resp.Provider != "b2" {
		t.Fatalf("context-length rejection should fall back once: %v", err)
	}
}

func TestEnableDisableAndOperational(t *testing.T) {
	a := capsMock("a", Capabilities{Code: 0.9}, MockStep{Text: "a"})
	b := capsMock("b", Capabilities{Code: 0.1}, MockStep{Text: "b"})
	r := NewRouter([]Provider{a, b}, RouterOptions{}, nil, nil, nil)
	if statusOf(r, "a").Operational {
		t.Fatal("must not claim operational before a real successful call")
	}
	r.SetEnabled("a", false)
	resp, _ := r.Chat(context.Background(), req())
	if resp.Provider != "b" || a.CallCount() != 0 || statusOf(r, "a").Enabled {
		t.Fatal("disabled provider used")
	}
	r.SetEnabled("a", true)
	r.Chat(context.Background(), req())
	if !statusOf(r, "a").Operational {
		t.Fatal("successful call should mark operational")
	}
}

func TestMeasuredSuccessOverridesPriors(t *testing.T) {
	strongPrior := capsMock("prior", Capabilities{Code: 0.9})
	proven := capsMock("proven", Capabilities{Code: 0.6})
	r := NewRouter([]Provider{strongPrior, proven}, RouterOptions{}, nil, nil, nil)
	if r.RankFor(Request{TaskType: TaskCode})[0].Name() != "prior" {
		t.Fatal("prior should win without data")
	}
	r.LoadStats([]TaskStat{{Provider: "prior", TaskType: TaskCode, Rate: 0.1, N: 20}, {Provider: "proven", TaskType: TaskCode, Rate: 0.95, N: 20}})
	if r.RankFor(Request{TaskType: TaskCode})[0].Name() != "proven" {
		t.Fatal("measured success for the task type must override capability priors")
	}
}

func TestDifficultyPrefersFastForSimpleTasks(t *testing.T) {
	fast := capsMock("fast", Capabilities{Reasoning: 0.6, SpeedClass: "fast"})
	strong := capsMock("strong", Capabilities{Reasoning: 0.9, SpeedClass: "slow"})
	r := NewRouter([]Provider{fast, strong}, RouterOptions{}, nil, nil, nil)
	if r.RankFor(Request{TaskType: TaskReasoning, Difficulty: "simple"})[0].Name() != "fast" {
		t.Fatal("simple task should prefer the fast model")
	}
	if r.RankFor(Request{TaskType: TaskReasoning, Difficulty: "hard"})[0].Name() != "strong" {
		t.Fatal("hard task should prefer the strong model")
	}
}
