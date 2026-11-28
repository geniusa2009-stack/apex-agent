package qureo

// The QUREO doctrine: the original Codex bot's instruction system, reconciled with APEX, kept in one place so the
// agent's rules are readable, testable, and reported with provenance. Nothing here is a suggestion to the tools: the
// session runtime and the tools enforce these rules, and the rules that cannot be enforced (honesty about evidence,
// no hidden answers) are stated where the agent composes its answer.

import (
	"regexp"
	"sort"
	"strings"
)

// Rule is one instruction the agent follows, with where it came from.
type Rule struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Origin string `json:"origin"`
}

// Doctrine returns the complete rule set, ordered by codex rule number then APEX addition.
func Doctrine() []Rule {
	rules := []Rule{
		{ID: "evidence-first", Origin: "codex:START_HERE_CLAUDE development constraints",
			Text: "Only report an exercise as done when the platform's own visible response supports it; otherwise record it as attempted."},
		{ID: "no-hidden-answers", Origin: "codex:AGENT_HANDOFF hard safety rules",
			Text: "Use only visibly rendered content and normal enabled controls; never read hidden answer fields, cookies, storage or private platform APIs."},
		{ID: "no-bypass", Origin: "codex:NEXT_AGENT_PROMPT invariants",
			Text: "Never bypass sign-in, locked lessons or anti-bot rules; a locked exercise is skipped and reported, not forced."},
		{
			ID: "assessment-authorized", Origin: "Learner directive, 2026-11-26",
			Text: "Graded assessments may be worked when the learner has explicitly authorised it: read each question, answer from the course material, submit through the platform's own control, and record the result as an AI-completed assessment. A graded result is never recorded as human mastery."},
		{ID: "source-grounded", Origin: "codex:autorun-local-model prompt",
			Text: "Solve from the exercise's own visible statement and example; the model may not invent syntax, values or lines the statement does not show."},
		{ID: "reference-not-sample-output", Origin: "supervised live correction; reference and stochastic property regression suite",
			Text: "When explicitly asked to enter the shown program, preserve that visible source and required starter imports; never substitute a literal example result. Validate AST and behavior before entering it."},
		{ID: "stochastic-output-properties", Origin: "Python random documentation; independently tested random/randomint/uniform variants",
			Text: "A random sample is illustrative, not an exact expected answer. For supported explicitly shown random calls, verify source requirements, output count, numeric bounds and integer constraints across bounded sandbox runs; still require platform evidence for completion."},
		{ID: "preserve-lines", Origin: "codex:autorun-code-plan",
			Text: "When the statement says not to change a line, keep that line exactly as shown."},
		{ID: "readonly-example", Origin: "codex:autorun-policy read-only view",
			Text: "A read-only editor that asks only to run the shown program is executed as-is, never rewritten."},
		{ID: "expected-error", Origin: "codex:autorun-policy expected-error demonstration",
			Text: "An exercise that asks to find the error in a program is complete when the platform shows that error after running the unchanged program."},
		{ID: "fill-in-blank", Origin: "codex:autorun-exercises visible blanks",
			Text: "Fill-in-the-blank inputs are filled only when the visible source example uniquely determines the value."},
		{ID: "survey-skip", Origin: "codex:autorun-support-branch",
			Text: "Self-confidence surveys and non-graded questions are not answered; the session moves on to the next exercise."},
		{ID: "bounded-retries", Origin: "codex:NEXT_AGENT_PROMPT engineering rules",
			Text: "Retries are bounded and a failed candidate is never submitted twice; repeated identical failure ends the exercise, not the session."},
		{ID: "automated-not-mastery", Origin: "codex:START_HERE_CLAUDE",
			Text: "Automated completion is recorded separately from human mastery and never counts as mastery."},
		{ID: "verify-before-cache", Origin: "codex:START_HERE_CLAUDE",
			Text: "A solution is remembered only after the platform's feedback verified it."},
		{ID: "output-match-is-not-a-verdict", Origin: "apex:qureo.verify",
			Text: "When the platform shows no pass or fail, matching its printed output to the exercise's own visible expected result is reported as that basis, never as a platform verdict."},
		{ID: "single-controller", Origin: "apex:architecture",
			Text: "APEX is the only browser controller; no second browser client and no QUREO autorun runs while APEX holds the session."},
		{ID: "continuous-until-blocked", Origin: "apex:session runtime",
			Text: "A session keeps solving exercise after exercise and lesson after lesson until it is stopped, nothing unfinished is reachable, or a real blocker is recorded with its exact reason."},
	}
	sort.SliceStable(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
	return rules
}

// DoctrineText renders the rules for a prompt or a report.
func DoctrineText(lang string) string {
	heading := "QUREO doctrine (the rules this agent follows):"
	prefix := "- "
	if strings.HasPrefix(strings.ToLower(lang), "ar") {
		heading = "عقيدة QUREO (القواعد التي يتبعها الوكيل):"
	}
	var sb strings.Builder
	sb.WriteString(heading)
	sb.WriteString("\n")
	for _, r := range Doctrine() {
		sb.WriteString(prefix)
		sb.WriteString(r.Text)
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

// ExerciseKind is how the page's own state classifies an exercise; the original bot's policy distinguished these
// because each is completed by a different user action.
type ExerciseKind string

const (
	KindCode        ExerciseKind = "code"
	KindReadonlyRun ExerciseKind = "readonly_example_run"
	KindErrorDemo   ExerciseKind = "expected_error_demo"
	KindFillBlanks  ExerciseKind = "fill_in_blank"
	KindChoice      ExerciseKind = "multiple_choice"
	KindSurvey      ExerciseKind = "survey"
	KindLocked      ExerciseKind = "locked"
	KindNotExercise ExerciseKind = "not_exercise"
)

// SectionAction is what the session must do for a classified exercise.
type SectionAction string

const (
	ActSolve      SectionAction = "solve"
	ActRunAsIs    SectionAction = "run_as_is"
	ActShowError  SectionAction = "show_error"
	ActFillBlanks SectionAction = "fill_blanks"
	ActSkip       SectionAction = "skip"
)

// SectionPolicy is the decision for one exercise section, with the visible evidence for it.
type SectionPolicy struct {
	Kind   ExerciseKind  `json:"kind"`
	Action SectionAction `json:"action"`
	Reason string        `json:"reason"`
}

// ClassifySection applies the doctrine to a section the browser service just read.
func ClassifySection(text string, editorLocked, runEnabled, hasBlanks bool, choices int, isExercise bool) SectionPolicy {
	t := strings.Join(strings.Fields(text), " ")
	switch {
	case !isExercise && choices == 0:
		return SectionPolicy{KindNotExercise, ActSkip, "no code editor, options or exercise statement is visible in this section"}
	case editorLocked && !runEnabled:
		return SectionPolicy{KindLocked, ActSkip, "the editor and its run control are both disabled: this exercise is locked"}
	case surveyRe.MatchString(t) && choices > 0:
		return SectionPolicy{KindSurvey, ActSkip, "this is a self-confidence survey, not a graded exercise"}
	case expectedErrorRe.MatchString(t) && errorShownRe.MatchString(t):
		return SectionPolicy{KindErrorDemo, ActShowError, "the platform shows the error this demonstration asks to find"}
	case expectedErrorRe.MatchString(t):
		return SectionPolicy{KindErrorDemo, ActRunAsIs, "the exercise asks to find the error in the shown program, so it runs unchanged"}
	case editorLocked && runEnabled, runEnabled && readonlyRe.MatchString(t):
		return SectionPolicy{KindReadonlyRun, ActRunAsIs, "the exercise asks to run the shown program unchanged"}
	case hasBlanks:
		return SectionPolicy{KindFillBlanks, ActFillBlanks, "the exercise has visible fill-in-the-blank inputs"}
	case choices >= 2:
		return SectionPolicy{KindChoice, ActSolve, "the exercise shows selectable options"}
	}
	return SectionPolicy{KindCode, ActSolve, "a code exercise with an editable editor"}
}

var (
	// comprehensionGateRe matches the platform's control for the learner's own comprehension declaration.
	comprehensionGateRe = regexp.MustCompile(`(?i)^\s*(فهمت|فهمتها|أفهمت|i understand|i understood|understood)\s*$`)
	// keyPointsRe matches the lesson's own key-points step that precedes that declaration.
	keyPointsRe = regexp.MustCompile(`(?i)(تحقق من النقاط الأساسية|تحقّق من النقاط الأساسية|تحقق مما تعلمته|تحقّق مما تعلمته|check the key points|what you learned)`)
)

// LearnerGateReason names the lesson's own comprehension check when the page shows one. The platform asks the learner
// to confirm they understood, and keeps the next lesson shut until they do: that confirmation is a statement about a
// person's understanding, so the agent reports it and stops instead of making it on their behalf.
func LearnerGateReason(text string, controlNames []string) string {
	gate := ""
	for _, n := range controlNames {
		if comprehensionGateRe.MatchString(n) {
			gate = strings.TrimSpace(n)
			break
		}
	}
	if gate == "" || !keyPointsRe.MatchString(text) {
		return ""
	}
	return "the lesson ends with its own comprehension check: it waits for the learner to confirm \"" + gate +
		"\" and then answer its questions, which unlocks the next lesson. That confirmation is the learner's own, so this session reports it instead of making it"
}

// lockedLessonsRe matches the platform's own notice that a chapter's lessons are still shut.
var lockedLessonsRe = regexp.MustCompile(`(?i)(يتم فتح الدروس عند التقدم في الفصول|يتم فتح الدروس|الدروس مغلقة|lessons (?:are )?(?:locked|unlock)|locked until)`)

// LockedContentReason names a locked chapter instead of reporting the page as finished: nothing here can be worked,
// and the reason is the platform's own gate rather than an absence of exercises.
func LockedContentReason(text string) string {
	m := lockedLessonsRe.FindString(text)
	if m == "" {
		return ""
	}
	return "this chapter's lessons are still locked by the platform (\"" + strings.TrimSpace(m) +
		"\"); nothing here can be worked, and the lock is not bypassed"
}

// assessmentRe matches the platform's graded tests, which belong to the learner and are never taken for them.
var assessmentRe = regexp.MustCompile(`(?i)(اختبار منتصف الطريق|اختبار نهائي|اختبار الفصل|اختبار|امتحان|mid-?course test|final exam|quiz|test)`)

// AssessmentNextReason names a graded test that is the platform's next step, so a finished lesson is not reported as a
// dead end and the test is never taken on the learner's behalf.
func AssessmentNextReason(controlNames []string) string {
	for _, n := range controlNames {
		trimmed := strings.TrimSpace(n)
		if trimmed == "" || !assessmentRe.MatchString(trimmed) {
			continue
		}
		// "الانتقال إلى اختبار منتصف الطريق" is the platform's own forward control; a bare word is not.
		if strings.HasPrefix(trimmed, "الانتقال إلى") || strings.HasPrefix(trimmed, "ابدأ") {
			return "the platform's next step is its graded test (\"" + trimmed + "\"), which measures the learner: this session reports it instead of taking it"
		}
	}
	return ""
}

// assessmentWords is the short, declared list of concepts that mark a graded test. It is used to leave such a test
// alone; it is not a menu of UI labels to click.
var assessmentWords = regexp.MustCompile(`(?i)(اختبار|امتحان|تقييم نهائي|quiz|exam|test|assessment)`)

// NumberedQuestionQuestion reports whether a read question is a numbered test question ("سؤال3 …" / "Question 3 …"),
// which is what separates a test screen from a survey that also shows options.
func NumberedQuestionQuestion(q string) bool {
	return numberedQuestionRe.MatchString(q)
}

// PageIsAssessment reports whether a page carries a numbered question, which is what makes it a test screen rather
// than a lesson that happens to show options.
func PageIsAssessment(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if numberedQuestionRe.MatchString(strings.TrimSpace(line)) {
			return true
		}
	}
	return false
}

var numberedQuestionRe = regexp.MustCompile(`(?i)^\s*(?:سؤال|question)\s*\d+`)

// IsAssessmentLabel reports whether a control names a graded test, which this agent never takes for the learner.
func IsAssessmentLabel(label string) bool { return assessmentWords.MatchString(label) }

// IsErrorLine reports whether a visible line is the platform's error output.
func IsErrorLine(line string) bool { return errorShownRe.MatchString(line) }

var (
	// surveyRe matches the platform's non-graded self-confidence surveys.
	surveyRe = regexp.MustCompile(`(?i)(ما مدى ثقتك|مدى ثقتك|قيّم مستوى|تقييم ذاتي|self[- ]?confidence|survey|استبيان)`)
	// expectedErrorRe matches an exercise that asks for an error to be found rather than fixed.
	expectedErrorRe = regexp.MustCompile(`(?i)(ابحث عن الأخطاء|اكتشف الخطأ|find the error|find the bug)`)
	// readonlyRe matches an exercise that asks to run the shown program without changing it.
	readonlyRe = regexp.MustCompile(`(?i)(دون تعديل البرنامج|من دون تعديل البرنامج|without changing the program|run the program as shown)`)
	// errorShownRe matches the platform's visible error output.
	errorShownRe = regexp.MustCompile(`(?i)(SyntaxError|Traceback|NameError|TypeError|IndentationError|حدث خطأ)`)
)
