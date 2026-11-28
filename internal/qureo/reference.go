package qureo

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var copyProgramRe = regexp.MustCompile(`(?i)أدخل (?:برنامجك كما يلي|(?:البرنامج|نفس البرنامج|البرنامج نفسه).{0,30}(?:كما|أدناه|الموضح))|enter (?:the same|this|the following) program|copy (?:the|this) program`)
var referenceCallRe = regexp.MustCompile(`([A-Za-z_][A-Za-z_0-9.]*)\s*\(`)
var allowedReferenceCall = regexp.MustCompile(`^(?:print|round|max|min|abs|int|float|str|len|math\.(?:floor|ceil|sqrt|trunc|pow)|random\.(?:random|randint|uniform))$`)

// Extract only a small, explicit copy-program reference, before hints/output.
// This is a candidate, never executable until the normal AST/sandbox validation.
func ShownProgram(ex PageExercise) (string, bool) {
	if ex.Language != "" && ex.Language != "python" {
		return "", false
	}
	if !copyProgramRe.MatchString(ex.Statement) {
		return "", false
	}
	var lines []string
	branch := false
	started := false
	hasPrint := false
	for _, raw := range strings.Split(ex.Statement, "\n") {
		l := strings.TrimSpace(raw)
		if l == "" {
			continue
		}
		isImport := l == "import random" || l == "import math"
		isPrint := strings.HasPrefix(l, "print(") && strings.HasSuffix(l, ")") && !strings.ContainsAny(l, ";`\\") && !strings.Contains(l, "__")
		if isPrint {
			for _, m := range referenceCallRe.FindAllStringSubmatch(l, -1) {
				if !allowedReferenceCall.MatchString(m[1]) {
					isPrint = false
				}
			}
		}
		isIf := referenceRandomIf.MatchString(l)
		isElse := l == "else:" && branch
		if isImport || isPrint || isIf || isElse {
			started = true
			if isPrint && branch {
				lines = append(lines, "    "+l)
			} else {
				lines = append(lines, l)
			}
			if isIf || isElse {
				branch = true
			}
			hasPrint = hasPrint || isPrint
			if len(lines) > 20 {
				return "", false
			}
			continue
		}
		if started {
			break
		}
		// Nothing in an output/hint panel is treated as source code.
		if strings.Contains(l, "تلميح") || strings.Contains(l, "مثال:") || strings.EqualFold(l, "Expected output") {
			break
		}
	}
	ref := strings.Join(lines, "\n")
	for _, module := range []string{"math", "random"} {
		if strings.Contains(ref, module+".") && !strings.Contains(ref, "import "+module) {
			for _, line := range strings.Split(ex.StarterCode, "\n") {
				if strings.TrimSpace(line) == "import "+module {
					ref = "import " + module + "\n" + ref
					break
				}
			}
		}
	}
	return ref, started && hasPrint
}
func SameProgram(a, b string) bool {
	norm := func(s string) string {
		var lines []string
		for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		return strings.Join(lines, "\n")
	}
	return norm(a) == norm(b)
}

type NumericOutput struct {
	Low, High               float64
	ExclusiveHigh, Integral bool
}

var randomPrint = regexp.MustCompile(`^print\(random\.(random|randint|uniform)\(([^)]*)\)\)$`)

// Property oracle derived from an explicitly displayed random call, not its sample draw.
func RandomReferenceOutputs(ex PageExercise, code string) ([]NumericOutput, bool) {
	ref, ok := ShownProgram(ex)
	if !ok || !SameProgram(ref, code) {
		return nil, false
	}
	var specs []NumericOutput
	for _, line := range strings.Split(ref, "\n") {
		if line == "import random" {
			continue
		}
		m := randomPrint.FindStringSubmatch(strings.ReplaceAll(line, " ", ""))
		if m == nil {
			return nil, false
		}
		spec := NumericOutput{}
		if m[1] == "random" {
			if m[2] != "" {
				return nil, false
			}
			spec.High = 1
			spec.ExclusiveHigh = true
		} else {
			parts := strings.Split(m[2], ",")
			if len(parts) != 2 {
				return nil, false
			}
			a, e := strconv.ParseFloat(parts[0], 64)
			b, e2 := strconv.ParseFloat(parts[1], 64)
			if e != nil || e2 != nil || math.IsNaN(a) || math.IsNaN(b) || math.IsInf(a, 0) || math.IsInf(b, 0) {
				return nil, false
			}
			if m[1] == "randint" {
				if a > b || a != math.Trunc(a) || b != math.Trunc(b) {
					return nil, false
				}
				spec.Integral = true
			} else if a > b {
				a, b = b, a
			}
			spec.Low, spec.High = a, b
		}
		specs = append(specs, spec)
	}
	return specs, len(specs) > 0
}
func CheckNumericOutputs(specs []NumericOutput, output string) bool {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != len(specs) {
		return false
	}
	for i, line := range lines {
		v, e := strconv.ParseFloat(strings.TrimSpace(line), 64)
		s := specs[i]
		if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < s.Low || v > s.High || (s.ExclusiveHigh && v == s.High) || (s.Integral && v != math.Trunc(v)) {
			return false
		}
	}
	return true
}

var referenceRandomIf = regexp.MustCompile(`^if random\.random\(\)\s*(?:>=|>|<=|<)\s*-?\d+(?:\.\d+)?:$`)

func RandomBranchReferenceOutputs(ex PageExercise, code string) ([]string, bool) {
	ref, ok := ShownProgram(ex)
	if !ok || !SameProgram(ref, code) {
		return nil, false
	}
	lines := strings.Split(ref, "\n")
	if len(lines) != 5 || lines[0] != "import random" || !referenceRandomIf.MatchString(lines[1]) || lines[3] != "else:" {
		return nil, false
	}
	var outputs []string
	for _, i := range []int{2, 4} {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "print(") || !strings.HasSuffix(l, ")") {
			return nil, false
		}
		v, e := strconv.Unquote(l[6 : len(l)-1])
		if e != nil || strings.Contains(v, "\n") {
			return nil, false
		}
		outputs = append(outputs, v)
	}
	return outputs, true
}
func CheckRandomReferenceOutput(ex PageExercise, code, out string) (bool, bool) {
	if specs, ok := RandomReferenceOutputs(ex, code); ok {
		return CheckNumericOutputs(specs, out), true
	}
	if allowed, ok := RandomBranchReferenceOutputs(ex, code); ok {
		for _, s := range allowed {
			if strings.TrimSpace(out) == s {
				return true, true
			}
		}
		return false, true
	}
	return false, false
}
