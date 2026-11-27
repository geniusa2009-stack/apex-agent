package planner

import (
	"strings"
	"testing"
)

func TestProgramCreationWithSecondaryExplanationStillRunsTests(t *testing.T) {
	for _, goal := range []string{
		"اكتب برنامج Python كاملًا يجمع الأعداد الزوجية واختبره واشرح الأخطاء إن ظهرت",
		"اكتبلي كود بايثون يحسب المجموع وبعدين اشرحلي الفكرة",
		"اعملي فانكشن بايثون تجمع الأرقام واشرحلي فكرتها",
		"من فضلك اكتب دالة Python تتحقق من الرقم واشرح التعقيد",
		"Write a Python program that sums even numbers and explain the solution",
		"Please create a complete Python function and explain how it works",
	} {
		u := Understand(goal)
		if u.Intent != IntentCodeGenerate {
			t.Errorf("%q => %s/%s", goal, u.Intent, u.SubType)
			continue
		}
		p := Build(u)
		var names []string
		for _, step := range p.Steps {
			names = append(names, step.Tool)
		}
		if !strings.Contains(strings.Join(names, ","), "llm.code,code.run") {
			t.Errorf("generation did not execute: %v", names)
		}
	}
	for _, goal := range []string{
		"اشرحلي ازاي اكتب برنامج Python يجمع الأعداد",
		"Explain how to write a Python program",
		"اشرح هذا الكود\n```python\nprint(1)\n```",
		"write unit tests for this\n```python\ndef f(): return 1\n```",
	} {
		if u := Understand(goal); u.Intent == IntentCodeGenerate {
			t.Errorf("explanation/test request incorrectly converted: %q", goal)
		}
	}
}
