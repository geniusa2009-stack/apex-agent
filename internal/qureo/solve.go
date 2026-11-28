package qureo

// Deterministic solving: the rules below turn an unambiguous visible statement into a candidate solution
// without a model. They are deliberately narrow: when the statement does not match a rule exactly the solver
// returns "not sufficient" and the caller escalates to a grounded model call, or reports what evidence is missing.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Candidate is a proposed solution. Nothing here touches the platform: validation and entry are separate stages.
type Candidate struct {
	Kind        string  `json:"kind"`               // code | choice
	Code        string  `json:"code,omitempty"`     // python source
	Choice      string  `json:"choice,omitempty"`   // visible option text for a multiple-choice question
	Language    string  `json:"language,omitempty"` // language of Code
	Strategy    string  `json:"strategy"`           // reused-verified-solution | deterministic:<rule> | model | none
	Confidence  float64 `json:"confidence"`
	Rule        string  `json:"rule,omitempty"`
	Explanation string  `json:"explanation,omitempty"`
}

// NormalizePrompt mirrors the QUREO engine's prompt normalisation so fingerprints agree.
func NormalizePrompt(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.NewReplacer("“", "\"", "”", "\"", "«", "\"", "»", "\"", "×", "x", "÷", "/").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// ExerciseFingerprint is the QUREO engine's exercise identity: sha256(lower(exerciseType) + ":" + normalized prompt).
func ExerciseFingerprint(exerciseType, prompt string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(exerciseType)) + ":" + NormalizePrompt(prompt)))
	return hex.EncodeToString(h[:])
}

// promptSimilar reports whether a stored prompt describes the same exercise as the visible statement.
// Both the fingerprint and this textual match must hold before a stored solution is reused.
func promptSimilar(a, b string) bool {
	na, nb := strings.ToLower(NormalizePrompt(a)), strings.ToLower(NormalizePrompt(b))
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	return tokenOverlap(na, nb) >= 0.9
}

func tokenOverlap(a, b string) float64 {
	words := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, w := range strings.FieldsFunc(s, func(r rune) bool {
			return !(r == '_' || r == '-' || r == '\'' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= 0x0600 && r <= 0x06FF))
		}) {
			if len(w) > 1 {
				m[w] = true
			}
		}
		return m
	}
	wa, wb := words(a), words(b)
	if len(wa) == 0 || len(wb) == 0 {
		return 0
	}
	shared := 0
	for w := range wa {
		if wb[w] {
			shared++
		}
	}
	return float64(shared) / float64(len(wa)+len(wb)-shared)
}

// MatchStored returns a stored exercise whose fingerprint and visible prompt both match ex, so a verified
// solution may be reused. A prompt match alone is not enough, and a solution is only reused when it was
// verified before.
func MatchStored(ex PageExercise, stored []Exercise) (Exercise, bool) {
	for _, s := range stored {
		if strings.TrimSpace(s.VerifiedSolution) == "" {
			continue
		}
		sType := s.ExerciseType
		if sType == "" {
			sType = ex.ExerciseType
		}
		fp := s.Fingerprint
		if fp == "" {
			fp = ExerciseFingerprint(sType, s.Prompt)
		}
		if !strings.EqualFold(fp, ex.Fingerprint) {
			continue
		}
		if !promptSimilar(s.Prompt, ex.Statement) {
			continue
		}
		return s, true
	}
	return Exercise{}, false
}

var (
	quotedRe   = regexp.MustCompile(`["“”'«»]([^"“”'«»\n]{1,160})["“”'«»]`)
	arithRe    = regexp.MustCompile(`-?\d+(?:\.\d+)?(?:\s*[-+*/%x×÷]\s*-?\d+(?:\.\d+)?)+`)
	assignRe   = regexp.MustCompile(`(?i)(?:variable|متغير)[^.\n]{0,50}?(?:named|called|اسمه|اسمها|باسم|تسمى|يسمى)\s*["“']?([A-Za-z_]\w*)["”']?`)
	valueRe    = regexp.MustCompile(`(?i)(?:value|قيمة)\s*(?:of\s*|يساوي\s*|هي\s*)?(-?\d+(?:\.\d+)?|["“'][^"”'\n]{1,80}["”'])`)
	assignToRe = regexp.MustCompile(`(?i)(?:assign|set|store|ضع|عيّن|عين|أسند|اسند|أسندت|اسندت)\s+(-?\d+(?:\.\d+)?|"[^"\n]{1,80}")\s+(?:to|in|في|إلى|الى)\s+(?:the\s+)?(?:variable\s+)?([A-Za-z_]\w*)`)
	literalRe  = regexp.MustCompile(`(?i)\b([A-Za-z_]\w*)\s*=\s*(-?\d+(?:\.\d+)?|"[^"\n]{1,80}"|'[^'\n]{1,80}')`)
	// printLitRe only matches a print instruction followed by the text to print.
	printLitRe = regexp.MustCompile(`(?i)(?:اطبع|اطبعي|print(?:s|ing)?[^.\n]{0,20}?)\s*[:：]?\s*["“”'«»]([^"“”'«»\n]{1,160})["“”'«»]`)
	teachingRe = regexp.MustCompile(`(?i)تكتب|تكتبين|نكتب|[Yy]ou write|e\.g\.`)
	rangeRe    = regexp.MustCompile(`(?i)(?:from|between|من)\s*(-?\d+)\s*(?:to|and|through|إلى|الى|حتى)\s*(-?\d+)|(?:numbers?\s+)?1\s*(?:to|through)\s*(\d+)`)
	sumRe      = regexp.MustCompile(`(?i)\bsum\b|\btotal\b|مجموع|اجمع|إجمالي`)
	maxRe      = regexp.MustCompile(`(?i)\bmax(?:imum)?\b|\blargest\b|أكبر|الاكبر|الأكبر`)
	minRe      = regexp.MustCompile(`(?i)\bmin(?:imum)?\b|\bsmallest\b|أصغر|الاصغر|الأصغر`)
	lenRe      = regexp.MustCompile(`(?i)\blength\b|\bcount\b|\bsize\b|عدد|طول`)
	firstRe    = regexp.MustCompile(`(?i)\bfirst\b|أول|الاول|الأول`)
	evenOddRe  = regexp.MustCompile(`(?i)\b(even|odd)\b|زوجي|فردي`)
	// arConditionRe matches "إذا كان <var> <comparison> <number>".
	arConditionRe = regexp.MustCompile(`(?i)(?:إذا|اذا|عندما)\s*(?:كان|كانت)?\s*([A-Za-z_]\w*)\s*(أكبر من|اكبر من|أصغر من|اصغر من|يساوي|لا يساوي|>=|<=|>|<)\s*(-?\d+(?:\.\d+)?)`)
	// conditionRe marks a statement that asks the program to decide something.
	// conditionRe marks a statement that asks the program to decide something. It needs a condition, not the bare
	// word for "when" that also appears in lesson narration.
	conditionRe  = regexp.MustCompile(`(?i)\bif\b[^\n]{0,40}(?:[<>=!]=?|\bis\b|:)|else\b|\bunless\b|(?:إذا|اذا|عندما)\s+(?:كان|كانت|أكبر|اكبر|أصغر|اصغر|يساوي|يساوى)|في حال كان`)
	positiveRe   = regexp.MustCompile(`(?i)\b(positive|negative|zero)\b|موجب|سالب|صفر`)
	funcRe       = regexp.MustCompile(`(?i)\bdef\s+([A-Za-z_]\w*)\s*\(([^)]*)\)|\bfunction\s+([A-Za-z_]\w*)\s*\(([^)]*)\)|دالة\s+([A-Za-z_]\w*)\s*\(([^)]*)\)`)
	productRe    = regexp.MustCompile(`(?i)\bproduct\b|\bmultipl|\bضرب`)
	differenceRe = regexp.MustCompile(`(?i)\bdifference\b|\bsubtract\b|\bطرح\b`)
	sumWordRe    = regexp.MustCompile(`(?i)\bsum\b|\badd\b|\btotal\b|مجموع|جمع`)
	listValsRe   = regexp.MustCompile(`\[([-\d\s,.]+)\]`)
	commentRe    = regexp.MustCompile(`(?i)\bcomment\b|تعليق`)
	arNumRe      = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
	// arAddToVarRe reads a later step that changes a variable: "أسند إلى X قيمة X مضافا إليها 8" or "أضف 8 إلى X".
	arAddToVarRe = regexp.MustCompile(`(?i)(?:أسند|اسند)\s+إلى\s+([A-Za-z_]\w*)\s+قيمة\s+([A-Za-z_]\w*)\s+مضاف(?:ا|ة)?\s+إليها\s+(-?\d+(?:\.\d+)?)|أضف\s+(-?\d+(?:\.\d+)?)\s+إلى\s+(?:المتغير\s+)?([A-Za-z_]\w*)`)
	printWordRe  = regexp.MustCompile(`(?i)\bprint|اطبع|طباعة|يطبع|تطبع|نطبع`)
)

// Deterministic solves the visible exercise with rules. ok=false means the statement is not one of the
// supported unambiguous shapes and the caller must escalate.
func Deterministic(ex PageExercise) (Candidate, bool) {
	if !ex.IsExercise || strings.TrimSpace(ex.Statement) == "" {
		return Candidate{}, false
	}
	if ex.ExerciseType == "multiple_choice" {
		return deterministicChoice(ex)
	}
	if ex.Language != "" && ex.Language != "python" {
		return Candidate{}, false
	}
	stmt := strings.Join(strings.Fields(ex.Statement), " ")
	for _, rule := range []func(PageExercise, string) (Candidate, bool){
		ruleFunction, ruleLoop, ruleCondition, ruleList, ruleVariable, ruleCommentPrint, rulePrint, ruleArithmetic,
	} {
		if c, ok := rule(ex, stmt); ok {
			c.Kind = "code"
			c.Language = "python"
			return c, true
		}
	}
	return Candidate{}, false
}

func code(c Candidate, rule string, confidence float64, src, why string) (Candidate, bool) {
	c.Kind, c.Language, c.Strategy, c.Rule, c.Confidence = "code", "python", "deterministic:"+rule, rule, confidence
	c.Code = strings.TrimRight(src, "\n")
	c.Explanation = why
	return c, true
}

// commentStepRe finds a numbered instruction that asks to turn some text into a comment.
var commentStepRe = regexp.MustCompile(`(?i)(?:اجعل|حوّل|حول|turn|make|write|اكتب)[^\n]{0,60}(?:تعليق|comment)`)

// CommentRequirement returns the visible text a statement asks to make a comment, or "".
func CommentRequirement(ex PageExercise) string {
	for _, line := range strings.Split(ex.Statement, "\n") {
		if !commentStepRe.MatchString(line) {
			continue
		}
		if m := quotedRe.FindStringSubmatch(line); m != nil {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

// StatementGap lists statement requirements the candidate visibly fails. Only what the page states is checked, and
// only shapes that can be read off the code: today, a text the statement asks to make a comment.
func StatementGap(ex PageExercise, code string) []string {
	if ref, ok := ShownProgram(ex); ok && !SameProgram(ref, code) {
		return []string{"the task asks for the displayed reference program, not a literal sample output"}
	}
	want := CommentRequirement(ex)
	if want == "" {
		return nil
	}
	for _, line := range strings.Split(code, "\n") {
		t := strings.TrimSpace(line)
		if (strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//")) && strings.Contains(line, want) {
			return nil
		}
	}
	return []string{"the statement asks to make " + strconv.Quote(want) + " a comment, and the code has no comment line containing it"}
}

// ruleCommentPrint covers "make this text a comment, then print that text".
func ruleCommentPrint(ex PageExercise, stmt string) (Candidate, bool) {
	if !commentRe.MatchString(stmt) || !printWordRe.MatchString(stmt) {
		return Candidate{}, false
	}
	printAt := printWordRe.FindStringIndex(stmt)
	if printAt == nil {
		return Candidate{}, false
	}
	var printed, comment string
	for _, m := range quotedRe.FindAllStringSubmatchIndex(stmt, -1) {
		text := strings.TrimSpace(stmt[m[2]:m[3]])
		if text == "" {
			continue
		}
		if m[0] >= printAt[1] && printed == "" {
			printed = text
			continue
		}
		if comment == "" && m[0] < printAt[0] {
			comment = text
		}
	}
	if printed == "" || comment == "" || printed == comment {
		return Candidate{}, false
	}
	src := "# " + comment + "\nprint(" + pyQuote(printed) + ")"
	return code(Candidate{}, "comment-then-print", 0.9, src, "the statement asks for one visible text as a comment and another printed")
}

// rulePrint covers "print this text" tasks with literal text. Only a sentence that asks for the print is used:
// the lesson narration often shows syntax such as print("string"), which is an example, not the exercise.
func rulePrint(ex PageExercise, stmt string) (Candidate, bool) {
	if !printWordRe.MatchString(stmt) {
		return Candidate{}, false
	}
	// A statement that asks for a decision (or a repetition) is not a flat print: answering it with print() would
	// silently drop the condition the exercise is about.
	if conditionRe.MatchString(stmt) || loopRe.MatchString(stmt) {
		return Candidate{}, false
	}
	for _, m := range printLitRe.FindAllStringSubmatchIndex(stmt, -1) {
		before := strings.ToLower(stmt[:m[0]])
		if len(before) > 40 {
			before = before[len(before)-40:]
		}
		// "تكتب print(" / "you write print(" introduces syntax, and a re-run of an example is not the task.
		if teachingRe.MatchString(before) {
			continue
		}
		text := stmt[m[2]:m[3]]
		// "Compute "19+40" and print the result": the quoted text is the calculation itself, not text to print.
		if computeResultRe.MatchString(stmt) {
			if _, err := evalArithmetic(strings.NewReplacer("×", "*", "÷", "/", "x", "*", " ", "").Replace(text)); err == nil {
				return Candidate{}, false // ruleArithmetic prints the computed value
			}
		}
		// A number the statement says to compute must not be hardcoded: the printed text keeps its words and the
		// computed value is spliced in (print("... " + str(120+80) + " ...")).
		if expr := arithRe.FindString(stmt); expr != "" {
			norm := strings.NewReplacer("×", "*", "÷", "/", "x", "*", " ", "").Replace(expr)
			if v, err := evalArithmetic(norm); err == nil {
				if at := strings.Index(text, numLit(v)); at >= 0 {
					left, right := text[:at], text[at+len(numLit(v)):]
					if strings.TrimSpace(left) == "" && strings.TrimSpace(right) == "" {
						return Candidate{}, false // bare value: ruleArithmetic prints it
					}
					src := fmt.Sprintf("print(%s + str(%s) + %s)", pyQuoteRaw(left), norm, pyQuoteRaw(right))
					return code(Candidate{}, "print-text-arithmetic", 0.9, src, "the statement prints text that embeds a value it says to compute")
				}
			}
		}
		return code(Candidate{}, "print-literal", 0.95, fmt.Sprintf("print(%s)", pyQuote(text)), "the statement asks to print the visible text verbatim")
	}
	return Candidate{}, false
}

// computeResultRe: the statement asks for a calculation's result, not for the expression's text.
var computeResultRe = regexp.MustCompile(`(?i)يحسب|احسب|اِحسب|نتيجة الحساب|ناتج|calculate|compute|result of|計算`)

// ruleArithmetic covers "print the result of <expression>" with literal numbers.
func ruleArithmetic(ex PageExercise, stmt string) (Candidate, bool) {
	if !printWordRe.MatchString(stmt) {
		return Candidate{}, false
	}
	expr := arithRe.FindString(stmt)
	if expr == "" {
		return Candidate{}, false
	}
	norm := strings.NewReplacer("×", "*", "÷", "/", "x", "*", " ", "").Replace(expr)
	if _, err := evalArithmetic(norm); err != nil {
		return Candidate{}, false
	}
	return code(Candidate{}, "print-arithmetic", 0.9, "print("+norm+")", "the statement asks to print a literal arithmetic expression")
}

// ruleVariable covers "create a variable <name> with value <v> and print it".
func ruleVariable(ex PageExercise, stmt string) (Candidate, bool) {
	name, val := "", ""
	if m := assignRe.FindStringSubmatch(stmt); m != nil {
		name = m[1]
		if v := valueRe.FindStringSubmatch(stmt); v != nil {
			val = v[1]
		}
	} else if m := assignToRe.FindStringSubmatch(stmt); m != nil {
		val, name = m[1], m[2]
	} else if m := literalRe.FindStringSubmatch(stmt); m != nil && strings.Contains(strings.ToLower(stmt), "variable") {
		name, val = m[1], m[2]
	}
	if name == "" || val == "" {
		return Candidate{}, false
	}
	if strings.HasPrefix(val, "\"") || strings.HasPrefix(val, "'") {
		val = pyQuote(strings.Trim(val, "\"'“”"))
	}
	src := fmt.Sprintf("%s = %s", name, val)
	// A later step may change the variable by a visible amount: the program has to do that arithmetic, not print a
	// value it never computed.
	if m := arAddToVarRe.FindStringSubmatch(stmt); m != nil {
		target, step, added := m[1], m[3], m[4]
		if target == "" {
			target, step = m[5], m[4]
		}
		if target != "" && target != name {
			return Candidate{}, false
		}
		if step != "" {
			src += fmt.Sprintf("\n%s += %s", name, step)
		} else if added != "" {
			src += fmt.Sprintf("\n%s += %s", name, added)
		}
	}
	if printWordRe.MatchString(stmt) {
		src += fmt.Sprintf("\nprint(%s)", name)
	}
	return code(Candidate{}, "variable-assignment", 0.9, src, "the statement names the variable, its value and asks for it to be printed")
}

// ruleCondition covers "check whether <n> is even/odd/positive and print ...".
func ruleCondition(ex PageExercise, stmt string) (Candidate, bool) {
	// "إذا كان age أكبر من 18 اطبع "adult""": a visible comparison and the text to print when it holds.
	if m := arConditionRe.FindStringSubmatch(stmt); m != nil {
		v, num := m[1], m[3]
		// The comparison may be written in Arabic; the program needs the Python operator.
		op := map[string]string{"أكبر من": ">", "اكبر من": ">", "أصغر من": "<", "اصغر من": "<", "يساوي": "==", "لا يساوي": "!="}[m[2]]
		if op == "" {
			op = m[2]
		}
		if q := quotedRe.FindStringSubmatch(stmt); q != nil {
			src := fmt.Sprintf("if %s %s %s:\n    print(%s)", v, op, num, pyQuote(strings.TrimSpace(q[1])))
			return code(Candidate{}, "condition-threshold-ar", 0.85, src, "the statement compares a visible variable with a number and prints a visible text when it holds")
		}
	}
	var test, trueBranch, falseBranch string
	quoted := quotedRe.FindAllStringSubmatch(stmt, -1)
	if evenOddRe.MatchString(stmt) {
		num := arNumRe.FindString(stmt)
		if num == "" {
			return Candidate{}, false
		}
		test = fmt.Sprintf("%s %% 2 == 0", num)
		trueBranch, falseBranch = "Even", "Odd"
		if len(quoted) >= 2 {
			trueBranch, falseBranch = quoted[0][1], quoted[1][1]
		}
	} else if positiveRe.MatchString(stmt) {
		num := arNumRe.FindString(stmt)
		if num == "" || len(quoted) < 2 {
			return Candidate{}, false
		}
		test = fmt.Sprintf("%s >= 0", num)
		trueBranch, falseBranch = quoted[0][1], quoted[1][1]
	} else {
		return Candidate{}, false
	}
	num := arNumRe.FindString(stmt)
	src := fmt.Sprintf("n = %s\nif %s:\n    print(%s)\nelse:\n    print(%s)", num, test, pyQuote(trueBranch), pyQuote(falseBranch))
	return code(Candidate{}, "if-else", 0.85, src, "the statement gives the tested value and both branch outputs")
}

// ruleLoop covers "print the numbers from a to b" and "print the sum of the numbers from 1 to n".
func ruleLoop(ex PageExercise, stmt string) (Candidate, bool) {
	if !loopRe.MatchString(stmt) {
		return Candidate{}, false
	}
	m := rangeRe.FindStringSubmatch(stmt)
	if m == nil {
		return Candidate{}, false
	}
	lo, hi := 0, 0
	if m[3] != "" {
		lo, _ = strconv.Atoi("1")
		hi, _ = strconv.Atoi(m[3])
	} else {
		lo, _ = strconv.Atoi(m[1])
		hi, _ = strconv.Atoi(m[2])
	}
	if hi < lo || hi-lo > 10000 {
		return Candidate{}, false
	}
	if sumRe.MatchString(stmt) {
		src := fmt.Sprintf("total = 0\nfor n in range(%d, %d + 1):\n    total += n\nprint(total)", lo, hi)
		return code(Candidate{}, "loop-sum", 0.85, src, "the statement asks for the sum of a visible numeric range")
	}
	if !printWordRe.MatchString(stmt) {
		return Candidate{}, false
	}
	src := fmt.Sprintf("for n in range(%d, %d + 1):\n    print(n)", lo, hi)
	return code(Candidate{}, "loop-range", 0.85, src, "the statement asks to print a visible numeric range")
}

// ruleFunction covers "write a function add(a, b) that returns the sum".
func ruleFunction(ex PageExercise, stmt string) (Candidate, bool) {
	m := funcRe.FindStringSubmatch(stmt)
	if m == nil {
		return Candidate{}, false
	}
	name, params := m[1], m[2]
	if name == "" {
		name, params = m[3], m[4]
	}
	if name == "" {
		name, params = m[5], m[6]
	}
	args := splitParams(params)
	if name == "" || len(args) == 0 || len(args) > 4 {
		return Candidate{}, false
	}
	var body string
	switch {
	case len(args) == 2 && productRe.MatchString(stmt):
		body = fmt.Sprintf("return %s * %s", args[0], args[1])
	case len(args) == 2 && differenceRe.MatchString(stmt):
		body = fmt.Sprintf("return %s - %s", args[0], args[1])
	case len(args) == 2:
		body = fmt.Sprintf("return %s + %s", args[0], args[1])
	case len(args) == 1 && evenOddRe.MatchString(stmt):
		body = fmt.Sprintf("return %s %% 2 == 0", args[0])
	case len(args) == 1 && printWordRe.MatchString(stmt):
		if q := quotedRe.FindStringSubmatch(stmt); q != nil {
			body = fmt.Sprintf("print(%s)", pyQuote(strings.TrimSpace(q[1])))
		} else {
			body = fmt.Sprintf("print(%s)", args[0])
		}
	default:
		return Candidate{}, false
	}
	src := fmt.Sprintf("def %s(%s):\n    %s", name, strings.Join(args, ", "), body)
	return code(Candidate{}, "function", 0.8, src, "the statement names the function, its parameters and the operation to return")
}

// ruleList covers "create a list [..] and print its sum/max/min/length/first element".
func ruleList(ex PageExercise, stmt string) (Candidate, bool) {
	if !listRe.MatchString(stmt) {
		return Candidate{}, false
	}
	m := listValsRe.FindStringSubmatch(stmt)
	if m == nil {
		return Candidate{}, false
	}
	var nums []float64
	for _, tok := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		f, err := strconv.ParseFloat(tok, 64)
		if err != nil {
			return Candidate{}, false
		}
		nums = append(nums, f)
	}
	if len(nums) == 0 || len(nums) > 50 {
		return Candidate{}, false
	}
	vals := make([]string, len(nums))
	for i, f := range nums {
		vals[i] = numLit(f)
	}
	src := "numbers = [" + strings.Join(vals, ", ") + "]"
	var expr, rule string
	switch {
	case sumRe.MatchString(stmt):
		expr, rule = "sum(numbers)", "list-sum"
	case maxRe.MatchString(stmt):
		expr, rule = "max(numbers)", "list-max"
	case minRe.MatchString(stmt):
		expr, rule = "min(numbers)", "list-min"
	case lenRe.MatchString(stmt):
		expr, rule = "len(numbers)", "list-length"
	case firstRe.MatchString(stmt):
		expr, rule = "numbers[0]", "list-first"
	default:
		return Candidate{}, false
	}
	if !printWordRe.MatchString(stmt) {
		return Candidate{}, false
	}
	return code(Candidate{}, rule, 0.85, src+"\nprint("+expr+")", "the statement gives the list values and the operation to print")
}

// deterministicChoice answers a multiple-choice question only when the visible material makes one option certain:
// the exact program that prints a text the question names, the exact program that prints a named variable, or a
// visible arithmetic result.
func deterministicChoice(ex PageExercise) (Candidate, bool) {
	stmt := strings.Join(strings.Fields(ex.Statement), " ")
	if want := printProgramChoice(stmt, ex.Choices); want != "" {
		return Candidate{Kind: "choice", Choice: want, Strategy: "deterministic:choice-print-program", Rule: "choice-print-program",
			Confidence: 0.9, Explanation: "exactly one option is the program that prints the text the question names"}, true
	}
	if want := printVariableChoice(stmt, ex.Choices); want != "" {
		return Candidate{Kind: "choice", Choice: want, Strategy: "deterministic:choice-print-variable", Rule: "choice-print-variable",
			Confidence: 0.85, Explanation: "exactly one option prints the variable the question names"}, true
	}
	expr := arithRe.FindString(stmt)
	if expr == "" {
		return Candidate{}, false
	}
	norm := strings.NewReplacer("×", "*", "÷", "/", "x", "*", " ", "").Replace(expr)
	val, err := evalArithmetic(norm)
	if err != nil {
		return Candidate{}, false
	}
	want := numLit(val)
	for _, ch := range ex.Choices {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ch.Name), "=")) == want {
			return Candidate{Kind: "choice", Choice: ch.Name, Strategy: "deterministic:choice-arithmetic", Rule: "choice-arithmetic",
				Confidence: 0.9, Explanation: "the question asks for a visible arithmetic value and the option matches it"}, true
		}
	}
	return Candidate{}, false
}

// printProgramChoice finds the one option that is exactly the print of the text the question asks to print.
func printProgramChoice(stmt string, choices []Choice) string {
	if !printWordRe.MatchString(stmt) {
		return ""
	}
	quoted := quotedRe.FindStringSubmatch(stmt)
	if quoted == nil {
		return ""
	}
	want := strings.TrimSpace(quoted[1])
	if want == "" {
		return ""
	}
	exact := "print(" + pyQuote(want) + ")"
	found := ""
	for _, ch := range choices {
		if strings.TrimSpace(ch.Name) == exact {
			if found != "" {
				return "" // two identical options: nothing to choose between
			}
			found = ch.Name
		}
	}
	return found
}

// printVariableChoice finds the one option that prints the variable the question names.
func printVariableChoice(stmt string, choices []Choice) string {
	name := ""
	for _, m := range arAddToVarRe.FindAllStringSubmatch(stmt, -1) {
		if len(m) > 2 && m[2] != "" {
			name = m[2]
		}
	}
	if name == "" {
		if m := assignToRe.FindStringSubmatch(stmt); m != nil {
			name = m[2]
		}
	}
	if name == "" {
		return ""
	}
	exact := "print(" + name + ")"
	found := ""
	for _, ch := range choices {
		if strings.TrimSpace(ch.Name) == exact {
			if found != "" {
				return ""
			}
			found = ch.Name
		}
	}
	return found
}

// ---------------- helpers ----------------

// pyQuoteRaw quotes text without touching its spaces: a concatenation must keep them.
func pyQuoteRaw(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s) + "\""
}

func pyQuote(s string) string {
	s = strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(strings.TrimSpace(s))
	return "\"" + s + "\""
}

func splitParams(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(strings.SplitN(p, ":", 2)[0])
		p = strings.TrimSpace(strings.SplitN(p, "=", 2)[0])
		if p != "" && regexp.MustCompile(`^[A-Za-z_]\w*$`).MatchString(p) {
			out = append(out, p)
		}
	}
	return out
}

func numLit(f float64) string {
	if math.Abs(f-math.Round(f)) < 1e-9 {
		return strconv.FormatInt(int64(math.Round(f)), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// evalArithmetic evaluates + - * / % with normal precedence over literal numbers only.
func evalArithmetic(expr string) (float64, error) {
	toks, err := tokenizeArithmetic(expr)
	if err != nil {
		return 0, err
	}
	p := &arithParser{toks: toks}
	v, err := p.expr(0)
	if err != nil {
		return 0, err
	}
	if p.pos != len(p.toks) {
		return 0, fmt.Errorf("unexpected %q", p.toks[p.pos])
	}
	return v, nil
}

func tokenizeArithmetic(s string) ([]string, error) {
	var out []string
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ':
			i++
		case c >= '0' && c <= '9' || c == '.':
			j := i
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
				j++
			}
			out = append(out, s[i:j])
			i = j
		case strings.ContainsRune("+-*/%()", rune(c)):
			out = append(out, string(c))
			i++
		default:
			return nil, fmt.Errorf("unsupported character %q", string(c))
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty expression")
	}
	return out, nil
}

type arithParser struct {
	toks []string
	pos  int
}

func (p *arithParser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return ""
}

var arithPrec = map[string]int{"+": 1, "-": 1, "*": 2, "/": 2, "%": 2}

func (p *arithParser) expr(minPrec int) (float64, error) {
	left, err := p.unary()
	if err != nil {
		return 0, err
	}
	for {
		op := p.peek()
		prec, ok := arithPrec[op]
		if !ok || prec < minPrec {
			return left, nil
		}
		p.pos++
		right, err := p.expr(prec + 1)
		if err != nil {
			return 0, err
		}
		switch op {
		case "+":
			left += right
		case "-":
			left -= right
		case "*":
			left *= right
		case "/":
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			left /= right
		case "%":
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			left = math.Mod(left, right)
		}
	}
}

func (p *arithParser) unary() (float64, error) {
	t := p.peek()
	switch t {
	case "-":
		p.pos++
		v, err := p.unary()
		return -v, err
	case "+":
		p.pos++
		return p.unary()
	case "(":
		p.pos++
		v, err := p.expr(0)
		if err != nil {
			return 0, err
		}
		if p.peek() != ")" {
			return 0, fmt.Errorf("missing )")
		}
		p.pos++
		return v, nil
	case "":
		return 0, fmt.Errorf("unexpected end of expression")
	}
	p.pos++
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, err
	}
	return f, nil
}

// AttemptedHashes returns the candidate code hashes already tried for an exercise, from step outputs.
func AttemptedHashes(outputs map[string]map[string]any) map[string]bool {
	seen := map[string]bool{}
	refs := make([]string, 0, len(outputs))
	for r := range outputs {
		refs = append(refs, r)
	}
	sort.Strings(refs)
	for _, r := range refs {
		o := outputs[r]
		if h, ok := o["code_hash"].(string); ok && h != "" {
			seen[h] = true
		}
		if c, ok := o["code"].(string); ok && c != "" && o["kind"] != "choice" {
			seen[CodeHash(c)] = true
		}
		if ch, ok := o["choice"].(string); ok && ch != "" {
			seen[CodeHash("choice:"+strings.TrimSpace(ch))] = true
		}
	}
	return seen
}
