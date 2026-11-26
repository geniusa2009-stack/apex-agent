// CSS-hidden radio inputs can represent visible unanswered choices.
export function hasUnansweredExercise(){
 return Array.from(document.querySelectorAll('main input,main textarea,main select,main [contenteditable="true"]')).some(e=>{
  const practice=e.closest('[data-test-id^="lecture-try-"]');
  if(practice){
   const text=practice.innerText;
   const run=Array.from(practice.querySelectorAll('button')).find(b=>b.innerText.trim()==='تشغيل الكود');
   if(e.disabled)return false;
   // A read-only code view can be an intentional “run this exact lesson example”
   // step. It remains pending only while its visible Run button is enabled.
   if(e.readOnly&&run&&!run.disabled&&/(?:دون|من دون)\s+(?:تعديل|تغيير) البرنامج/.test(text)&&/تشغيل الكود/.test(text)&&!text.includes('تمت طباعة'))return true;
   if(e.disabled||e.readOnly||e.getAttribute('type')==='hidden'||e.closest('[data-test-id^="lecture-summary-check-"]'))return false;
   if((text.includes('ابحث عن الأخطاء في البرنامج')||text.includes('دون تعديل البرنامج'))&&text.includes('حدث خطأ.')&&/SyntaxError|Traceback/.test(text))return false;
   if(run?.disabled)return false;
  } else if(e.disabled||e.readOnly||e.getAttribute('type')==='hidden'||e.closest('[data-test-id^="lecture-summary-check-"]'))return false;
  return true;
 });
}
