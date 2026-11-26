# تسليم QUREO Intelligence Engine للـAgent الجديد

دي حزمة تسليم للمشروع بعد Phase 3، وليست مشروعًا جديدًا. الكود الحالي موجود كاملًا داخل المجلدات `cmd/` و`internal/` و`browser/` و`web/`، ومعاه migrations والاختبارات والـscripts والتقارير.

## ابدأ من هنا

1. اقرأ `AGENT_HANDOFF.md`.
2. راجع `docs/MODULE_MAP.md` لمعرفة اتصال كل Module بالتاني.
3. راجع `docs/DATABASE_REFERENCE.md` لفهم SQLite وFTS5 والـmigrations.
4. راجع `docs/DEVELOPMENT_HISTORY.md` لمراحل Phase 1 و2 و3 والمشاكل اللي اتصلحت.
5. راجع `docs/CONTINUATION_PLAN.md` و`NEXT_AGENT_PROMPT.md` قبل أي تعديل.

## حالة المشروع الحقيقية

- نواة Go وSQLite وFTS5 والـAPI والـDashboard واختباراتهم موجودين.
- الـKnowledge Graph وprovenance وcoverage والـpractice history وmastery heuristic اتضافوا في Phase 3.
- اختبارات Go وrace وvet والـbuild والـdashboard TypeScript نجحت في إعادة التحقق الخاصة بحزمة التسليم.
- Playwright موجود في package metadata والكود، لكن تثبيت الحزمة وتشغيلها فعليًا مع CDP لم يتم التحقق منه بسبب مشكلة registry في البيئة السابقة.
- QUREO الحقيقي لم يتم اختباره بجلسة مستخدم مسجلة الدخول.
- Gemini الحالي يستخدم Interactions REST، وليس Go SDK الرسمي. لم يتم إجراء طلب Live لعدم وجود API key.
- macOS Apple Silicon لم يتم اختباره على جهاز M-series حقيقي.

## قواعد ممنوع كسرها

- ممنوع إعادة بناء المشروع من الصفر أو استبدال Go core/SQLite لمجرد تغيير التصميم.
- ممنوع حذف migrations قديمة أو تعديل migration تم تطبيقها؛ أي تغيير Schema جديد يكون migration جديدة.
- ممنوع حفظ مفاتيح API أو cookies أو كلمات مرور أو browser profiles داخل الـZIP أو Git.
- ممنوع تجاوز تسجيل الدخول أو الدروس المقفولة أو قيود التقييم.
- ممنوع اعتبار Mock اختبارًا حقيقيًا أو Synthetic benchmark نتيجة إنتاجية.
- ممنوع ادعاء دعم Apple Silicon قبل اختبار Native على Mac M-series.

**أولوية الاستكمال:** تثبيت Playwright الرسمي وتشغيل CDP، ثم اختبار درس QUREO متاح فعلًا، ثم E2E، ثم نقل Gemini إلى Go SDK الرسمي بعد التحقق من توافقه، ثم اختبار Live، ثم Native macOS.
