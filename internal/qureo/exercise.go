package qureo

// Exercise understanding and platform-result classification for QUREO mode. Everything here works on what the
// page visibly shows (the browser service's observation); nothing reads hidden page state, cookies or storage.

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/apex-agent/apex/internal/planner"
)

// Control is a visible control that can execute or check the solution.
type Control struct {
	Role   string `json:"role,omitempty"`
	Name   string `json:"name,omitempty"`
	Text   string `json:"text,omitempty"` // visible-text target (OCR fallback)
	Kind   string `json:"kind"`           // run | check | submit
	Source string `json:"source"`         // dom | ocr
}

// Example is one visible input/output pair, or a call with its expected value.
type Example struct {
	Input  string `json:"input,omitempty"`
	Output string `json:"output"`
	Call   string `json:"call,omitempty"`
}

// Choice is one visible option of a multiple-choice question.
type Choice struct {
	Role string `json:"role"` // radio | checkbox | option
	Name string `json:"name"`
	Ref  string `json:"ref,omitempty"`
}

// PageExercise is what the Reading stage extracted from the page.
type PageExercise struct {
	IsExercise      bool           `json:"is_exercise"`
	Reason          string         `json:"reason"`
	URL             string         `json:"url"`
	Title           string         `json:"title"`
	Statement       string         `json:"statement"`
	Examples        []Example      `json:"examples"`
	Constraints     []string       `json:"constraints,omitempty"`
	Language        string         `json:"language"`
	LanguageSource  string         `json:"language_source"`
	ExerciseType    string         `json:"exercise_type"`
	Editor          map[string]any `json:"editor,omitempty"`
	StarterCode     string         `json:"starter_code,omitempty"`
	RunControl      *Control       `json:"run_control,omitempty"`
	Candidates      []Control      `json:"candidates,omitempty"`
	Choices         []Choice       `json:"choices,omitempty"`
	Fingerprint     string         `json:"fingerprint"`
	PageFingerprint string         `json:"page_fingerprint"`
}

var (
	runRe    = regexp.MustCompile(`(?i)^\W*(run|run code|run program|run it|execute|try it|try)\b|実行|動かす|تشغيل|شغّل|شغل|نفّذ|نفذ|^[\s]*[▶►▷⏵]`)
	checkRe  = regexp.MustCompile(`(?i)\b(check|test|verify|judge|evaluate|grade)\b|判定|採点|答え合わせ|チェック|تحقق|اختبر|صحّح|صحح`)
	submitRe = regexp.MustCompile(`(?i)\bsubmit\b|提出|送信|إرسال|ارسال|سلّم|سلم الحل`)
	// Controls that reveal answers or hints are never candidates: QUREO mode solves from the statement.
	revealRe      = regexp.MustCompile(`(?i)\b(show|view|see|reveal)\b.{0,12}\b(answer|solution)\b|\bhint\b|ヒント|解答|模範|答えを見る|تلميح|اعرض الحل|إظهار الحل|عرض الإجابة|\breset\b|\bclear\b|リセット|إعادة تعيين|مسح|مثال|\bre-?run\b|\breplay\b|نسخ`)
	exerciseWords = regexp.MustCompile(`(?i)\b(exercise|problem|task|challenge|write (a|the) (program|function|code)|implement|complete the (code|function)|expected output|sample (input|output))\b|問題|課題|演習|プログラムを(書|作)|تمرين|مسألة|اكتب (برنامج|دالة|كود)`)
	// quizWords marks a multiple-choice question when there is no code editor to anchor the exercise.
	quizWords   = regexp.MustCompile(`(?i)\?|\b(which|what|choose|select|pick|identify|why|how many)\b|اختر|أي|اي من|ما هو|ما هي|لماذا|كم عدد`)
	inputLabel  = regexp.MustCompile(`(?i)^\s*(?:sample |example )?(?:input|stdin)(?: example)?\s*\d*\s*[:：]?\s*(.*)$|^\s*入力(?:例)?\s*\d*\s*[:：]?\s*(.*)$|^\s*(?:المدخلات|الإدخال|المدخل|مدخل)\s*[:：]?\s*(.*)$`)
	outputLabel = regexp.MustCompile(`(?i)^\s*(?:sample |example |expected )?(?:output|stdout|result)(?: example)?\s*\d*\s*[:：]?\s*(.*)$|^\s*出力(?:例)?\s*\d*\s*[:：]?\s*(.*)$|^\s*(?:مثال|example)\s*[:：]\s*(?:النتيجة|النتيجه|الناتج|المخرجات|الإخراج)\s*[:：]?\s*(.*)$|^\s*(?:المخرجات|الإخراج|الناتج|النتيجة|النتيجه|المخرج|مخرج)\s*[:：]?\s*(.*)$`)
	// instructionRe marks a statement that asks for the work directly.
	instructionRe = regexp.MustCompile(`(?i)\b(print|write|create|make|output|display|اطبع|طباعة|اكتب|أنشئ|انشئ|اجعل|احسب)`)
	// exerciseStartRe is the heading the exercise widget renders before its numbered task.
	exerciseStartRe = regexp.MustCompile(`(?i)^\s*(?:جرّب كتابة الكود|جر.?ب كتابة الكود|اكتب الكود|try (?:writing )?(?:the )?code|write the code|コードを書いてみよう)\s*[!！:：.]*\s*$`)
	// printStepRe finds an instruction step that asks to print a quoted text.
	printStepRe    = regexp.MustCompile(`(?i)(?:اطبع|طباعة|print|output|display)[^\n]{0,40}["“”']`)
	numberedStepRe = regexp.MustCompile(`^\s*[\(\[]?\d+[\)\].,、]`)
	// languageLabel ends an example block: the code area starts at the language name.
	languageLabel = regexp.MustCompile(`(?i)^\s*(python|javascript|typescript|java|c\+\+|golang|go|dart|ruby|sql|bash)\s*$|^\s*(بايثون|جافا ?سكريبت)\s*$`)
	sectionStop   = regexp.MustCompile(`(?i)^\s*(example|sample|constraints?|notes?|hint|explanation|input|output|制約|ヒント|入力|出力|例|مثال|القيود|ملاحظة)\b`)
	callExample   = regexp.MustCompile(`([A-Za-z_]\w*\([^()\n]*(?:\([^()\n]*\)[^()\n]*)*\))\s*(?:→|->|=>|==|returns|should return|يرجع|يعيد|を返す)\s*(.+)$`)
	constraintRe  = regexp.MustCompile(`(?i)≤|<=|≥|>=|\bconstraints?\b|制約|القيود|at most|at least`)
	langMentions  = []struct {
		lang string
		re   *regexp.Regexp
	}{
		{"python", regexp.MustCompile(`(?i)\bpython\b|パイソン|بايثون`)},
		{"javascript", regexp.MustCompile(`(?i)\bjavascript\b|\bnode\.?js\b|جافا ?سكريبت|جافاسكربت`)},
		{"typescript", regexp.MustCompile(`(?i)\btypescript\b`)},
		{"cpp", regexp.MustCompile(`(?i)c\+\+`)},
		{"go", regexp.MustCompile(`(?i)\bgolang\b|\bgo language\b`)},
		{"dart", regexp.MustCompile(`(?i)\bdart\b`)},
		{"java", regexp.MustCompile(`(?i)\bjava\b`)},
		{"ruby", regexp.MustCompile(`(?i)\bruby\b`)},
		{"sql", regexp.MustCompile(`(?i)\bsql\b`)},
	}
)

// ClassifyControl returns run/check/submit for an execution control, or "" for anything else.
func ClassifyControl(name string) string {
	n := strings.TrimSpace(name)
	if n == "" || len([]rune(n)) > 60 || revealRe.MatchString(n) {
		return ""
	}
	switch {
	case runRe.MatchString(n):
		return "run"
	case checkRe.MatchString(n):
		return "check"
	case submitRe.MatchString(n) || n == "إجابة" || n == "اجابة":
		return "submit"
	}
	return ""
}

var kindRank = map[string]int{"run": 0, "check": 1, "submit": 2}

// ParseExercise extracts the exercise from an observed page. page is the browser service's PageState;
// editorText is the read-back of the chosen editor (the starter code), hint is a language named by the user.
func ParseExercise(page map[string]any, editor map[string]any, editorText, hint string) PageExercise {
	ex := PageExercise{URL: str(page["url"]), Title: str(page["title"]), Editor: editor, StarterCode: strings.TrimRight(editorText, "\n ")}
	text := str(page["text"])
	starter := map[string]bool{}
	for _, l := range strings.Split(ex.StarterCode, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			starter[t] = true
		}
	}
	var lines []string
	inEditor := false
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if exerciseStartRe.MatchString(t) {
			inEditor = false
		}
		if languageLabel.MatchString(t) {
			inEditor = true
		}
		if t == "" || (inEditor && starter[t]) {
			continue
		}
		lines = append(lines, t)
	}
	// Visible multiple-choice options (radios/checkboxes/listbox options), in page order.
	if ctrls, ok := page["controls"].([]any); ok {
		for _, c := range ctrls {
			m, _ := c.(map[string]any)
			role, name := str(m["role"]), str(m["name"])
			if m["disabled"] == true || name == "" || len([]rune(name)) > 200 {
				continue
			}
			if role == "radio" || role == "checkbox" || role == "option" || role == "menuitemradio" {
				ex.Choices = append(ex.Choices, Choice{Role: role, Name: strings.TrimSpace(name), Ref: str(m["ref"])})
			}
		}
		if len(ex.Choices) > 12 {
			ex.Choices = ex.Choices[:12]
		}
	}
	// Controls: execution candidates, best first.
	if ctrls, ok := page["controls"].([]any); ok {
		for _, c := range ctrls {
			m, _ := c.(map[string]any)
			role, name := str(m["role"]), str(m["name"])
			if m["disabled"] == true || (role != "button" && role != "link" && role != "menuitem") {
				continue
			}
			if k := ClassifyControl(name); k != "" {
				ex.Candidates = append(ex.Candidates, Control{Role: role, Name: name, Kind: k, Source: "dom"})
			}
		}
	}
	sort.SliceStable(ex.Candidates, func(i, j int) bool {
		a, b := ex.Candidates[i], ex.Candidates[j]
		if kindRank[a.Kind] != kindRank[b.Kind] {
			return kindRank[a.Kind] < kindRank[b.Kind]
		}
		return a.Role == "button" && b.Role != "button"
	})
	if len(ex.Candidates) > 0 {
		c := ex.Candidates[0]
		ex.RunControl = &c
	}
	// Control labels are not part of the statement.
	labels := map[string]bool{}
	if ctrls, ok := page["controls"].([]any); ok {
		for _, c := range ctrls {
			m, _ := c.(map[string]any)
			labels[strings.TrimSpace(str(m["name"]))] = true
		}
	}
	var stmt []string
	for _, l := range lines {
		if !labels[l] {
			stmt = append(stmt, l)
		}
	}
	// The lesson narration comes before the exercise widget: the task itself starts at the widget's own heading.
	for i, l := range stmt {
		if exerciseStartRe.MatchString(l) {
			stmt = stmt[i:]
			break
		}
	}
	ex.Statement = truncate(strings.Join(stmt, "\n"), 6000)
	ex.Examples = parseExamples(stmt)
	for _, l := range stmt {
		if constraintRe.MatchString(l) && len(ex.Constraints) < 6 && len(l) < 300 {
			ex.Constraints = append(ex.Constraints, l)
		}
	}
	ex.Language, ex.LanguageSource = detectLanguage(ex, page, hint)
	hasEditor := len(editor) > 0
	hasChoices := len(ex.Choices) >= 2
	switch {
	case hasEditor:
		ex.IsExercise = true
		ex.ExerciseType = detectExerciseType(ex)
		ex.Reason = "visible code editor"
		if ex.RunControl != nil {
			ex.Reason += " and " + ex.RunControl.Kind + " control " + strconv.Quote(ex.RunControl.Name)
		}
	case hasChoices && (exerciseWords.MatchString(text) || quizWords.MatchString(ex.Statement) || NumberedQuestionQuestion(ex.Statement)):
		ex.IsExercise = true
		ex.ExerciseType = "multiple_choice"
		ex.Reason = "visible multiple-choice options (" + strconv.Itoa(len(ex.Choices)) + ") and an exercise statement"
	case ex.RunControl != nil || exerciseWords.MatchString(text):
		ex.Reason = "no code editor and no selectable options (radio/checkbox) are visible, so this page cannot be answered from evidence"
	default:
		ex.Reason = "no code editor, selectable options or exercise statement is visible on this page (a chapter or course page is not an exercise)"
	}
	ph := sha256.Sum256([]byte(ex.URL + "\n" + ex.Statement))
	ex.PageFingerprint = hex.EncodeToString(ph[:])
	if ex.IsExercise {
		ex.Fingerprint = ExerciseFingerprint(ex.ExerciseType, ex.Statement)
	} else {
		ex.Fingerprint = ex.PageFingerprint
	}
	return ex
}

// exerciseTypeRe recognises the exercise shapes the deterministic solver supports, in priority order.
var (
	defRe   = regexp.MustCompile(`(?i)\bdef\s+([A-Za-z_]\w*)\s*\(([^)]*)\)|function\s+([A-Za-z_]\w*)\s*\(([^)]*)\)|\bدالة\b`)
	loopRe  = regexp.MustCompile(`(?i)\bfor\b|\bwhile\b|\brange\(|\bloop\b|حلقة|تكرار|كرر|من\s*-?\d+\s*(?:إلى|الى|حتى)\s*-?\d+|from\s*-?\d+\s*(?:to|until)\s*-?\d+`)
	condRe  = regexp.MustCompile(`(?i)\bif\b|\belse\b|\bcondition\b|حالة|شرط`)
	listRe  = regexp.MustCompile(`(?i)\blists?\b|\barrays?\b|قائمة|مصفوفة|\[[\s\d.,-]+\]`)
	printRe = regexp.MustCompile(`(?i)\bprint\s*\(|\bprint\b|اطبع|طباعة|يطبع`)
)

// detectExerciseType names the exercise shape from the visible statement.
func detectExerciseType(ex PageExercise) string {
	s := ex.Statement
	switch {
	case defRe.MatchString(s):
		return "function"
	case loopRe.MatchString(s):
		return "loop"
	case condRe.MatchString(s):
		return "condition"
	case listRe.MatchString(s):
		return "list"
	case printRe.MatchString(s):
		return "print"
	}
	return "code"
}

func parseExamples(lines []string) []Example {
	var out []Example
	collect := func(i int, first string) (string, int) {
		var buf []string
		if first != "" {
			buf = append(buf, first)
		}
		j := i + 1
		for ; j < len(lines) && len(buf) < 20; j++ {
			if inputLabel.MatchString(lines[j]) || outputLabel.MatchString(lines[j]) || sectionStop.MatchString(lines[j]) || languageLabel.MatchString(lines[j]) {
				break
			}
			if first != "" {
				break // an inline value ("Output: 7") ends at its own line
			}
			buf = append(buf, lines[j])
		}
		return strings.Join(buf, "\n"), j
	}
	pending, hasPending := "", false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if callExample.MatchString(l) && !inputLabel.MatchString(l) {
			m := callExample.FindStringSubmatch(l)
			out = append(out, Example{Call: strings.TrimSpace(m[1]), Output: strings.TrimSpace(strings.TrimRight(m[2], ".。"))})
			continue
		}
		if m := inputLabel.FindStringSubmatch(l); m != nil {
			v, next := collect(i, firstGroup(m))
			pending, hasPending = v, true
			i = next - 1
			continue
		}
		if m := outputLabel.FindStringSubmatch(l); m != nil {
			v, next := collect(i, firstGroup(m))
			if strings.TrimSpace(v) != "" {
				out = append(out, Example{Input: pending, Output: v})
			}
			pending, hasPending = "", false
			i = next - 1
			continue
		}
	}
	_ = hasPending
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func firstGroup(m []string) string {
	for _, g := range m[1:] {
		if strings.TrimSpace(g) != "" {
			return strings.TrimSpace(g)
		}
	}
	return ""
}

func detectLanguage(ex PageExercise, page map[string]any, hint string) (string, string) {
	head := ex.Title + "\n" + str(ex.Editor["name"])
	if hs, ok := page["headings"].([]any); ok {
		for _, h := range hs {
			head += "\n" + str(h)
		}
	}
	for _, lm := range langMentions {
		if lm.re.MatchString(head) {
			return lm.lang, "title/heading"
		}
	}
	if ex.StarterCode != "" {
		if g := planner.GuessLanguage("", "", ex.StarterCode); g != "" {
			return g, "starter code"
		}
	}
	best, bestN := "", 0
	for _, lm := range langMentions {
		if n := len(lm.re.FindAllString(ex.Statement, -1)); n > bestN {
			best, bestN = lm.lang, n
		}
	}
	if best != "" {
		return best, "statement"
	}
	if hint != "" {
		return hint, "request"
	}
	return "python", "default (no language visible)"
}

// ---------------- Platform result ----------------

// Snapshot is the visible page state before or after a run.
type Snapshot struct {
	URL     string   `json:"url"`
	Lines   []string `json:"-"`
	Success []string `json:"success"`
	Errors  []string `json:"errors"`
	Loading []string `json:"loading"`
}

// SnapshotOf converts a browser observation into a Snapshot.
func SnapshotOf(page map[string]any) Snapshot {
	s := Snapshot{URL: str(page["url"]), Success: strs(page["success"]), Errors: strs(page["errors"]), Loading: strs(page["loading"])}
	for _, l := range strings.Split(str(page["text"]), "\n") {
		if t := strings.TrimSpace(l); t != "" {
			s.Lines = append(s.Lines, t)
		}
	}
	return s
}

// RunEvidence is what changed on the page because of the run.
type RunEvidence struct {
	NewLines   []string `json:"new_lines"`
	NewSuccess []string `json:"new_success"`
	NewErrors  []string `json:"new_errors"`
	Navigated  bool     `json:"navigated"`
}

// Empty reports whether the run produced no visible change.
func (e RunEvidence) Empty() bool {
	return len(e.NewLines) == 0 && len(e.NewSuccess) == 0 && len(e.NewErrors) == 0 && !e.Navigated
}

// Key identifies the evidence (used to wait until the result is stable).
func (e RunEvidence) Key() string {
	return strings.Join(e.NewLines, "\x00") + "|" + strings.Join(e.NewSuccess, "\x00") + "|" + strings.Join(e.NewErrors, "\x00")
}

// Diff returns only what is new after the run. Pre-existing banners (e.g. "Correct!" from an earlier attempt)
// are not evidence for this run. Lines of the submitted code itself are ignored.
func Diff(before, after Snapshot, code string) RunEvidence {
	seen := func(xs []string) map[string]int {
		m := map[string]int{}
		for _, x := range xs {
			m[strings.TrimSpace(x)]++
		}
		return m
	}
	codeLines := map[string]bool{}
	for _, l := range strings.Split(code, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			codeLines[t] = true
		}
	}
	newOf := func(b, a []string, skipCode bool) []string {
		m := seen(b)
		var out []string
		for _, x := range a {
			t := strings.TrimSpace(x)
			if t == "" || (skipCode && codeLines[t]) {
				continue
			}
			if m[t] > 0 {
				m[t]--
				continue
			}
			out = append(out, t)
		}
		return out
	}
	ev := RunEvidence{NewLines: newOf(before.Lines, after.Lines, true), NewSuccess: newOf(before.Success, after.Success, false), NewErrors: newOf(before.Errors, after.Errors, false),
		Navigated: before.URL != "" && after.URL != "" && before.URL != after.URL}
	if len(ev.NewLines) > 60 {
		ev.NewLines = ev.NewLines[:60]
	}
	return ev
}

var (
	// successRe is accepted from the page's own success/status indicators; strongSuccess also from plain new
	// text lines (short, not questions), so an instruction such as "check that the output is correct" is not a verdict.
	successRe     = regexp.MustCompile(`(?i)\b(correct|accepted|all (the )?tests? passed|tests? passed|passed all|success(ful)?|well done|great job|congratulations|cleared|stage clear|solved|perfect)\b|正解|クリア|成功|合格|よくできました|صحيح|ممتاز|أحسنت|نجح|نجحت|✅|✔|🎉`)
	strongSuccess = regexp.MustCompile(`(?i)\b(all (the )?tests? passed|passed all tests|accepted|congratulations|well done|great job|stage clear)\b|^\W*correct\W*$|\bcorrect!|that'?s correct|正解|クリア|合格|よくできました|إجابة صحيحة|أحسنت|✅|🎉|^[\s\p{P}\p{S}]*صحيح[\s\p{P}\p{S}]*$`)
	failureRe     = regexp.MustCompile(`(?i)\b(wrong|incorrect|not correct|failed|failure|fail|error|exception|traceback|syntaxerror|timed? ?out|time limit|expected\b.{0,80}\b(got|but|actual|received))\b|不正解|エラー|失敗|間違|خطأ|خاطئ|خاطئة|فشل|غلط|❌|✗|✘`)
	zeroFail      = regexp.MustCompile(`(?i)\b0\s+(failed|failures?|errors?)\b|\bno (errors?|failures?)\b|エラーなし|لا توجد أخطاء`)
	notOK         = regexp.MustCompile(`(?i)\bnot (correct|accepted|passed)\b|\bincorrect\b`)
	fraction      = regexp.MustCompile(`(?i)(\d+)\s*/\s*(\d+)\s*(?:tests?|cases?)?\s*(?:passed|correct|ok)|(?:passed|correct)\s*:?\s*(\d+)\s*/\s*(\d+)`)
)

// Verdict is the platform's result for one run.
type Verdict struct {
	Verdict  string   `json:"verdict"` // success | failure | unknown | none
	Matched  []string `json:"matched"`
	Feedback string   `json:"feedback"`
}

// Classify reads only the new evidence. Failure markers win over success markers ("3 passed, 1 failed" is a
// failure); a partial score ("2/3 passed") is a failure; no visible change is "none", never success.
func Classify(ev RunEvidence) Verdict {
	var all []string
	all = append(all, ev.NewErrors...)
	all = append(all, ev.NewSuccess...)
	all = append(all, ev.NewLines...)
	v := Verdict{Verdict: "none"}
	if ev.Empty() {
		return v
	}
	fb := append(append([]string{}, ev.NewErrors...), ev.NewLines...)
	v.Feedback = truncate(strings.Join(dedupe(fb), "\n"), 3000)
	// Review explanations discuss every option, including incorrect distractors.
	// Only the standalone result immediately following the numbered explanation
	// heading is scoped to this attempt; explicit error indicators still win.
	if len(ev.NewErrors) == 0 {
		for i, line := range ev.NewLines {
			if regexp.MustCompile(`^السؤال\s*[0-9٠-٩]+\s*شرح$`).MatchString(strings.TrimSpace(line)) && i+1 < len(ev.NewLines) {
				result := strings.TrimSpace(ev.NewLines[i+1])
				if result == "صحيح" || result == "صحيح！" {
					v.Verdict, v.Matched = "success", []string{result}
					return v
				}
				if result == "غير صحيح" || result == "خطأ" || result == "غير صحيح！" {
					v.Verdict, v.Matched = "failure", []string{result}
					return v
				}
			}
		}
	}
	var fails, succ []string
	for _, l := range all {
		clean := zeroFail.ReplaceAllString(l, "")
		if m := fraction.FindStringSubmatch(clean); m != nil {
			a, b := atoi(m[1]+m[3]), atoi(m[2]+m[4])
			if b > 0 && a < b {
				fails = append(fails, l)
				continue
			}
			if b > 0 && a == b {
				succ = append(succ, l)
				continue
			}
		}
		switch {
		case failureRe.MatchString(clean) || notOK.MatchString(clean):
			fails = append(fails, l)
		case contains(ev.NewSuccess, l) && successRe.MatchString(clean):
			succ = append(succ, l)
		case len(l) <= 160 && !strings.HasSuffix(strings.TrimSpace(l), "?") && strongSuccess.MatchString(clean):
			succ = append(succ, l)
		}
	}
	for _, e := range ev.NewErrors {
		if !contains(fails, e) {
			fails = append(fails, e) // anything the page itself marks as an error/alert counts against success
		}
	}
	switch {
	case len(fails) > 0:
		v.Verdict, v.Matched = "failure", dedupe(fails)
	case len(succ) > 0:
		v.Verdict, v.Matched = "success", dedupe(succ)
	default:
		v.Verdict = "unknown"
	}
	return v
}

// StatusFor maps a verdict to the reported status.
func StatusFor(verdict string) string {
	switch verdict {
	case "success":
		return "SOLVED"
	case "failure":
		return "FAILED"
	case "unknown":
		return "ATTEMPTED"
	}
	return "UNVERIFIED"
}

// ExpectedPrintedTexts returns the texts the statement itself asks to print: for a print exercise the visible result
// is that text, so a platform that only echoes stdout can still be checked against the page's own words.
func ExpectedPrintedTexts(ex PageExercise) []string {
	var out []string
	for _, line := range strings.Split(ex.Statement, "\n") {
		if !printStepRe.MatchString(line) {
			continue
		}
		if m := quotedRe.FindStringSubmatch(line); m != nil {
			if t := strings.TrimSpace(m[1]); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

// ExpectedOutputs lists every output the exercise itself shows: the outputs of its input-free examples (including what
// its own example panel revealed) and the texts its statement asks the program to print.
func ExpectedOutputs(ex PageExercise) []string {
	var out []string
	for _, e := range ex.Examples {
		if strings.TrimSpace(e.Input) == "" {
			if o := strings.TrimSpace(e.Output); o != "" {
				out = append(out, o)
			}
		}
	}
	out = append(out, ExpectedPrintedTexts(ex)...)
	return dedupe(out)
}

// MatchExpectedOutput compares the platform's echoed program output with the exercise's visible expected output.
// It is only used for exercises the platform reports by echoing stdout (no pass/fail verdict), and only against
// outputs shown on the page next to the exercise: no hidden test or answer key is involved.
func MatchExpectedOutput(ex PageExercise, ev RunEvidence) (string, bool) {
	var expected []string
	for _, e := range ex.Examples {
		if strings.TrimSpace(e.Input) == "" && strings.TrimSpace(e.Output) != "" {
			expected = append(expected, e.Output)
		}
	}
	printed := ExpectedPrintedTexts(ex)
	if len(expected) == 0 && len(printed) == 0 {
		return "", false
	}
	norm := func(s string) string {
		var lines []string
		for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
			lines = append(lines, strings.TrimRight(strings.TrimSpace(l), " "))
		}
		return strings.Join(lines, "\n")
	}
	got := norm(strings.Join(ev.NewLines, "\n"))
	if got == "" {
		return "", false
	}
	// A text the statement asks to print must appear as a whole echoed line: a partial match would accept an
	// output that only starts with it.
	for _, want := range printed {
		w := norm(want)
		if w == "" {
			continue
		}
		for _, line := range strings.Split(got, "\n") {
			if strings.TrimSpace(line) == w {
				return want, true
			}
		}
	}
	for _, want := range expected {
		w := norm(want)
		if w == "" {
			continue
		}
		if got == w || strings.Contains("\n"+got+"\n", "\n"+w+"\n") {
			return w, true
		}
	}
	return "", false
}

// consoleMarker splits a section's text from the platform's result area.
var consoleMarker = regexp.MustCompile(`(?i)(وحدة النتائج|console|output|出力|النتائج)`)

// ExamplesFromText parses the example blocks of an arbitrary visible text, so a panel the agent just opened can be
// read with the same rules as the exercise statement itself.
func ExamplesFromText(text string) []Example {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(l); t != "" {
			lines = append(lines, t)
		}
	}
	return parseExamples(lines)
}

// ConsoleShowsExpected reports whether the platform's visible result area already shows one of the expected outputs:
// the exercise was completed before this session started, so it is not solved again.
func ConsoleShowsExpected(text string, expected []string) string {
	if len(expected) == 0 {
		return ""
	}
	loc := consoleMarker.FindStringIndex(text)
	if loc == nil {
		return ""
	}
	area := text[loc[1]:]
	lines := map[string]bool{}
	for _, l := range strings.Split(area, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			lines[t] = true
		}
	}
	for _, want := range expected {
		if lines[strings.TrimSpace(want)] {
			return want
		}
	}
	return ""
}

// StatementReady reports whether the exercise's own task text has rendered, rather than only the lesson narration
// that precedes the widget.
func StatementReady(ex PageExercise) bool {
	if len(ex.Examples) > 0 {
		return true
	}
	for _, l := range strings.Split(ex.Statement, "\n") {
		if exerciseStartRe.MatchString(l) || numberedStepRe.MatchString(l) {
			return true
		}
	}
	// A short, imperative statement ("Print the result of 3 + 4 * 2.") is the task itself; the narration that
	// precedes a widget is long prose, so length separates them without guessing at page structure.
	s := strings.TrimSpace(ex.Statement)
	return len([]rune(s)) > 0 && len([]rune(s)) <= 400 && instructionRe.MatchString(s)
}

// CodeHash ties evidence to the exact code that was entered and run.
func CodeHash(code string) string {
	h := sha256.Sum256([]byte(strings.TrimRight(strings.ReplaceAll(code, "\r\n", "\n"), "\n ")))
	return hex.EncodeToString(h[:8])
}

// ---------------- helpers ----------------

func str(v any) string {
	s, _ := v.(string)
	return s
}

func strs(v any) []string {
	a, _ := v.([]any)
	var out []string
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func dedupe(xs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
