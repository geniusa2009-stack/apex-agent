package main

// Programming benchmark dataset (v2). Hidden tests and reference solutions were written by hand,
// independently of any model output. The agent never sees Hidden or Reference.
//
// Hidden test conventions per language (see harness in programming.go):
//   python: assert statements appended to the program.
//   javascript/typescript: check(cond, msg) calls appended (check is defined by the harness).
//   go/c/cpp/dart: statements placed inside a harness main(); the agent's own main is renamed.
//   bash: shell lines appended (exit 1 on failure).
//   sql: Schema is loaded, the agent's final SELECT runs, stdout must equal Expect.

type benchTask struct {
	ID, Lang, Category, NL, Request string
	Hidden, Reference               string
	Schema, Expect                  string // sql only
}

var benchTasks = []benchTask{
	// ---------------- Python ----------------
	{ID: "py_palindrome", Lang: "python", Category: "simple", NL: "en",
		Request:   "Write a Python function is_palindrome(s) that returns True if s reads the same backwards, ignoring case and non-alphanumeric characters.",
		Hidden:    "assert is_palindrome('A man, a plan, a canal: Panama') is True\nassert is_palindrome('race a car') is False\nassert is_palindrome('') is True\nassert is_palindrome('0P') is False",
		Reference: "def is_palindrome(s):\n    t=[c.lower() for c in s if c.isalnum()]\n    return t==t[::-1]"},
	{ID: "py_second_largest", Lang: "python", Category: "edge_cases", NL: "en",
		Request:   "Write a Python function second_largest(nums) that returns the second largest DISTINCT number in the list, or None if it does not exist.",
		Hidden:    "assert second_largest([1,2,3]) == 2\nassert second_largest([5,5]) is None\nassert second_largest([7]) is None\nassert second_largest([]) is None\nassert second_largest([-1,-2]) == -2\nassert second_largest([3,3,2,2,1]) == 2",
		Reference: "def second_largest(nums):\n    u=sorted(set(nums))\n    return u[-2] if len(u)>1 else None"},
	{ID: "py_roman", Lang: "python", Category: "algorithm", NL: "en",
		Request:   "Write a Python function roman_to_int(s) that converts a valid Roman numeral string to an integer.",
		Hidden:    "assert roman_to_int('III') == 3\nassert roman_to_int('IV') == 4\nassert roman_to_int('IX') == 9\nassert roman_to_int('LVIII') == 58\nassert roman_to_int('MCMXCIV') == 1994",
		Reference: "def roman_to_int(s):\n    v={'I':1,'V':5,'X':10,'L':50,'C':100,'D':500,'M':1000}\n    t=0\n    for i,c in enumerate(s):\n        if i+1<len(s) and v[c]<v[s[i+1]]: t-=v[c]\n        else: t+=v[c]\n    return t"},
	{ID: "py_merge_intervals", Lang: "python", Category: "algorithm", NL: "en",
		Request:   "Write a Python function merge_intervals(intervals) that merges overlapping closed intervals given as [start, end] lists and returns them sorted by start. Touching intervals like [1,2] and [2,3] overlap.",
		Hidden:    "assert merge_intervals([[1,3],[2,6],[8,10],[15,18]]) == [[1,6],[8,10],[15,18]]\nassert merge_intervals([[1,4],[4,5]]) == [[1,5]]\nassert merge_intervals([]) == []\nassert merge_intervals([[5,6],[1,2]]) == [[1,2],[5,6]]\nassert merge_intervals([[1,10],[2,3]]) == [[1,10]]",
		Reference: "def merge_intervals(intervals):\n    out=[]\n    for a,b in sorted(intervals):\n        if out and a<=out[-1][1]: out[-1][1]=max(out[-1][1],b)\n        else: out.append([a,b])\n    return out"},
	{ID: "py_reverse_words", Lang: "python", Category: "simple", NL: "ar-eg",
		Request:   "اكتبلي دالة بايثون اسمها reverse_words(s) تعكس ترتيب الكلمات في الجملة (الكلمات نفسها متتعكسش) وترجع الكلمات مفصولة بمسافة واحدة",
		Hidden:    "assert reverse_words('hello world foo') == 'foo world hello'\nassert reverse_words('single') == 'single'\nassert reverse_words('  a   b ') == 'b a'",
		Reference: "def reverse_words(s):\n    return ' '.join(s.split()[::-1])"},
	{ID: "py_count_vowels", Lang: "python", Category: "simple", NL: "ar-msa",
		Request:   "اكتب دالة بايثون اسمها count_vowels(s) ترجع عدد الحروف المتحركة الإنجليزية (a, e, i, o, u) في النص بغض النظر عن حالة الأحرف",
		Hidden:    "assert count_vowels('Hello World') == 3\nassert count_vowels('') == 0\nassert count_vowels('AEIOU xyz') == 5\nassert count_vowels('rhythm') == 0",
		Reference: "def count_vowels(s):\n    return sum(c in 'aeiou' for c in s.lower())"},
	{ID: "py_chunk", Lang: "python", Category: "edge_cases", NL: "ar-eg",
		Request:   "عايز فانكشن بايثون اسمها chunk(lst, n) تقسم الليستة لأجزاء كل جزء طوله n والجزء الأخير ممكن يكون أقصر، ولو n أقل من 1 ترمي ValueError",
		Hidden:    "assert chunk([1,2,3,4,5],2) == [[1,2],[3,4],[5]]\nassert chunk([],3) == []\nassert chunk([1,2],5) == [[1,2]]\ntry:\n    chunk([1],0)\n    raise SystemExit('expected ValueError')\nexcept ValueError:\n    pass",
		Reference: "def chunk(lst,n):\n    if n<1: raise ValueError('n')\n    return [lst[i:i+n] for i in range(0,len(lst),n)]"},
	{ID: "py_average_debug", Lang: "python", Category: "debugging", NL: "en",
		Request:   "This function should return the average but crashes on empty lists; fix it so it returns 0.0 for an empty list.\n```python\ndef average(xs):\n    return sum(xs) / len(xs)\n```",
		Hidden:    "assert average([]) == 0.0\nassert average([1,2,3]) == 2.0\nassert average([-1,1]) == 0.0",
		Reference: "def average(xs):\n    return sum(xs)/len(xs) if xs else 0.0"},
	{ID: "py_max_debug", Lang: "python", Category: "debugging", NL: "ar-eg",
		Request:   "الكود ده بيطلع نتيجة غلط مع الأرقام السالبة، صلحه: المفروض يرجع أكبر رقم في الليستة\n```python\ndef max_value(xs):\n    m = 0\n    for x in xs:\n        if x > m:\n            m = x\n    return m\n```",
		Hidden:    "assert max_value([-5,-2,-9]) == -2\nassert max_value([3,1]) == 3\nassert max_value([0]) == 0",
		Reference: "def max_value(xs):\n    m=xs[0]\n    for x in xs:\n        if x>m: m=x\n    return m"},
	{ID: "py_safe_divide", Lang: "python", Category: "error_handling", NL: "ar-msa",
		Request:   "اكتب دالة بايثون اسمها safe_divide(a, b) ترجع ناتج قسمة a على b، وترجع None إذا كان b يساوي صفراً أو إذا لم يكن a أو b رقماً (int أو float)",
		Hidden:    "assert safe_divide(6,3) == 2\nassert safe_divide(1,0) is None\nassert safe_divide('6',3) is None\nassert safe_divide(1.5,0.5) == 3.0\nassert safe_divide(6,None) is None",
		Reference: "def safe_divide(a,b):\n    if not all(isinstance(x,(int,float)) and not isinstance(x,bool) for x in (a,b)) or b==0: return None\n    return a/b"},
	{ID: "py_stack", Lang: "python", Category: "data_structure", NL: "en",
		Request:   "Implement a Python class Stack with methods push(x), pop(), peek(), is_empty() and size(). pop() and peek() must raise IndexError when the stack is empty.",
		Hidden:    "s=Stack()\nassert s.is_empty() and s.size()==0\ns.push(1); s.push(2)\nassert s.peek()==2 and s.size()==2\nassert s.pop()==2 and s.pop()==1\nassert s.is_empty()\nfor f in (s.pop, s.peek):\n    try:\n        f(); raise SystemExit('expected IndexError')\n    except IndexError:\n        pass",
		Reference: "class Stack:\n    def __init__(self): self.a=[]\n    def push(self,x): self.a.append(x)\n    def pop(self):\n        if not self.a: raise IndexError('empty')\n        return self.a.pop()\n    def peek(self):\n        if not self.a: raise IndexError('empty')\n        return self.a[-1]\n    def is_empty(self): return not self.a\n    def size(self): return len(self.a)"},
	{ID: "py_refactor", Lang: "python", Category: "refactoring", NL: "en",
		Request:   "Refactor this function for readability without changing its behavior; keep the name and signature.\n```python\ndef f(l):\n    r = []\n    for i in range(len(l)):\n        if l[i] % 2 == 0:\n            if l[i] not in r:\n                r.append(l[i] * l[i])\n    return r\n```",
		Hidden:    "assert f([1,2,3,4]) == [4]\nassert f([]) == []\nassert f([2,2]) == [4,4]\nassert f([4,2,4]) == [16,4]\nassert f([3,6,9]) == [36]",
		Reference: "def f(l):\n    r=[]\n    for x in l:\n        if x%2==0 and x not in r: r.append(x*x)\n    return r"},
	{ID: "py_perf_dups", Lang: "python", Category: "performance", NL: "en",
		Request:   "Optimize this function so it runs in linear time without changing its behavior; keep the name and signature.\n```python\ndef has_duplicates(xs):\n    for i in range(len(xs)):\n        for j in range(i + 1, len(xs)):\n            if xs[i] == xs[j]:\n                return True\n    return False\n```",
		Hidden:    "import time\nassert has_duplicates([1,2,3,1]) is True\nassert has_duplicates([]) is False\nassert has_duplicates([1,2,3]) is False\nt=time.time(); assert has_duplicates(list(range(200000))) is False; assert time.time()-t < 1.0, 'too slow'",
		Reference: "def has_duplicates(xs):\n    return len(set(xs))!=len(xs)"},
	{ID: "py_multi_csv", Lang: "python", Category: "multi_function", NL: "mixed",
		Request:   "اكتب two functions في Python: parse_line(line) تقسم سطر CSV بسيط بالفاصلة وتشيل المسافات من كل قيمة، و column_sum(lines, idx) ترجع مجموع العمود رقم idx كأرقام float لكل السطور",
		Hidden:    "assert parse_line(' a , b ,c') == ['a','b','c']\nassert column_sum(['1,2','3, 4.5'],1) == 6.5\nassert column_sum([],0) == 0",
		Reference: "def parse_line(line):\n    return [x.strip() for x in line.split(',')]\ndef column_sum(lines,idx):\n    return sum(float(parse_line(l)[idx]) for l in lines)"},
	// ---------------- JavaScript ----------------
	{ID: "js_fizzbuzz", Lang: "javascript", Category: "simple", NL: "en",
		Request:   "Write a JavaScript function fizzbuzz(n) that returns an array of strings from 1 to n where multiples of 3 are 'Fizz', multiples of 5 are 'Buzz', multiples of both are 'FizzBuzz', and other numbers are their decimal string.",
		Hidden:    "check(JSON.stringify(fizzbuzz(5))===JSON.stringify(['1','2','Fizz','4','Buzz']),'n=5')\ncheck(fizzbuzz(15)[14]==='FizzBuzz','15')\ncheck(fizzbuzz(0).length===0,'empty')",
		Reference: "function fizzbuzz(n){const r=[];for(let i=1;i<=n;i++)r.push(i%15===0?'FizzBuzz':i%3===0?'Fizz':i%5===0?'Buzz':String(i));return r}"},
	{ID: "js_unique", Lang: "javascript", Category: "edge_cases", NL: "mixed",
		Request:   "اكتب function في JavaScript اسمها unique(arr) ترجع array جديدة فيها العناصر من غير تكرار مع الحفاظ على الترتيب الأصلي",
		Hidden:    "check(JSON.stringify(unique([3,1,3,2,1]))==='[3,1,2]','order')\ncheck(unique([]).length===0,'empty')\ncheck(JSON.stringify(unique(['a','a']))==='[\"a\"]','strings')",
		Reference: "function unique(arr){return [...new Set(arr)]}"},
	{ID: "js_capitalize", Lang: "javascript", Category: "simple", NL: "ar-eg",
		Request:   "اعملي فانكشن جافاسكربت اسمها capitalizeWords(s) تخلي أول حرف من كل كلمة capital والباقي زي ما هو، والكلمات مفصولة بمسافات",
		Hidden:    "check(capitalizeWords('hello world')==='Hello World','basic')\ncheck(capitalizeWords('')==='','empty')\ncheck(capitalizeWords('a bC')==='A BC','keep rest')",
		Reference: "function capitalizeWords(s){return s.split(' ').map(w=>w?w[0].toUpperCase()+w.slice(1):w).join(' ')}"},
	{ID: "js_binary_search", Lang: "javascript", Category: "algorithm", NL: "en",
		Request:   "Write a JavaScript function binarySearch(arr, target) that returns the index of target in the ascending sorted array arr, or -1 if it is not present.",
		Hidden:    "check(binarySearch([1,3,5,7,9],7)===3,'found')\ncheck(binarySearch([1,3,5],4)===-1,'missing')\ncheck(binarySearch([],1)===-1,'empty')\ncheck(binarySearch([2],2)===0,'single')",
		Reference: "function binarySearch(a,t){let l=0,h=a.length-1;while(l<=h){const m=(l+h)>>1;if(a[m]===t)return m;if(a[m]<t)l=m+1;else h=m-1}return -1}"},
	// ---------------- TypeScript ----------------
	{ID: "ts_group_by", Lang: "typescript", Category: "data_structure", NL: "en",
		Request:   "Write a TypeScript function groupBy<T>(items: T[], key: (item: T) => string): Record<string, T[]> that groups items by the key function, preserving order within each group.",
		Hidden:    "const g = groupBy([1,2,3,4], (n: number) => n % 2 ? 'odd' : 'even');\ncheck(JSON.stringify(g.odd)==='[1,3]' && JSON.stringify(g.even)==='[2,4]','groups')\ncheck(Object.keys(groupBy([], (x: number) => 'a')).length===0,'empty')",
		Reference: ""},
	{ID: "ts_email", Lang: "typescript", Category: "error_handling", NL: "ar-msa",
		Request:   "اكتب دالة TypeScript اسمها isValidEmail(s: string): boolean ترجع true فقط إذا كان النص يحتوي على علامة @ واحدة بالضبط، وجزء قبلها غير فارغ، وبعدها نطاق يحتوي على نقطة ليست في البداية أو النهاية",
		Hidden:    "check(isValidEmail('a@b.com')===true,'ok')\ncheck(isValidEmail('a@@b.com')===false,'double @')\ncheck(isValidEmail('@b.com')===false,'empty local')\ncheck(isValidEmail('a@b')===false,'no dot')\ncheck(isValidEmail('a@.com')===false,'leading dot')\ncheck(isValidEmail('a@b.')===false,'trailing dot')",
		Reference: ""},
	// ---------------- Go ----------------
	{ID: "go_reverse", Lang: "go", Category: "edge_cases", NL: "en",
		Request: "Write a Go function Reverse(s string) string that reverses a string correctly for Unicode (reverse runes, not bytes).",
		Hidden:  "if Reverse(\"abc\") != \"cba\" { panic(\"HIDDEN FAIL ascii\") }\nif Reverse(\"\") != \"\" { panic(\"HIDDEN FAIL empty\") }\nif Reverse(\"héllo\") != \"olléh\" { panic(\"HIDDEN FAIL unicode\") }\nif Reverse(\"مرحبا\") != \"ابحرم\" { panic(\"HIDDEN FAIL arabic\") }"},
	{ID: "go_fib", Lang: "go", Category: "algorithm", NL: "ar-msa",
		Request: "اكتب دالة Go اسمها Fib(n int) int ترجع العدد رقم n في متتالية فيبوناتشي بطريقة تكرارية (iterative) حيث Fib(0)=0 و Fib(1)=1",
		Hidden:  "if Fib(0) != 0 || Fib(1) != 1 || Fib(2) != 1 { panic(\"HIDDEN FAIL base\") }\nif Fib(10) != 55 { panic(\"HIDDEN FAIL 10\") }\nif Fib(50) != 12586269025 { panic(\"HIDDEN FAIL 50\") }"},
	{ID: "go_wordcount", Lang: "go", Category: "multi_function", NL: "en",
		Request: "Write a Go function WordCount(s string) map[string]int that counts words separated by whitespace, case-insensitively (use lowercase keys).",
		Hidden:  "m := WordCount(\"Go go  GO stop\")\nif m[\"go\"] != 3 || m[\"stop\"] != 1 || len(m) != 2 { panic(\"HIDDEN FAIL counts\") }\nif len(WordCount(\"   \")) != 0 { panic(\"HIDDEN FAIL empty\") }"},
	// ---------------- C ----------------
	{ID: "c_leap", Lang: "c", Category: "simple", NL: "en",
		Request: "Write a C function int is_leap_year(int year) that returns 1 for Gregorian leap years and 0 otherwise.",
		Hidden:  "if (is_leap_year(2000)!=1 || is_leap_year(1900)!=0 || is_leap_year(2024)!=1 || is_leap_year(2023)!=0) { puts(\"HIDDEN FAIL\"); return 1; }"},
	{ID: "c_gcd", Lang: "c", Category: "algorithm", NL: "ar-eg",
		Request: "اكتبلي دالة C اسمها gcd(int a, int b) ترجع القاسم المشترك الأكبر لرقمين موجبين أو صفر، و gcd(0,0) ترجع 0",
		Hidden:  "if (gcd(12,18)!=6 || gcd(7,13)!=1 || gcd(0,5)!=5 || gcd(0,0)!=0) { puts(\"HIDDEN FAIL\"); return 1; }"},
	// ---------------- C++ ----------------
	{ID: "cpp_kadane", Lang: "cpp", Category: "algorithm", NL: "en",
		Request: "Write a C++ function long long maxSubarraySum(const std::vector<int>& v) that returns the maximum sum of a non-empty contiguous subarray.",
		Hidden:  "if (maxSubarraySum({-2,1,-3,4,-1,2,1,-5,4})!=6 || maxSubarraySum({-3,-1,-2})!=-1 || maxSubarraySum({5})!=5) { puts(\"HIDDEN FAIL\"); return 1; }"},
	{ID: "cpp_count_bits", Lang: "cpp", Category: "simple", NL: "mixed",
		Request: "اكتب function في C++ اسمها countBits(unsigned int x) ترجع عدد الـ bits اللي قيمتها 1",
		Hidden:  "if (countBits(0)!=0 || countBits(7)!=3 || countBits(0xFFFFFFFFu)!=32) { puts(\"HIDDEN FAIL\"); return 1; }"},
	// ---------------- Dart ----------------
	{ID: "dart_factorial", Lang: "dart", Category: "simple", NL: "ar-msa",
		Request: "اكتب دالة Dart اسمها factorial(int n) ترجع مضروب العدد n وترمي ArgumentError إذا كان n سالباً",
		Hidden:  "if (factorial(0) != 1 || factorial(5) != 120 || factorial(10) != 3628800) throw 'HIDDEN FAIL values';\nvar threw = false;\ntry { factorial(-1); } on ArgumentError { threw = true; }\nif (!threw) throw 'HIDDEN FAIL negative';"},
	// ---------------- SQL ----------------
	{ID: "sql_top_earners", Lang: "sql", Category: "data", NL: "en",
		Request: "Write a SQLite query on table employees(id INTEGER, name TEXT, dept TEXT, salary INTEGER) that returns the name and salary of the 2 highest-paid employees in the 'eng' department, highest first.",
		Schema:  "CREATE TABLE employees(id INTEGER, name TEXT, dept TEXT, salary INTEGER);\nINSERT INTO employees VALUES (1,'Ann','eng',120),(2,'Bob','eng',150),(3,'Cy','ops',200),(4,'Di','eng',90),(5,'Ed','eng',130);",
		Expect:  "Bob | 150\nEd | 130"},
	// ---------------- Bash ----------------
	{ID: "bash_sum_args", Lang: "bash", Category: "simple", NL: "ar-eg",
		Request: "اكتبلي function في bash اسمها sum_args بتطبع مجموع كل الأرقام الصحيحة اللي بتتبعتلها كـ arguments، ولو مفيش arguments تطبع 0",
		Hidden:  "[ \"$(sum_args 1 2 3)\" = \"6\" ] || { echo 'HIDDEN FAIL 6'; exit 1; }\n[ \"$(sum_args)\" = \"0\" ] || { echo 'HIDDEN FAIL 0'; exit 1; }\n[ \"$(sum_args -2 5)\" = \"3\" ] || { echo 'HIDDEN FAIL neg'; exit 1; }"},
}
