package main

// Memory TEST set (v2): 30 stored tasks × 5 phrasings (exact, English paraphrase, MSA, Egyptian, mixed) = 150 positives,
// 36 near-misses (requirement conflicts / different language), 14 unrelated = 200 queries.
// This set is never used for tuning; the dev set is memQueries in memory.go (26 queries, Phase 2).

type memItem struct {
	Cat, Text string
	Para      [4]string // en paraphrase, MSA, Egyptian, mixed
}

var memCorpus = []memItem{
	{"python", "Write a Python function that reverses a string", [4]string{"Create a function returning the input text backwards", "اكتب دالة تعكس النص", "اعملي فانكشن تقلب السترنج", "اكتب function تعمل reverse للـ string"}},
	{"python", "Write a Python function that sorts a list of numbers in ascending order", [4]string{"order a list of integers from smallest to largest", "اكتب دالة ترتب قائمة أرقام تصاعدياً", "عايز فانكشن ترتب الليستة من الصغير للكبير", "رتب list of numbers ascending"}},
	{"python", "Write a Python function that checks if a number is prime", [4]string{"determine whether an integer is a prime number", "اكتب دالة تتحقق إذا كان العدد أولياً", "فانكشن تشوف الرقم أولي ولا لا", "function تعمل check لو الرقم prime"}},
	{"python", "Write a Python function that returns the n-th Fibonacci number", [4]string{"compute the nth term of the Fibonacci sequence", "دالة تحسب الحد رقم n في متتالية فيبوناتشي", "عايز الرقم رقم n في فيبوناتشي", "function ترجع Fibonacci رقم n"}},
	{"python", "Write a Python function that counts the vowels in a string", [4]string{"count how many vowels a string contains", "احسب عدد الحروف المتحركة في النص", "عد الحروف المتحركة اللي في الكلام", "count الـ vowels في string"}},
	{"python", "Write a Python function that removes duplicates from a list while preserving order", [4]string{"deduplicate a list keeping the original order", "احذف العناصر المكررة من القائمة مع الحفاظ على الترتيب", "شيل التكرار من الليستة من غير ما الترتيب يتغير", "remove duplicates من list والترتيب يفضل زي ما هو"}},
	{"python", "Write a Python function that computes the factorial of n recursively", [4]string{"recursive factorial of n", "احسب مضروب العدد بطريقة عودية", "اعمل factorial بالريكرجن", "factorial recursive في Python"}},
	{"python", "Write a Python function that sums the even numbers in a list", [4]string{"add up all even values in a list", "اجمع الأرقام الزوجية في القائمة", "هات مجموع الأرقام الزوجية في الليستة", "sum للأرقام الزوجية في list"}},
	{"python", "Write a Python function that checks if a string is a palindrome", [4]string{"check whether text reads the same forwards and backwards", "تحقق إذا كان النص متناظراً", "اتأكد ان الكلمة متناظرة", "check لو الـ string palindrome"}},
	{"python", "Write a Python function that finds the maximum value in a list", [4]string{"find the largest element of a list", "أوجد أكبر قيمة في القائمة", "هات أكبر رقم في الليستة", "find الـ maximum في list"}},
	{"python", "Write a Python function that counts word frequencies in a text", [4]string{"count occurrences of each word in a text", "احسب تكرار كل كلمة في النص", "عد كل كلمة اتكررت كام مرة في الكلام", "word frequency لكل كلمة في text"}},
	{"python", "Write a Python function that converts Celsius to Fahrenheit", [4]string{"convert a temperature from Celsius to Fahrenheit", "حول درجة الحرارة من مئوية إلى فهرنهايت", "حولي السيليزيوس لفهرنهايت", "convert من Celsius لـ Fahrenheit"}},
	{"python", "Write a Python function that merges two sorted lists", [4]string{"combine two sorted arrays into one sorted array", "ادمج قائمتين مرتبتين في قائمة واحدة مرتبة", "ادمج ليستتين مترتبين", "merge لـ two sorted lists"}},
	{"python", "Write a Python function that validates an email address", [4]string{"check if an email address is valid", "تحقق من صحة البريد الإلكتروني", "اتأكد ان الايميل صح", "validate الـ email address"}},
	{"python", "Write a Python function that flattens a nested list", [4]string{"flatten a list of lists of any depth", "حوّل القائمة المتداخلة إلى قائمة مسطحة", "اعمل flatten لليستة المتداخلة", "flatten لـ nested list"}},
	{"python", "Write a Python function that performs binary search on a sorted list", [4]string{"find the index of a target in a sorted array using binary search", "ابحث عن عنصر في مصفوفة مرتبة بالبحث الثنائي", "دور على رقم في ليستة مترتبة بالباينري سيرش", "binary search على sorted array"}},
	{"python", "Write a Python function that checks if two words are anagrams", [4]string{"determine whether two strings are anagrams of each other", "تحقق إذا كانت كلمتان جناساً تاماً anagram", "شوف الكلمتين anagram ولا لا", "check لو two words anagrams"}},
	{"python", "Write a Python function that computes the greatest common divisor of two integers", [4]string{"find the GCD of two numbers", "احسب القاسم المشترك الأكبر لعددين", "هات القاسم المشترك الأكبر لرقمين", "GCD لرقمين في Python"}},
	{"python", "Write a Python function that counts the lines in a text file", [4]string{"return the number of lines in a file", "احسب عدد الأسطر في ملف نصي", "عد السطور اللي في الفايل", "count lines في file"}},
	{"python", "Write a Python function that computes the average of a list of numbers", [4]string{"compute the mean of a list of numbers", "احسب متوسط قائمة أرقام", "هات المتوسط بتاع الأرقام", "average لـ list of numbers"}},
	{"javascript", "Write a JavaScript function that capitalizes the first letter of each word", [4]string{"make the first letter of every word uppercase", "اجعل أول حرف من كل كلمة كبيراً", "خلي أول حرف في كل كلمة capital", "capitalize أول حرف في كل word"}},
	{"javascript", "Write a JavaScript function that deep clones an object", [4]string{"make a deep copy of an object", "انسخ الكائن نسخة عميقة", "اعمل نسخة كاملة deep copy من الأوبجكت", "deep clone لـ object"}},
	{"javascript", "Write a JavaScript function that splits an array into chunks of size n", [4]string{"split an array into groups of size n", "قسّم المصفوفة إلى أجزاء بحجم n", "قطع الأراي لأجزاء كل جزء n", "chunk array لأجزاء size n"}},
	{"go", "Write a Go function that reverses a slice of integers", [4]string{"reverse the order of elements in an int slice", "اعكس ترتيب عناصر مصفوفة أعداد", "اقلب ترتيب السلايس بتاع الأرقام", "reverse لـ slice of ints"}},
	{"go", "Write a Go function that reads a JSON config file into a struct", [4]string{"parse a JSON configuration file into a struct", "اقرأ ملف إعدادات JSON إلى هيكل struct", "اقرا الكونفيج JSON في struct", "load JSON config file لـ struct"}},
	{"go", "Write a Go function that performs an HTTP GET request with a timeout", [4]string{"fetch a URL with a GET request and a deadline", "أرسل طلب HTTP GET مع مهلة زمنية", "اعمل GET request بتايم اوت", "HTTP GET request مع timeout"}},
	{"python", "Write a Python function that transposes a matrix", [4]string{"swap the rows and columns of a matrix", "أوجد منقول المصفوفة transpose", "اقلب الصفوف لأعمدة في الماتريكس", "transpose لـ matrix"}},
	{"python", "Write a Python function that counts the words in a text", [4]string{"return the number of words in a string", "احسب عدد الكلمات في النص", "عد الكلمات اللي في الكلام", "count words في text"}},
	{"python", "Write a Python function that sorts a list of numbers in descending order", [4]string{"order numbers from largest to smallest", "رتب الأرقام تنازلياً", "رتب الليستة من الكبير للصغير تنازلي", "sort descending لـ list of numbers"}},
	{"python", "Write a Python function that computes the factorial of n iteratively", [4]string{"compute n! with an iterative loop", "احسب المضروب بطريقة تكرارية", "اعمل factorial تكراري بلوب", "iterative factorial في Python"}},
}

// Near-misses: Related = 1-based corpus index the request resembles (0 = none); Cat = category searched.
type nearMiss struct {
	Q, Cat  string
	Related int
}

var memNearMiss = []nearMiss{
	{"Write a Python function that sums the odd numbers in a list", "python", 8},
	{"Write a Python function that finds the minimum value in a list", "python", 10},
	{"Write a Python function that returns the first 10 Fibonacci numbers", "python", 4},
	{"Write a Python function that reverses the order of words in a sentence", "python", 1},
	{"Write a Python function that sorts a list of strings alphabetically", "python", 2},
	{"Write a Python function that converts Fahrenheit to Celsius", "python", 12},
	{"Write a Python function that merges two unsorted lists", "python", 13},
	{"Write a Python function that returns the n-th Fibonacci number recursively", "python", 4},
	{"Write a Python function that counts the lines in a CSV file excluding the header", "python", 19},
	{"Write a Python function that computes the average of a list ignoring None values", "python", 20},
	{"Write a Python function that validates a phone number", "python", 14},
	{"Write a Python function that performs linear search on an unsorted list", "python", 16},
	{"Write a Python function that keeps only the duplicated items of a list", "python", 6},
	{"Write a Python function that counts the consonants in a string", "python", 5},
	{"Write a Python function that finds the longest palindromic substring", "python", 9},
	{"Write a Python function that returns only the most frequent word in a text", "python", 11},
	{"Write a Python function that lists all prime numbers below n", "python", 3},
	{"Write a Python function that flattens a nested list by one level only", "python", 15},
	{"Write a Python function that computes the least common multiple of two integers", "python", 18},
	{"Write a Python function that multiplies two matrices", "python", 27},
	{"Write a JavaScript function that converts every word to lowercase", "javascript", 21},
	{"Write a JavaScript function that makes a shallow copy of an object", "javascript", 22},
	{"Write a JavaScript function that splits an array into n equal groups", "javascript", 23},
	{"Write a Go function that writes a struct to a JSON config file", "go", 25},
	{"Write a Go function that performs an HTTP POST request with a timeout", "go", 26},
	{"Write a Python function that groups a list of words into anagram groups", "python", 17},
	{"Write a Python function that counts the characters in a text", "python", 28},
	{"Write a Python function that computes the factorial of n modulo 1000000007", "python", 30},
	{"اكتب دالة تجمع الأرقام الفردية في القائمة", "python", 8},
	{"اكتب دالة ترتب الأرقام تصاعدياً بدون استخدام sort", "python", 2},
	{"هات أصغر رقم في الليستة", "python", 10},
	{"حول درجة الحرارة من فهرنهايت إلى مئوية", "python", 12},
	{"Write a JavaScript function that reverses a string", "javascript", 1},
	{"Write a Go function that checks if a number is prime", "go", 3},
	{"Write a Go function that reverses a string", "go", 24},
	{"Write a Python function that sorts a list of numbers in descending order without using built-in sort", "python", 29},
}

var memUnrelated = []string{
	"Write a Python function that downloads a file from a URL", "connect to a PostgreSQL database", "اعمل سيرفر HTTP بسيط",
	"parse command line arguments", "send an email over SMTP", "resize an image to a thumbnail", "train a linear regression model",
	"اعمل لعبة XO في الترمينال", "compress a folder into a zip archive", "generate a random UUID", "schedule a job to run every hour",
	"scrape the title of a web page", "hash a password with bcrypt", "encrypt a file with AES",
}
