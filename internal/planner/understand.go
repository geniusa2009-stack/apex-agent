// Package planner turns a natural-language request (Arabic or English) into an Understanding and a typed Plan.
// Simple requests are handled deterministically; ambiguous ones may use an LLM, whose output is validated.
package planner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/apex-agent/apex/internal/providers"
)

// Intents.
const (
	IntentGreeting     = "greeting"
	IntentCodeRun      = "code_run"
	IntentCodeValidate = "code_validate"
	IntentCodeGenerate = "code_generate"
	IntentCodeDebug    = "code_debug"
	IntentCodeExplain  = "code_explain" // explain / review / refactor / tests / performance / compare
	IntentResearch     = "research"
	IntentBrowse       = "browse"
	IntentMemory       = "memory_query"
	IntentGeneral      = "general"
	IntentCodeProject  = "code_project" // multi-file change in an authorized workspace
)

// AllIntents is the closed set the LLM classifier may return.
var AllIntents = []string{IntentCodeProject, IntentGreeting, IntentCodeRun, IntentCodeValidate, IntentCodeGenerate, IntentCodeDebug, IntentCodeExplain,
	IntentResearch, IntentBrowse, IntentMemory, IntentGeneral}

// BrowserAction is a parsed user-requested browser interaction.
type BrowserAction struct {
	Action string         `json:"action"`
	Target map[string]any `json:"target,omitempty"`
	Value  string         `json:"value,omitempty"`
	Expect map[string]any `json:"expect,omitempty"`
}

// Understanding is the typed output of the UNDERSTAND stage.
type Understanding struct {
	Intent       string          `json:"intent"`
	SubType      string          `json:"sub_type,omitempty"` // explain|review|refactor|tests|performance|compare
	Lang         string          `json:"lang"`               // ar|en (natural language)
	Language     string          `json:"language,omitempty"` // programming language
	Code         string          `json:"code,omitempty"`
	Stdin        string          `json:"stdin,omitempty"`
	URLs         []string        `json:"urls,omitempty"`
	Query        string          `json:"query"`
	Outcome      string          `json:"outcome"`
	Constraints  []string        `json:"constraints,omitempty"`
	Actions      []BrowserAction `json:"actions,omitempty"`
	Normalized   string          `json:"normalized,omitempty"` // English gloss of Arabic programming vocabulary (original text kept)
	Workspace    string          `json:"workspace,omitempty"`  // project directory for multi-file engineering
	Objective    string          `json:"objective,omitempty"`
	Autonomous   bool            `json:"autonomous,omitempty"`
	StartCurrent bool            `json:"start_current,omitempty"`
	Qureo        bool            `json:"qureo,omitempty"`
	ErrorText    string          `json:"error_text,omitempty"`
	Confidence   float64         `json:"confidence"`
	Method       string          `json:"method"` // deterministic|llm
}

var (
	fenceRe  = regexp.MustCompile("(?s)```([A-Za-z0-9_+#-]*)[ \t]*\n(.*?)```")
	urlRe    = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	quotedRe = regexp.MustCompile(`["“”«»'‘’]([^"“”«»'‘’]{1,200})["“”«»'‘’]`)
	traceRe  = regexp.MustCompile(`(?i)(traceback \(most recent call last\)|exception|error:|panic:|segmentation fault|undefined reference|TypeError|NameError|SyntaxError|ReferenceError|at .+:\d+:\d+)`)
)

type kw struct {
	intent string
	sub    string
	words  []string
}

// Keyword table (English + Arabic). Order matters: first match wins for ties.
var keywordTable = []kw{
	{IntentCodeDebug, "", []string{"debug", "fix", "bug", "doesn't work", "does not work", "not working", "traceback", "stack trace", "why does", "error", "exception", "crash",
		"أصلح", "اصلح", "صحح", "خطأ", "خطا", "مشكلة", "لا يعمل", "لماذا يفشل", "تتبع", "memory leak", "leak", "صلح", "صلحه", "صلحلي", "ايرور", "إيرور", "بيطلع", "مش شغال", "بيضرب", "غلط", "تسريب"}},
	{IntentCodeRun, "", []string{"run this", "run the", "execute", "run it", "what does this print", "what is the output", "output of",
		"شغل", "شغّل", "نفذ", "نفّذ", "ما ناتج", "ما مخرجات", "شغله", "جرب الكود", "نفذه", "بيطبع ايه"}},
	{IntentCodeValidate, "", []string{"validate", "check syntax", "syntax check", "is this valid", "lint",
		"تحقق من", "صحة الكود", "افحص"}},
	{IntentCodeExplain, "tests", []string{"unit test", "unit tests", "write tests", "test cases", "اختبارات", "اختبار وحدة", "تيست", "تستات", "generate tests"}},
	{IntentCodeExplain, "refactor", []string{"refactor", "clean up", "improve this code", "أعد هيكلة", "اعد هيكلة", "حسّن الكود", "حسن الكود", "نضف الكود", "نظف الكود", "رتب الكود"}},
	{IntentCodeExplain, "performance", []string{"performance", "optimize", "optimise", "complexity", "big o", "faster", "الأداء", "اداء", "أداء", "حسن أداء", "حسن اداء", "تحسين", "أسرع", "التعقيد", "slow", "بطيء", "بطيئة", "بطيئه", "بطئ", "اسرع", "سرع"}},
	{IntentCodeExplain, "compare", []string{"compare", "versus", " vs ", "difference between", "قارن", "الفرق بين", "مقارنة"}},
	{IntentCodeExplain, "review", []string{"review", "راجع", "مراجعة"}},
	{IntentCodeExplain, "explain", []string{"explain", "what does this", "how does this", "walk me through", "اشرح", "وضح", "ماذا يفعل", "كيف يعمل", "اشرحلي", "فهمني", "بيعمل ايه", "يعني ايه"}},
	{IntentCodeGenerate, "", []string{"write a", "write me", "write code", "implement", "create a function", "create a program", "generate", "build a", "code for", "function that", "program that", "script that",
		"اكتب", "أنشئ", "انشئ", "برمج", "دالة", "برنامج", "سكربت", "كود ل", "اكتبلي", "اعملي", "اعمل دالة", "اعمل كود", "اعمل برنامج", "عايز كود", "عاوز كود", "محتاج كود", "ابنيلي", "write code", "create an", "make a function"}},
	{IntentResearch, "", []string{" search for", " search the", "search online", "web search", " research ", "research:", "look up", "find information", "latest", "documentation for", "docs for", "what's new", "release notes", "according to",
		"ابحث", "بحث عن", "معلومات عن", "آخر", "أحدث", "التوثيق", "وثائق"}},
	{IntentMemory, "", []string{"what do you remember", "from memory", "have you solved", "previous solution", "in your memory",
		"ماذا تتذكر", "من الذاكرة", "هل حللت", "الحلول السابقة"}},
}

var browseWords = []string{"open", "go to", "visit", "navigate", "browse", "click", "press", "fill", "type", "select", "submit", "scroll", "on the page", "website",
	"افتح", "اذهب", "زر", "تصفح", "انقر", "اضغط", "املأ", "اختر", "الموقع", "الصفحة"}

var greetingWords = []string{"hi", "hello", "hey", "good morning", "good evening", "مرحبا", "مرحباً", "السلام عليكم", "اهلا", "أهلا", "صباح الخير", "مساء الخير"}

var langWords = map[string][]string{
	"python": {"python", "py", "بايثون"}, "javascript": {"javascript", "js", "node", "جافاسكربت"}, "typescript": {"typescript", "ts", "تايب سكربت"},
	"go": {"golang", " go ", "go code", "in go", "بلغة go", "جو"}, "dart": {"dart", "flutter", "دارت"}, "c": {" c ", "in c", "c program", "بلغة c", "لغة سي"},
	"cpp": {"c++", "cpp", "سي بلس"}, "sql": {"sql", "sqlite", "query", "استعلام"}, "html": {"html"}, "css": {"css"}, "bash": {"bash", "shell", "zsh", "sh script", "باش"},
}

// DetectLang returns "ar" when the text is predominantly Arabic.
func DetectLang(s string) string {
	var ar, lat int
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Arabic, r):
			ar++
		case unicode.IsLetter(r) && r < 0x250:
			lat++
		}
	}
	if ar > 0 && ar*2 >= lat {
		return "ar"
	}
	if ar > 0 && lat > 0 {
		// Mixed text with code: treat as Arabic if there is a meaningful amount of Arabic prose.
		if ar >= 8 {
			return "ar"
		}
	}
	return "en"
}

func containsAny(hay string, needles []string) (string, bool) {
	for _, n := range needles {
		if containsWord(hay, n) {
			return n, true
		}
	}
	return "", false
}

// containsWord matches short ASCII needles only at word boundaries ("ts" must not match "counts").
func containsWord(hay, n string) bool {
	if n == "" {
		return false
	}
	trimmed := strings.TrimSpace(n)
	ascii := true
	for _, r := range trimmed {
		if r > 127 {
			ascii = false
			break
		}
	}
	if !ascii || len(trimmed) > 4 || trimmed != n {
		return strings.Contains(hay, n)
	}
	for i := 0; ; {
		j := strings.Index(hay[i:], n)
		if j < 0 {
			return false
		}
		k := i + j
		before := k == 0 || !isWordByte(hay[k-1])
		after := k+len(n) >= len(hay) || !isWordByte(hay[k+len(n)])
		if before && after {
			return true
		}
		i = k + 1
	}
}

func isWordByte(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// GuessLanguage infers a programming language from a fence tag, words, or code shape.
func GuessLanguage(tag, text, code string) string {
	if tag != "" {
		switch strings.ToLower(tag) {
		case "py", "python", "python3":
			return "python"
		case "js", "javascript", "node", "jsx":
			return "javascript"
		case "ts", "typescript", "tsx":
			return "typescript"
		case "go", "golang":
			return "go"
		case "c":
			return "c"
		case "cpp", "c++", "cc", "cxx":
			return "cpp"
		case "sh", "bash", "shell", "zsh":
			return "bash"
		case "sql", "sqlite":
			return "sql"
		case "dart":
			return "dart"
		case "html":
			return "html"
		case "css":
			return "css"
		}
	}
	lt := " " + strings.ToLower(text) + " "
	for _, l := range []string{"cpp", "typescript", "javascript", "python", "dart", "sql", "html", "css", "bash", "go", "c"} {
		if _, ok := containsAny(lt, langWords[l]); ok {
			return l
		}
	}
	switch {
	case code == "":
		return ""
	case strings.Contains(code, "package main") || strings.Contains(code, "func main()"):
		return "go"
	case strings.Contains(code, "#include"):
		if strings.Contains(code, "std::") || strings.Contains(code, "iostream") {
			return "cpp"
		}
		return "c"
	case strings.Contains(code, "void main()") || strings.Contains(code, "import 'package:"):
		return "dart"
	case regexp.MustCompile(`(?m)^\s*(def |import |from \S+ import |print\()`).MatchString(code):
		return "python"
	case strings.Contains(code, "console.log") || strings.Contains(code, "=>") || strings.Contains(code, "function "):
		if regexp.MustCompile(`:\s*(number|string|boolean)\b|interface \w+`).MatchString(code) {
			return "typescript"
		}
		return "javascript"
	case regexp.MustCompile(`(?i)^\s*(select|create table|insert into|update|delete from)\b`).MatchString(code):
		return "sql"
	case strings.HasPrefix(strings.TrimSpace(code), "#!/bin/bash") || strings.Contains(code, "echo "):
		return "bash"
	case strings.Contains(code, "<html") || strings.Contains(code, "<div"):
		return "html"
	}
	return ""
}

// ParseBrowserActions extracts simple, explicit browser instructions.
func ParseBrowserActions(text string) []BrowserAction {
	var acts []BrowserAction
	// Split into clauses on "then", commas, Arabic "ثم".
	clauses := regexp.MustCompile(`(?i)\bthen\b|,|؛|ثم|\band\b`).Split(text, -1)
	for _, c := range clauses {
		lc := strings.ToLower(c)
		quotes := quotedRe.FindAllStringSubmatch(c, -1)
		q := func(i int) string {
			if i < len(quotes) {
				return strings.TrimSpace(quotes[i][1])
			}
			return ""
		}
		switch {
		case hasWord(lc, "type", "fill", "enter", "اكتب", "املأ", "أدخل", "ادخل") && len(quotes) >= 2:
			acts = append(acts, BrowserAction{Action: "fill", Value: q(0), Target: map[string]any{"name": q(1)}})
		case hasWord(lc, "click", "press the", "tap", "انقر", "اضغط على") && len(quotes) >= 1:
			acts = append(acts, BrowserAction{Action: "click", Target: map[string]any{"name": q(0)}})
		case hasWord(lc, "press enter", "اضغط enter", "اضغط إدخال"):
			acts = append(acts, BrowserAction{Action: "press", Value: "Enter"})
		case hasWord(lc, "select", "choose", "اختر") && len(quotes) >= 2:
			acts = append(acts, BrowserAction{Action: "select", Value: q(0), Target: map[string]any{"name": q(1)}})
		case hasWord(lc, "check", "حدد") && len(quotes) == 1 && !strings.Contains(lc, "check syntax"):
			acts = append(acts, BrowserAction{Action: "check", Target: map[string]any{"name": q(0)}})
		}
	}
	return acts
}

func hasWord(lc string, words ...string) bool {
	_, ok := containsAny(lc, words)
	return ok
}

// A leading request to create a program remains a generation task when a later clause asks for an explanation.
// Do not apply this to pasted code, explanation-first requests, or non-programming writing requests.
var createProgramPrefix = regexp.MustCompile(`(?i)^(?:(?:please|من فضلك)\s+)?(?:(?:اكتب(?:لي)?|اعمل(?:لي|ي)?|أنشئ|انشئ|برمج)(?:\s+لي)?\s+(?:كود|برنامج|دالة|فانكشن|سكربت)|(?:write|create|build|generate)\s+(?:(?:a|an|complete|working|python|go|javascript|typescript)\s+){0,4}(?:program|function|code|script)\b)`)

// Understand classifies a request deterministically. It never calls a model.
func Understand(text string) *Understanding {
	u := &Understanding{Lang: DetectLang(text), Method: "deterministic", Query: strings.TrimSpace(text)}
	// QUREO uses its evidence-first workflow instead of generic browser autopilot.
	u.Qureo = strings.Contains(strings.ToLower(text), "qureo")
	prose := text
	if m := fenceRe.FindStringSubmatch(text); m != nil {
		u.Code = strings.TrimRight(m[2], "\n")
		u.Language = GuessLanguage(m[1], text, u.Code)
		prose = strings.TrimSpace(fenceRe.ReplaceAllString(text, " "))
		// A second fence labelled stdin/input supplies program input.
		all := fenceRe.FindAllStringSubmatch(text, -1)
		for _, f := range all[1:] {
			if t := strings.ToLower(f[1]); t == "stdin" || t == "input" || t == "text" {
				u.Stdin = f[2]
			}
		}
	}
	if u.Language == "" {
		u.Language = GuessLanguage("", prose, u.Code)
	}
	u.URLs = urlRe.FindAllString(text, -1)
	u.Normalized = NormalizeIntent(prose)
	// QUREO mode: the trigger command switches to the dedicated solve-and-verify workflow (not chat or explanation).
	if u.Code == "" && IsQureoCommand(prose) {
		u.Intent, u.Confidence, u.Qureo = IntentQureo, 0.95, true
		u.StartCurrent = len(u.URLs) == 0
		u.Objective = strings.TrimSpace(prose)
		u.Outcome = "solve the programming exercise on the page: solution entered in the editor, run on the platform, result verified"
		return u
	}
	lp := " " + StripDiacritics(strings.ToLower(prose)) + " " + u.Normalized + " "
	if traceRe.MatchString(prose) {
		u.ErrorText = prose
	}

	// Workspace engineering: a project directory plus project wording (or an absolute path) and no pasted code.
	if u.Code == "" && len(u.URLs) == 0 {
		if m := wsPathRe.FindStringSubmatch(prose); m != nil {
			path := strings.TrimRight(m[1], ".,;:)")
			if _, ok := containsAny(lp, projectWords); ok || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "~/") {
				if strings.HasPrefix(path, "~/") {
					if h, err := os.UserHomeDir(); err == nil {
						path = filepath.Join(h, path[2:])
					}
				}
				u.Intent, u.Confidence, u.Workspace = IntentCodeProject, 0.85, path
				u.Outcome = "minimal multi-file change, verified by the project's own build/tests, with diffs and a rollback point"
				return u
			}
		}
	}
	// Greeting: short message dominated by a greeting word.
	if _, ok := containsAny(lp, greetingWords); ok && len([]rune(strings.TrimSpace(prose))) < 40 && u.Code == "" && len(u.URLs) == 0 {
		u.Intent, u.Confidence = IntentGreeting, 0.95
		u.Outcome = "friendly greeting and capability summary"
		return u
	}
	// Browsing: a URL plus a browsing verb (or a bare URL).
	if len(u.URLs) > 0 && u.Code == "" {
		rest := strings.TrimSpace(urlRe.ReplaceAllString(prose, ""))
		if _, ok := containsAny(lp, browseWords); ok || len([]rune(rest)) < 25 || objectiveWords(rest) >= 3 {
			u.Intent, u.Confidence = IntentBrowse, 0.9
			u.Actions = ParseBrowserActions(urlRe.ReplaceAllString(prose, " "))
			u.Outcome = "open the page, perform requested visible interactions, and report what is on the page"
			if len(u.Actions) == 0 && objectiveWords(rest) >= 2 {
				u.Autonomous, u.Objective = true, rest
				u.Outcome = "autonomously navigate the site until the objective is achieved, with evidence"
			}
			return u
		}
	}
	// No URL but an explicit reference to the page already open in the browser (e.g. an attached session).
	if u.Code == "" && currentPageRe.MatchString(prose) {
		u.Intent, u.Confidence = IntentBrowse, 0.85
		u.Autonomous, u.StartCurrent, u.Objective = true, true, strings.TrimSpace(prose)
		u.Outcome = "continue on the current page until the objective is achieved, with evidence"
		return u
	}
	creatingProgram := u.Code == "" && createProgramPrefix.MatchString(StripDiacritics(strings.TrimSpace(prose)))
	for _, k := range keywordTable {
		if creatingProgram && k.intent == IntentCodeExplain {
			continue // explanation is secondary; the generated code still needs execution and verification
		}
		if k.intent == IntentCodeGenerate && creatingProgram {
			u.Intent, u.Confidence = IntentCodeGenerate, 0.9
			break
		}
		if _, ok := containsAny(lp, k.words); !ok {
			continue
		}
		switch k.intent {
		case IntentCodeRun, IntentCodeValidate:
			if u.Code == "" {
				continue
			}
		case IntentCodeDebug:
			if u.Code == "" && u.ErrorText == "" {
				continue
			}
		case IntentCodeExplain:
			if u.Code == "" && k.sub != "compare" && k.sub != "performance" && k.sub != "explain" {
				continue
			}
			if u.Code == "" && k.sub == "explain" {
				// "explain recursion" without code → general explanation
				u.Intent, u.SubType, u.Confidence = IntentGeneral, "explain", 0.75
				u.Outcome = "clear explanation"
				return u
			}
		}
		u.Intent, u.SubType, u.Confidence = k.intent, k.sub, 0.85
		break
	}
	if u.Intent == "" {
		switch {
		case u.Code != "" && u.ErrorText != "":
			u.Intent, u.Confidence = IntentCodeDebug, 0.7
		case u.Code != "":
			u.Intent, u.SubType, u.Confidence = IntentCodeExplain, "explain", 0.55
		default:
			u.Intent, u.Confidence = IntentGeneral, 0.45
		}
	}
	if u.Intent == IntentCodeGenerate && u.Language == "" {
		u.Language = "python"
		u.Constraints = append(u.Constraints, "language not specified; defaulting to Python")
	}
	if u.Intent == IntentResearch {
		u.Query = cleanResearchQuery(prose)
	}
	u.Outcome = map[string]string{
		IntentCodeRun: "execute the code in the sandbox and report real output", IntentCodeValidate: "report syntax validity with locations",
		IntentCodeGenerate: "working code, tested in the sandbox when possible", IntentCodeDebug: "root cause and a fix verified by re-running",
		IntentCodeExplain: "accurate explanation/analysis of the given code", IntentResearch: "sourced answer with citations",
		IntentMemory: "relevant stored solutions or knowledge", IntentGeneral: "a direct, accurate answer",
	}[u.Intent]
	return u
}

// Include qualified forms such as "on the current QUREO page". They refer to
// an already-open authenticated tab and must take the browser path, not the
// generic-answer path.
var currentPageRe = regexp.MustCompile(`(?i)\b(this|current|open|active) (page|tab|site|website)\b|\bon the (current|open|active)(?:\s+[a-z0-9_-]+){0,3}\s+(page|tab|site|website)\b|on the page|في الصفحة دي|الصفحة الحالية|الصفحة المفتوحة|في الصفحة اللي|التاب ده|التبويب الحالي`)

var objStop = map[string]bool{"open": true, "go": true, "to": true, "the": true, "and": true, "then": true, "visit": true, "navigate": true, "please": true, "page": true, "website": true, "site": true, "a": true, "on": true, "at": true,
	"افتح": true, "روح": true, "على": true, "في": true, "ثم": true, "الموقع": true, "الصفحة": true}

// objectiveWords counts meaningful words beyond navigation verbs (does the request describe a goal?).
func objectiveWords(s string) int {
	n := 0
	for _, w := range strings.Fields(strings.ToLower(s)) {
		w = strings.Trim(w, ".,;:!?\"'()")
		if len([]rune(w)) > 2 && !objStop[w] {
			n++
		}
	}
	return n
}

var wsPathRe = regexp.MustCompile(`(?:^|\s)((?:/|~/|\./|\.\./)[^\s"'،,]+|[A-Za-z0-9_-]+(?:/[A-Za-z0-9_.-]+)+/?)`)
var projectWords = []string{"project", "repo", "repository", "workspace", "codebase", "folder", "directory", "module", "package", "مشروع", "المشروع", "الريبو", "الفولدر", "المجلد", "البروجكت"}

var researchPrefix = regexp.MustCompile(`(?i)^(please\s+)?(search( the web)?( for)?|research|look up|find information (about|on)|ابحث( عن| في)?|بحث عن|معلومات عن)\s*`)

func cleanResearchQuery(s string) string {
	q := strings.TrimSpace(researchPrefix.ReplaceAllString(strings.TrimSpace(s), ""))
	if q == "" {
		return strings.TrimSpace(s)
	}
	return q
}

// LLM is the subset of the provider router the planner needs.
type LLM interface {
	Chat(ctx context.Context, req providers.Request) (*providers.Response, error)
	AnyAvailable() bool
}

// Refine asks an LLM to classify ambiguous requests. Output is validated against the closed intent set;
// any invalid output leaves the deterministic understanding unchanged.
func Refine(ctx context.Context, llm LLM, u *Understanding) *Understanding {
	if llm == nil || !llm.AnyAvailable() || u.Confidence >= 0.6 {
		return u
	}
	prompt := `Classify the user's request for a programming/research/browser agent.
Return ONLY JSON: {"intent": one of [` + strings.Join(AllIntents, ",") + `], "language": programming language or "", "query": concise restatement in the user's language}.
Request:
` + u.Query
	resp, err := llm.Chat(ctx, providers.Request{Messages: []providers.Message{{Role: "user", Content: prompt}}, JSON: true, Temperature: 0, MaxTokens: 200, TaskType: providers.TaskClassify})
	if err != nil {
		return u
	}
	raw, ok := providers.ExtractJSON(resp.Text)
	if !ok {
		return u
	}
	var out struct {
		Intent   string `json:"intent"`
		Language string `json:"language"`
		Query    string `json:"query"`
	}
	if json.Unmarshal([]byte(raw), &out) != nil {
		return u
	}
	valid := false
	for _, i := range AllIntents {
		if out.Intent == i {
			valid = true
		}
	}
	// Intents that require inputs we do not have are rejected.
	if !valid || ((out.Intent == IntentCodeRun || out.Intent == IntentCodeValidate) && u.Code == "") || (out.Intent == IntentBrowse && len(u.URLs) == 0) {
		return u
	}
	c := *u
	c.Intent, c.Method, c.Confidence = out.Intent, "llm", 0.7
	if c.Language == "" && out.Language != "" {
		c.Language = GuessLanguage(out.Language, "", "")
	}
	if out.Intent == IntentResearch && out.Query != "" {
		c.Query = out.Query
	}
	return &c
}
