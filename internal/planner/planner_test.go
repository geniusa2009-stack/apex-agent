package planner

import (
	"context"
	"strings"
	"testing"

	"github.com/apex-agent/apex/internal/providers"
)

func TestUnderstandEnglishAndArabic(t *testing.T) {
	cases := []struct {
		in, intent, lang, plang string
	}{
		{"hello", IntentGreeting, "en", ""},
		{"مرحبا", IntentGreeting, "ar", ""},
		{"Write a Python function that checks if a number is prime", IntentCodeGenerate, "en", "python"},
		{"اكتب دالة بايثون تتحقق من أن الرقم أولي", IntentCodeGenerate, "ar", "python"},
		{"implement binary search in Go", IntentCodeGenerate, "en", "go"},
		{"run this:\n```python\nprint(1+1)\n```", IntentCodeRun, "en", "python"},
		{"شغل هذا الكود:\n```js\nconsole.log(2)\n```", IntentCodeRun, "ar", "javascript"},
		{"Why does this fail?\n```python\nprint(x)\n```\nNameError: name 'x' is not defined", IntentCodeDebug, "en", "python"},
		{"اشرح هذا الكود\n```c\nint main(){return 0;}\n```", IntentCodeExplain, "ar", "c"},
		{"write unit tests for this\n```python\ndef add(a,b): return a+b\n```", IntentCodeExplain, "en", "python"},
		{"search for the latest Go release notes", IntentResearch, "en", "go"},
		{"ابحث عن ميزات بايثون 3.13", IntentResearch, "ar", "python"},
		{"open https://example.com and click \"More information\"", IntentBrowse, "en", ""},
		{"https://example.com", IntentBrowse, "en", ""},
		{"On the current QUREO page, inspect the visible Python exercise", IntentBrowse, "en", "python"},
		{"في الصفحة الحالية افتح التمرين الظاهر", IntentBrowse, "ar", ""},
		{"what do you remember about linked lists", IntentMemory, "en", ""},
		{"explain recursion", IntentGeneral, "en", ""},
		{"validate this\n```sql\nselec * frm t;\n```", IntentCodeValidate, "en", "sql"},
	}
	for _, c := range cases {
		u := Understand(c.in)
		if u.Intent != c.intent || u.Lang != c.lang || (c.plang != "" && u.Language != c.plang) {
			t.Errorf("Understand(%q) = intent=%s lang=%s plang=%s; want %s %s %s", c.in, u.Intent, u.Lang, u.Language, c.intent, c.lang, c.plang)
		}
	}
}

func TestBrowserActionParsing(t *testing.T) {
	u := Understand(`go to https://example.com/login then type "alice" into "Username" then click "Sign in"`)
	if u.Intent != IntentBrowse || len(u.Actions) != 2 {
		t.Fatalf("got %+v", u)
	}
	if u.Actions[0].Action != "fill" || u.Actions[0].Value != "alice" || u.Actions[0].Target["name"] != "Username" {
		t.Fatalf("fill parsed wrong: %+v", u.Actions[0])
	}
	if u.Actions[1].Action != "click" || u.Actions[1].Target["name"] != "Sign in" {
		t.Fatalf("click parsed wrong: %+v", u.Actions[1])
	}
	ar := Understand(`افتح https://example.com ثم انقر على "تسجيل الدخول"`)
	if len(ar.Actions) != 1 || ar.Actions[0].Target["name"] != "تسجيل الدخول" {
		t.Fatalf("arabic action parse: %+v", ar.Actions)
	}
}

func tools(p *Plan) string {
	var n []string
	for _, s := range p.Steps {
		n = append(n, s.Tool)
	}
	return strings.Join(n, ",")
}

func TestPlanToolSelection(t *testing.T) {
	cases := map[string]string{
		"Write a Python function that reverses a string":          "memory.lookup,llm.code,code.run,llm.tests,code.run,answer.compose",
		"write an html page with a title":                         "memory.lookup,llm.code,code.validate,answer.compose",
		"run this:\n```python\nprint(1)\n```":                     "code.validate,code.run,answer.compose",
		"search for python asyncio TaskGroup documentation":       "memory.search,research.gather,llm.summarize,answer.compose",
		"open https://example.com and click \"More information\"": "browser.navigate,browser.observe,browser.act,browser.observe,answer.compose",
		"hello":             "answer.compose",
		"explain recursion": "memory.search,llm.answer,answer.compose",
	}
	for in, want := range cases {
		if got := tools(Build(Understand(in))); got != want {
			t.Errorf("plan(%q) = %s; want %s", in, got, want)
		}
	}
}

func TestQureoCurrentPageUsesEvidencePlanNotAutopilot(t *testing.T) {
	p := Build(Understand("On the current QUREO page, inspect the visible Python exercise"))
	if p.Strategy != "qureo-evidence-first" {
		t.Fatalf("strategy = %q", p.Strategy)
	}
	if got, want := tools(p), "browser.observe,qureo.current_context,qureo.search_curriculum,llm.answer,answer.compose"; got != want {
		t.Fatalf("tools = %s; want %s", got, want)
	}
	if got, want := p.Steps[1].From["url"], "obs.page.url"; got != want {
		t.Fatalf("QUREO context must consume observed page URL: %q", got)
	}
}

func TestPlanStepsReferenceEarlierOutputs(t *testing.T) {
	p := Build(Understand("Write a Python function that reverses a string"))
	if p.Steps[2].From["code"] != "gen.code" {
		t.Fatal("test step must consume generated code")
	}
}

func TestActionFingerprintStable(t *testing.T) {
	a := ActionFingerprint("code.run", map[string]any{"code": "x", "language": "python"})
	b := ActionFingerprint("code.run", map[string]any{"language": "python", "code": "x"})
	c := ActionFingerprint("code.run", map[string]any{"language": "python", "code": "y"})
	if a != b || a == c {
		t.Fatal("fingerprint must be order-independent and content-sensitive")
	}
}

type fakeLLM struct{ text string }

func (f fakeLLM) Chat(ctx context.Context, r providers.Request) (*providers.Response, error) {
	return &providers.Response{Text: f.text}, nil
}
func (f fakeLLM) AnyAvailable() bool { return true }

func TestRefineValidatesLLMOutput(t *testing.T) {
	u := Understand("binary heaps")
	if u.Confidence >= 0.6 {
		t.Skip("deterministic classifier already confident")
	}
	r := Refine(context.Background(), fakeLLM{`{"intent":"research","language":"","query":"binary heap data structure"}`}, u)
	if r.Intent != IntentResearch || r.Method != "llm" || r.Query != "binary heap data structure" {
		t.Fatalf("%+v", r)
	}
	bad := Refine(context.Background(), fakeLLM{`{"intent":"rm -rf","language":""}`}, u)
	if bad.Intent != u.Intent {
		t.Fatal("invalid LLM intent must be ignored")
	}
	noCode := Refine(context.Background(), fakeLLM{`{"intent":"code_run"}`}, u)
	if noCode.Intent == IntentCodeRun {
		t.Fatal("code_run without code must be rejected")
	}
}
