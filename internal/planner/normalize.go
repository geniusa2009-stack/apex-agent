package planner

import (
	"sort"
	"strings"
	"unicode"
)

// Arabic (MSA + Egyptian colloquial) → canonical English programming vocabulary.
// Used for intent normalization and cross-lingual memory retrieval. It never replaces the
// user's words: the gloss is added alongside the original request.
var arLexicon = []struct {
	stems []string
	en    string
}{
	{[]string{"اكتب", "اكتبلي", "اعملي", "اعمل", "سويلي", "برمج", "ابني", "ابنيلي", "انشئ", "أنشئ", "طلعلي"}, "write"},
	{[]string{"كود", "برنامج", "سكريبت", "سكربت", "اسكريبت"}, "code program"},
	{[]string{"دالة", "داله", "دوال", "فانكشن", "فنكشن", "ميثود"}, "function"},
	{[]string{"عكس", "تعكس", "يعكس", "اعكس", "معكوس", "مقلوب", "اقلب", "تقلب"}, "reverse"},
	{[]string{"رتب", "ترتب", "ترتيب", "فرز", "ترتيبها", "سورت"}, "sort order"},
	{[]string{"حرف", "حروف", "الحروف", "أحرف", "احرف"}, "characters letters"},
	{[]string{"نص", "النص", "نصوص", "سترنج", "جملة", "كلام"}, "string text"},
	{[]string{"كلمة", "كلمات", "الكلمات"}, "words"},
	{[]string{"قائمة", "قايمة", "ليستة", "ليست", "مصفوفة", "اراي", "أراي", "array"}, "list array"},
	{[]string{"رقم", "أرقام", "ارقام", "عدد", "اعداد", "أعداد", "نمبر"}, "number numbers"},
	{[]string{"أولي", "اولي", "الأولية", "الاولية", "برايم"}, "prime"},
	{[]string{"زوجي", "زوجية"}, "even"},
	{[]string{"فردي", "فردية"}, "odd"},
	{[]string{"مجموع", "اجمع", "جمع", "يجمع", "تجمع"}, "sum"},
	{[]string{"متوسط", "معدل"}, "average mean"},
	{[]string{"القاسم المشترك الأكبر", "القاسم المشترك الاكبر", "قاسم مشترك أكبر"}, "gcd greatest common divisor"},
	{[]string{"المضاعف المشترك الأصغر", "المضاعف المشترك الاصغر"}, "lcm least common multiple"},
	{[]string{"اكبر", "أكبر", "اعلى", "أعلى", "ماكس"}, "maximum largest"},
	{[]string{"اصغر", "أصغر", "اقل", "أقل", "مين"}, "minimum smallest"},
	{[]string{"عد", "عدد مرات", "تكرار", "يتكرر", "متكرر", "مكرر", "مكررة"}, "count duplicates frequency"},
	{[]string{"احذف", "امسح", "حذف", "مسح", "شيل"}, "remove delete"},
	{[]string{"دور", "ابحث", "بحث", "يدور", "تدور", "سيرش"}, "search find"},
	{[]string{"ثنائي", "باينري", "بايناري"}, "binary"},
	{[]string{"شجرة", "شجره", "تري"}, "tree"},
	{[]string{"قاموس", "ديكشنري", "dict"}, "dictionary map"},
	{[]string{"ملف", "ملفات", "فايل"}, "file"},
	{[]string{"اقرأ", "اقرا", "قراءة", "يقرأ"}, "read"},
	{[]string{"تاريخ", "التاريخ"}, "date"},
	{[]string{"وقت", "الوقت"}, "time"},
	{[]string{"عشوائي", "راندوم"}, "random"},
	{[]string{"حول", "تحويل", "يحول", "حوّل", "كونفرت"}, "convert"},
	{[]string{"صحيح", "صالح", "فاليد"}, "valid"},
	{[]string{"تحقق", "اتأكد", "تأكد", "اتحقق", "شيك"}, "check validate"},
	{[]string{"ايميل", "إيميل", "بريد"}, "email"},
	{[]string{"باليندروم", "متناظر", "متناظرة"}, "palindrome"},
	{[]string{"فيبوناتشي", "فيبونانشي", "فيبوناشي"}, "fibonacci"},
	{[]string{"مضروب", "عاملي", "فاكتوريال"}, "factorial"},
	{[]string{"صلح", "صلحه", "صلحلي", "اصلح", "أصلح", "صحح", "ظبط", "ظبطلي"}, "fix"},
	{[]string{"ايرور", "إيرور", "خطأ", "خطا", "غلط", "اكسبشن", "error"}, "error"},
	{[]string{"بيطلع", "بيدي", "طالع"}, "produces"},
	{[]string{"مش شغال", "مبيشتغلش", "مش راضي", "بيضرب", "واقع"}, "not working crashes"},
	{[]string{"اشرح", "اشرحلي", "فهمني", "وضح", "وضحلي"}, "explain"},
	{[]string{"ليه", "لماذا", "ليش"}, "why"},
	{[]string{"بطيء", "بطيئة", "بطيئه", "بطئ", "بطيئ", "تقيل", "بياخد وقت"}, "slow performance"},
	{[]string{"اسرع", "أسرع", "سرع", "سرّع", "حسن", "حسّن", "اوبتمايز"}, "optimize faster"},
	{[]string{"خوارزمية", "خوارزميه", "الجوريزم", "الخوارزمية"}, "algorithm"},
	{[]string{"تعقيد", "التعقيد", "كومبلكسيتي"}, "complexity"},
	{[]string{"اختبار", "اختبارات", "تيست", "تستات", "تست"}, "tests"},
	{[]string{"شغل", "شغله", "نفذ", "نفذه", "جرب", "جربه", "رن"}, "run"},
	{[]string{"سيرفر", "خادم", "سرفر"}, "server"},
	{[]string{"قاعدة بيانات", "داتابيز", "داتا بيز"}, "database"},
	{[]string{"رابط", "لينك", "يو ار ال"}, "url link"},
	{[]string{"طلب", "ريكوست", "ريكويست"}, "request"},
	{[]string{"ذاكرة", "الذاكرة", "ميموري"}, "memory"},
	{[]string{"تسريب", "ليك"}, "leak"},
	{[]string{"كلاس", "صنف"}, "class"},
	{[]string{"حلقة", "لوب", "تكرار حلقي"}, "loop"},
	{[]string{"مشكلة", "المشكلة", "مسألة", "المسالة", "بروبلم"}, "problem"},
	{[]string{"دمج", "ادمج", "يدمج", "تدمج", "ميرج"}, "merge"},
	{[]string{"مرتبة", "مرتبتين", "مترتبة", "مرتب"}, "sorted"},
	{[]string{"متحركة", "المتحركة", "حروف العلة", "فاول"}, "vowels"},
	{[]string{"مئوية", "سيليزيوس", "سلسيوس"}, "celsius"},
	{[]string{"فهرنهايت", "فهرنهيت"}, "fahrenheit"},
	{[]string{"تصاعدي", "تصاعديا", "تصاعدياً"}, "ascending"},
	{[]string{"تنازلي", "تنازليا", "تنازلياً"}, "descending"},
	{[]string{"تكراري", "بالتكرار", "ايتيراتيف"}, "iterative"},
	{[]string{"عودي", "تعاودي", "ريكيرسف", "ريكرجن"}, "recursive"},
	{[]string{"عنصر", "عناصر", "العناصر"}, "elements items"},
	{[]string{"مسطحة", "فلاتن"}, "flatten"},
	{[]string{"متداخلة", "متشعبة", "نستد"}, "nested"},
}

var arPrefixes = []string{"وال", "بال", "فال", "كال", "لل", "ال", "و", "ب", "ف", "ل", "ي", "ت", "ن"}

// StripDiacritics removes Arabic tashkeel and tatweel so "حسّن" and "حسن" compare equal.
func StripDiacritics(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 0x064B && r <= 0x065F) || r == 0x0670 || r == 0x0640 {
			return -1
		}
		return r
	}, s)
}

var arSuffixes = []string{"هم", "ها", "ات", "ين", "ون", "لي", "ه", "ة", "ي"}

func stripArabic(w string) []string {
	forms := []string{w}
	for _, p := range arPrefixes {
		if strings.HasPrefix(w, p) && len([]rune(w))-len([]rune(p)) >= 3 {
			forms = append(forms, strings.TrimPrefix(w, p))
			break
		}
	}
	for _, f := range append([]string(nil), forms...) {
		for _, s := range arSuffixes {
			if strings.HasSuffix(f, s) && len([]rune(f))-len([]rune(s)) >= 2 {
				forms = append(forms, strings.TrimSuffix(f, s))
			}
		}
	}
	return forms
}

func hasArabic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Arabic, r) {
			return true
		}
	}
	return false
}

// NormalizeIntent returns a canonical English gloss of the programming vocabulary in an Arabic (or mixed) request.
// English words in the request are kept. Returns "" when nothing could be normalized.
func NormalizeIntent(text string) string {
	if !hasArabic(text) {
		return ""
	}
	low := StripDiacritics(strings.ToLower(text))
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		for _, w := range strings.Fields(s) {
			if !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
		}
	}
	// Multi-word phrases first; their words are consumed so parts of a phrase are not glossed again.
	for _, e := range arLexicon {
		for _, st := range e.stems {
			if strings.Contains(st, " ") && strings.Contains(low, st) {
				add(e.en)
				low = strings.ReplaceAll(low, st, " ")
			}
		}
	}
	for _, w := range strings.FieldsFunc(low, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+' && r != '#' }) {
		if !hasArabic(w) {
			if len(w) > 1 {
				add(w) // keep English technical terms (Python, REST, API, ...)
			}
			continue
		}
		forms := stripArabic(w)
	lex:
		for _, e := range arLexicon {
			for _, st := range e.stems {
				for _, f := range forms {
					if f == st {
						add(e.en)
						break lex
					}
				}
			}
		}
	}
	return strings.Join(out, " ")
}

// termSynonyms canonicalises common programming synonyms (after plural stripping).
var termSynonyms = map[string]string{
	"string": "text", "str": "text", "sentence": "text", "characters": "character", "letter": "character", "char": "character",
	"array": "list", "arrays": "list", "sequence": "list", "items": "element", "item": "element",
	"largest": "max", "maximum": "max", "biggest": "max", "highest": "max", "smallest": "min", "minimum": "min", "lowest": "min",
	"integer": "number", "int": "number", "num": "number", "repeated": "duplicate", "duplicate": "duplicate", "distinct": "unique",
	"test": "check", "validate": "check", "verify": "check", "whether": "check", "reverses": "reverse", "reversed": "reverse",
	"sorted": "sort", "sorting": "sort", "merges": "merge", "merging": "merge", "counting": "count",
}

// KeyTerms extracts normalized content terms (lower-case, deduplicated, sorted) used to compare requests
// for important differences before reusing a remembered solution.
func KeyTerms(text string) []string {
	base := strings.ToLower(text)
	if g := NormalizeIntent(text); g != "" {
		base += " " + g
	}
	stop := map[string]bool{"a": true, "an": true, "the": true, "that": true, "which": true, "to": true, "of": true, "in": true, "for": true, "and": true, "or": true, "with": true,
		"write": true, "function": true, "code": true, "program": true, "returns": true, "return": true, "python": true, "go": true, "javascript": true, "please": true, "me": true, "it": true, "is": true, "using": true}
	set := map[string]bool{}
	for _, w := range strings.FieldsFunc(base, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if hasArabic(w) || len(w) < 3 || stop[w] {
			continue
		}
		w = strings.TrimSuffix(w, "s")
		if c, ok := termSynonyms[w]; ok {
			w = c
		}
		set[w] = true
	}
	out := make([]string, 0, len(set))
	for w := range set {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}
