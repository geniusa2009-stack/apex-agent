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
  pauseAll: { en: 'Pause all', ar: 'إيقاف الكل مؤقتاً' },
  resumeAll: { en: 'Resume all', ar: 'استئناف الكل' },
  disconnect: { en: 'Disconnect browser', ar: 'فصل المتصفح' },
  reconnect: { en: 'Reconnect browser', ar: 'إعادة توصيل المتصفح' },
  objective: { en: 'Objective', ar: 'الهدف' },
  duration: { en: 'Duration', ar: 'المدة' },
  retrieval: { en: 'Memory retrieval', ar: 'الاسترجاع من الذاكرة' },
  trajectory: { en: 'Browser trajectory', ar: 'مسار المتصفح' },
  resources: { en: 'Resources', ar: 'الموارد' },
  insights: { en: 'Learning insights', ar: 'رؤى التعلم' },
  history: { en: 'Task history', ar: 'سجل المهام' },
  logs: { en: 'Live execution log', ar: 'سجل التنفيذ المباشر' },
  semantic: { en: 'semantic', ar: 'دلالي' },
  enable: { en: 'Enable', ar: 'تفعيل' },
  disable: { en: 'Disable', ar: 'تعطيل' },
  failures: { en: 'Recovery', ar: 'الاستعادة' },
  waitingOn: { en: 'Waiting on', ar: 'بانتظار' },
  retrying: { en: 'Retrying', ar: 'إعادة المحاولة' },
  runningStage: { en: 'Running', ar: 'قيد التنفيذ' },
  attempt: { en: 'attempt', ar: 'محاولة' },
  workspace: { en: 'Workspace changes', ar: 'تغييرات مساحة العمل' },
  rollback: { en: 'Roll back', ar: 'تراجع' },
  rolledBack: { en: 'Rolled back', ar: 'تم التراجع' },
  confirmRollback: { en: 'Restore the files changed by this change set?', ar: 'استعادة الملفات التي غيّرتها هذه المجموعة؟' },
  deadline: { en: 'deadline', ar: 'المهلة' },
} as const;

export type Key = keyof typeof dict;
export const t = (lang: Lang, k: Key) => dict[k][lang];

const stateNames: Record<string, { en: string; ar: string }> = {
  queued: { en: 'queued', ar: 'في الانتظار' }, running: { en: 'running', ar: 'قيد التنفيذ' }, waiting: { en: 'waiting', ar: 'بانتظار' },
  retrying: { en: 'retrying', ar: 'إعادة المحاولة' }, paused: { en: 'paused', ar: 'متوقفة مؤقتاً' }, resuming: { en: 'resuming', ar: 'تستأنف' },
  completed: { en: 'completed', ar: 'مكتملة' }, failed: { en: 'failed', ar: 'فشلت' }, cancelled: { en: 'cancelled', ar: 'ملغاة' },
};
export const stateName = (lang: Lang, s: string) => stateNames[s]?.[lang] ?? s;

// Times follow the UI language, not the OS locale (an Arabic OS must not put Arabic AM/PM markers into the English UI).
export const clock = (d: string | number | Date) =>
  new Date(d).toLocaleTimeString(document.documentElement.lang === 'ar' ? 'ar-EG' : 'en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
