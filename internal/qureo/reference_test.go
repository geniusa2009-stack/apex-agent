package qureo

import "testing"

func TestShownProgramIsNotItsIllustrativeOutput(t *testing.T) {
	for _, header := range []string{"أدخل برنامجك كما يلي:", "أدخل البرنامج نفسه كما هو موضح أدناه.", "Enter the following program:"} {
		ex := PageExercise{Language: "python", Statement: header + "\nimport random\nprint(random.random())\nتلميحات\n0.3979808405450185"}
		ref, ok := ShownProgram(ex)
		if !ok || ref != "import random\nprint(random.random())" {
			t.Fatal(ref, ok)
		}
		if len(StatementGap(ex, "print(0.3979808405450185)")) == 0 {
			t.Fatal("sample hardcoding accepted")
		}
	}
}
func TestShownProgramPreservesRequiredStarterImport(t *testing.T) {
	ex := PageExercise{Language: "python", Statement: "أدخل البرنامج نفسه كما هو موضح أدناه.\nprint(round(9.5))\nprint(math.floor(9.5))\nتلميحات", StarterCode: "import math\nprint()\nprint()"}
	ref, ok := ShownProgram(ex)
	if !ok || ref != "import math\nprint(round(9.5))\nprint(math.floor(9.5))" {
		t.Fatal(ref)
	}
}
func TestShownProgramRejectsUnsafeAndNonReferenceText(t *testing.T) {
	for _, stmt := range []string{"Expected output\n0.5", "Enter the following program:\nprint(__import__('os').system('anything'))", "Enter the following program:\nprint(eval('anything'))", "أدخل برنامجك كما يلي:\nتلميحات\nprint(5)"} {
		if ref, ok := ShownProgram(PageExercise{Statement: stmt, Language: "python"}); ok {
			t.Fatal("unexpected reference", ref)
		}
	}
}
func TestRandomOutputPropertiesAcrossDifferentCalls(t *testing.T) {
	cases := []struct{ call, good, bad string }{
		{"random.random()", "0.121", "1"}, {"random.randint(2, 8)", "8", "8.5"}, {"random.uniform(-3, 2)", "-2.5", "3"},
	}
	for _, tt := range cases {
		code := "import random\nprint(" + tt.call + ")"
		ex := PageExercise{Language: "python", Statement: "Enter the following program:\n" + code + "\nExpected output\n0.5"}
		specs, ok := RandomReferenceOutputs(ex, code)
		if !ok || !CheckNumericOutputs(specs, tt.good) || CheckNumericOutputs(specs, tt.bad) {
			t.Fatal(tt.call)
		}
		for _, v := range []string{"NaN", "Inf", "-Inf", tt.good + "\n" + tt.good} {
			if CheckNumericOutputs(specs, v) {
				t.Fatal("invalid output accepted", v)
			}
		}
		if _, ok := RandomReferenceOutputs(ex, "print(0.5)"); ok {
			t.Fatal("constant mistaken for random source")
		}
	}
}

func TestReferenceLinesSharedWithStarterAreNotDiscarded(t *testing.T) {
	ref := "import random\nif random.random() >= 0.5:\n    print(\"Good\")\nelse:\n    print(\"Careful\")"
	starter := "⟦____⟧\nif ⟦____⟧\n    print(\"Good\")\nelse:\n    print(\"Careful\")"
	page := map[string]any{"text": "جرّب كتابة الكود!\nأدخل برنامجك كما يلي:\n" + ref + "\nتلميحات\nمثال: النتيجة\nGood\nPython\n" + starter, "controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود"}}}
	ex := ParseExercise(page, map[string]any{"type": "blanks"}, starter, "python")
	got, ok := ShownProgram(ex)
	if !ok || got != ref {
		t.Fatalf("reference corrupted: %q in %q", got, ex.Statement)
	}
	for _, s := range []string{"Good", "Careful"} {
		if pass, supported := CheckRandomReferenceOutput(ex, ref, s); !supported || !pass {
			t.Fatal(s)
		}
	}
	if pass, _ := CheckRandomReferenceOutput(ex, ref, "unexpected"); pass {
		t.Fatal("unlisted output accepted")
	}
	if _, supported := CheckRandomReferenceOutput(ex, "print(\"Good\")", "Good"); supported {
		t.Fatal("hardcoded branch treated as random algorithm")
	}
}
