package planner

import (
	"strings"
	"testing"
)

// Regression suite: Arabic (MSA + Egyptian colloquial + mixed) and English programming requests.
// Each case pins the intent, sub-type and programming language the planner must infer.
var progCases = []struct {
	in, intent, sub, lang string
}{
	// Egyptian colloquial
	{"اكتبلي كود يحل المشكلة دي: احسب مجموع الأرقام الزوجية في ليستة", IntentCodeGenerate, "", "python"},
	{"اعملي فانكشن بايثون تعكس النص", IntentCodeGenerate, "", "python"},
	{"عايز كود جافاسكربت يرتب array من الأرقام", IntentCodeGenerate, "", "javascript"},
	{"الكود ده بيطلع error، صلحه\n```python\nprint(x)\n```", IntentCodeDebug, "", "python"},
	{"الكود ده مش شغال ليه؟\n```js\nconst a = [1,2,3]\nconsole.log(a.lenght.toFixed())\n```", IntentCodeDebug, "", "javascript"},
	{"اشرحلي ليه الخوارزمية دي بطيئة\n```python\ndef f(n):\n    return f(n-1)+f(n-2) if n>1 else n\n```", IntentCodeExplain, "performance", "python"},
	{"اشرحلي الكود ده بيعمل ايه\n```go\npackage main\nfunc main(){}\n```", IntentCodeExplain, "explain", "go"},
	{"شغله\n```python\nprint(2**10)\n```", IntentCodeRun, "", "python"},
	{"اكتبلي تستات للكود ده\n```python\ndef add(a,b): return a+b\n```", IntentCodeExplain, "tests", "python"},
	{"نضف الكود ده من غير ما تغير اللي بيعمله\n```python\ndef f(l):\n  r=[]\n  for i in l:\n    r.append(i*2)\n  return r\n```", IntentCodeExplain, "refactor", "python"},
	{"ابنيلي REST API بسيط بلغة Go", IntentCodeGenerate, "", "go"},
	{"محتاج كود C++ يحسب المضروب", IntentCodeGenerate, "", "cpp"},
	// Modern Standard Arabic
	{"اكتب دالة بايثون تتحقق من أن الرقم أولي", IntentCodeGenerate, "", "python"},
	{"أنشئ برنامج بلغة go يقرأ ملف ويعد الكلمات", IntentCodeGenerate, "", "go"},
	{"صحح هذا الكود\n```python\ndef avg(xs): return sum(xs)/len(xs)\nprint(avg([]))\n```", IntentCodeDebug, "", "python"},
	{"اشرح هذا الكود\n```c\nint main(){return 0;}\n```", IntentCodeExplain, "explain", "c"},
	{"حسّن أداء هذا الكود\n```python\ndef has_dup(l):\n    return any(l.count(x)>1 for x in l)\n```", IntentCodeExplain, "performance", "python"},
	{"تحقق من صحة الكود\n```sql\nselec * frm t;\n```", IntentCodeValidate, "", "sql"},
	{"نفذ هذا الكود\n```bash\necho hello\n```", IntentCodeRun, "", "bash"},
	{"قارن بين الترتيب بالدمج والترتيب السريع", IntentCodeExplain, "compare", ""},
	{"اكتب استعلام SQL يجيب أعلى 5 رواتب", IntentCodeGenerate, "", "sql"},
	{"اكتب دالة Dart ترجع مجموع قائمة", IntentCodeGenerate, "", "dart"},
	// Mixed Arabic + English technical terms
	{"اكتب function في Python تعمل binary search", IntentCodeGenerate, "", "python"},
	{"الـ function دي بتطلع IndexError ليه؟\n```python\nl=[1]\nprint(l[3])\n```", IntentCodeDebug, "", "python"},
	{"اعمل unit tests للـ class ده\n```python\nclass A:\n    def f(self): return 1\n```", IntentCodeExplain, "tests", "python"},
	{"optimize الكود ده\n```js\nfor (let i=0;i<a.length;i++){ for (let j=0;j<a.length;j++){} }\n```", IntentCodeExplain, "performance", "javascript"},
	// English
	{"Build a complete REST API in Go.", IntentCodeGenerate, "", "go"},
	{"Find the memory leak in this code\n```js\nconst cache = {};\nfunction add(k,v){ cache[k]=v }\n```", IntentCodeDebug, "", "javascript"},
	{"Optimize this implementation without changing its behavior.\n```python\ndef f(xs):\n    return [x for x in xs if xs.count(x)==1]\n```", IntentCodeExplain, "performance", "python"},
	{"Write a Python function that checks if a string is a palindrome", IntentCodeGenerate, "", "python"},
	{"Implement Dijkstra's algorithm in C++", IntentCodeGenerate, "", "cpp"},
	{"Write a bash script that counts lines in all .txt files", IntentCodeGenerate, "", "bash"},
	{"Generate unit tests for this\n```python\ndef inc(x): return x+1\n```", IntentCodeExplain, "tests", "python"},
	{"Why does this crash?\n```c\nint main(){int *p=0; return *p;}\n```", IntentCodeDebug, "", "c"},
	{"Explain the time complexity of this\n```python\nfor i in range(n):\n    for j in range(i):\n        pass\n```", IntentCodeExplain, "performance", "python"},
	{"Review this code\n```go\npackage main\nfunc main(){ var m map[string]int; m[\"a\"]=1 }\n```", IntentCodeExplain, "review", "go"},
	{"Refactor this without changing its behavior\n```js\nfunction f(a){var r=[];for(var i=0;i<a.length;i++){r.push(a[i]*2)}return r}\n```", IntentCodeExplain, "refactor", "javascript"},
	{"Compare quicksort and mergesort", IntentCodeExplain, "compare", ""},
	{"What does this print?\n```python\nprint([i*i for i in range(4)])\n```", IntentCodeRun, "", "python"},
	{"Is this valid SQL?\n```sql\nSELECT * FROM t WHERE;\n```", IntentCodeValidate, "", "sql"},
	{"Write a TypeScript function that deep-merges two objects", IntentCodeGenerate, "", "typescript"},
	{"Write an HTML page with a contact form", IntentCodeGenerate, "", "html"},
	{"run this\n```go\npackage main\nimport \"fmt\"\nfunc main(){ fmt.Println(1) }\n```", IntentCodeRun, "", "go"},
	{"explain recursion", IntentGeneral, "explain", ""},
}

func TestProgrammingRequestRegression(t *testing.T) {
	failed := 0
	for _, c := range progCases {
		u := Understand(c.in)
		ok := u.Intent == c.intent && (c.sub == "" || u.SubType == c.sub) && (c.lang == "" || u.Language == c.lang)
		if !ok {
			failed++
			t.Errorf("%q\n   got intent=%s sub=%s lang=%s (normalized=%q)\n  want intent=%s sub=%s lang=%s",
				firstLine(c.in), u.Intent, u.SubType, u.Language, u.Normalized, c.intent, c.sub, c.lang)
		}
	}
	t.Logf("programming regression: %d/%d correct", len(progCases)-failed, len(progCases))
}

func firstLine(s string) string { return strings.SplitN(s, "\n", 2)[0] }

func TestNormalizeIntentKeepsMeaning(t *testing.T) {
	cases := map[string][]string{
		"اعمل دالة تعكس ترتيب الحروف في النص":        {"function", "reverse", "characters", "string"},
		"اكتبلي كود يرتب الليستة":                    {"write", "code", "sort", "list"},
		"الكود ده بيطلع error صلحه":                  {"code", "error", "fix"},
		"اشرحلي ليه الخوارزمية دي بطيئة":             {"explain", "why", "algorithm", "slow"},
		"اكتب function في Python تعمل binary search": {"function", "python", "binary", "search"},
	}
	for in, want := range cases {
		got := NormalizeIntent(in)
		for _, w := range want {
			if !strings.Contains(" "+got+" ", " "+w+" ") {
				t.Errorf("NormalizeIntent(%q) = %q, missing %q", in, got, w)
			}
		}
	}
	if NormalizeIntent("write a function") != "" {
		t.Error("English input must not be rewritten")
	}
}
