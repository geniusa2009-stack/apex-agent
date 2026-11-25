export type Lang = 'en' | 'ar';

const dict = {
  title: { en: 'APEX Agent', ar: 'وكيل APEX' },
  conversation: { en: 'Conversation', ar: 'المحادثة' },
  placeholder: { en: 'Ask anything — code, research, or "open https://… and click \\"…\\""', ar: 'اطلب أي شيء — كود، بحث، أو «افتح https://… ثم انقر على "…"»' },
  send: { en: 'Send', ar: 'إرسال' },
  task: { en: 'Current task', ar: 'المهمة الحالية' },
  noTask: { en: 'No task selected', ar: 'لا توجد مهمة محددة' },
  plan: { en: 'Plan', ar: 'الخطة' },
  evidence: { en: 'Decisions & evidence', ar: 'القرارات والأدلة' },
  tools: { en: 'Tool executions', ar: 'تنفيذ الأدوات' },
  browser: { en: 'Browser', ar: 'المتصفح' },
  providers: { en: 'AI providers', ar: 'مزودو الذكاء الاصطناعي' },
  metrics: { en: 'Latency', ar: 'زمن الاستجابة' },
  memory: { en: 'Memory', ar: 'الذاكرة' },
  pause: { en: 'Pause', ar: 'إيقاف مؤقت' },
  resume: { en: 'Resume', ar: 'استئناف' },
  cancel: { en: 'Cancel', ar: 'إلغاء' },
  approve: { en: 'Approve', ar: 'موافقة' },
  reject: { en: 'Reject', ar: 'رفض' },
  stopAll: { en: 'Emergency stop', ar: 'إيقاف طارئ' },
  release: { en: 'Release stop', ar: 'رفع الإيقاف' },
  connected: { en: 'connected', ar: 'متصل' },
  disconnected: { en: 'disconnected', ar: 'غير متصل' },
  provider: { en: 'Provider', ar: 'المزود' },
  search: { en: 'Search memory…', ar: 'ابحث في الذاكرة…' },
  verified: { en: 'verified', ar: 'مُتحقق' },
  unverified: { en: 'unverified', ar: 'غير مُتحقق' },
  invalidate: { en: 'Invalidate', ar: 'إبطال' },
  del: { en: 'Delete', ar: 'حذف' },
  recentTasks: { en: 'Recent tasks', ar: 'المهام الأخيرة' },
  awaiting: { en: 'Awaiting your approval', ar: 'بانتظار موافقتك' },
  errors: { en: 'Errors & recovery', ar: 'الأخطاء والاستعادة' },
  live: { en: 'live', ar: 'مباشر' },
} as const;

export type Key = keyof typeof dict;
export const t = (lang: Lang, k: Key) => dict[k][lang];
