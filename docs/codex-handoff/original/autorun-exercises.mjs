import {chooseSupportBranch} from './autorun-support-branch.mjs';
import {webReference} from './autorun-web-reference.mjs';
import {localSolution,validPython,memoryKey,readSuccess,rememberSuccess} from './autorun-local-model.mjs';
import {planPrintExercise,deriveSourceEdit,planArithmeticExercise,planExplicitVariableAccumulation,planVisibleCommentAndPrint} from './autorun-code-plan.mjs';
import {appendFile,mkdir,writeFile} from 'node:fs/promises';
import {createHash} from 'node:crypto';

const submitted=new Set();

// Training UI only: exact source-copy exercises and uniquely supported choices.
// Never access expected-answer fields, app internals or private platform APIs.
export async function solveTrainingExercise(page,api,checkpoint){
 const tries=page.locator('[data-test-id^="lecture-try-"]');
 for(let i=0;i<await tries.count();i++){
  const exercise=tries.nth(i);const instruction=await exercise.innerText();
  // QUREO also uses visible fill-in-the-code blanks. Support only the narrow,
  // auditable case where every blank is the same operator explicitly printed in
  // the lesson's own source example; never infer hidden expected answers.
  const blanks=exercise.locator('input[type="text"]:enabled');
  if(await blanks.count()){
   const source=await exercise.locator('pre').first().innerText().catch(()=>'');
   const pluses=source.match(/\+/g)??[];
   const key=page.url()+'/'+await exercise.getAttribute('data-test-id')+'/visible-plus-blanks';
   const run=exercise.getByRole('button',{name:'تشغيل الكود',exact:true});
   if(/أدخل البرنامج نفسه|أدخل البرنامج.*كما/.test(instruction)&&pluses.length>0&&pluses.length===await blanks.count()&&await run.count()&&await run.isEnabled()&&!submitted.has(key)){
    await checkpoint();submitted.add(key);
    for(let n=0;n<pluses.length;n++)await blanks.nth(n).fill('+');
    await checkpoint();await run.evaluate(e=>{if(e.disabled||!e.checkVisibility())throw Error('Run button unavailable');e.click();});
    await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'visible_source_operator_fill',source_code:source,filled:'+ ',evidence:instruction,outcome:'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
    return true;
   }
   // One blank may represent a larger expression. Obtain its visible text
   // context from the rendered editor and subtract it from an exact visible
   // reference line. If either side does not match uniquely, leave it alone.
   if(await blanks.count()===1&&await run.count()&&await run.isEnabled()){
    const exactSource=source.trim();
    const emptyLine=await blanks.first().evaluate(input=>!input.closest('.ace_line')?.innerText.trim());
    const wholeLineKey=page.url()+'/'+await exercise.getAttribute('data-test-id')+'/visible-single-line-fill';
    if(exactSource&&exactSource.split(/\r?\n/).length===1&&emptyLine&&!submitted.has(wholeLineKey)){
     await checkpoint();submitted.add(wholeLineKey);await blanks.first().fill(exactSource);
     await checkpoint();await run.evaluate(e=>{if(e.disabled||!e.checkVisibility())throw Error('Run button unavailable');e.click();});
     await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'visible_reference_whole_line_fill',source_code:exactSource,evidence:instruction,outcome:'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
     return true;
    }
    const fill=await blanks.first().evaluate((input,source)=>{
     const line=input.closest('.ace_line');if(!line)return null;
     const beforeRange=document.createRange();beforeRange.selectNodeContents(line);beforeRange.setEndBefore(input);
     const afterRange=document.createRange();afterRange.selectNodeContents(line);afterRange.setStartAfter(input);
     const compact=s=>s.replace(/\s+/g,'');const before=compact(beforeRange.toString()),after=compact(afterRange.toString());
     if(!before||!after)return null;
     const candidates=String(source).split(/\r?\n/).map(s=>s.trim()).filter(Boolean).filter(line=>{
      const v=compact(line);return v.startsWith(before)&&v.endsWith(after)&&v.length>before.length+after.length;
     });
     if(candidates.length!==1)return null;
     const v=compact(candidates[0]);return v.slice(before.length,v.length-after.length);
    },source);
    const genericKey=page.url()+'/'+await exercise.getAttribute('data-test-id')+'/visible-single-blank';
    if(fill&&!submitted.has(genericKey)){
     await checkpoint();submitted.add(genericKey);await blanks.first().fill(fill);
     await checkpoint();await run.evaluate(e=>{if(e.disabled||!e.checkVisibility())throw Error('Run button unavailable');e.click();});
     await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'visible_reference_single_blank',source_code:source,filled:fill,evidence:instruction,outcome:'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
     return true;
    }
    // A visible instruction can explicitly require concatenating a displayed
    // arithmetic result into text.  Support the single blank only when the
    // multiplication itself is written in that instruction; do not guess.
    const arithmetic=instruction.split('تلميحات')[0].match(/(?:يحسب|احسب|حساب)[^0-9]{0,80}(\d+)\s*[x×*]\s*(\d+)/i);
    const arithmeticKey=page.url()+'/'+await exercise.getAttribute('data-test-id')+'/visible-arithmetic-text-blank';
    if(arithmetic&&!submitted.has(arithmeticKey)){
     const code='+ str('+arithmetic[1]+' * '+arithmetic[2]+') +';
     await checkpoint();submitted.add(arithmeticKey);await blanks.first().fill(code);
     await checkpoint();await run.evaluate(e=>{if(e.disabled||!e.checkVisibility())throw Error('Run button unavailable');e.click();});
     await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'visible_instruction_arithmetic_text_blank',source_code:source,filled:code,evidence:instruction,outcome:'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
     return true;
    }
   }
  }
  const run=exercise.getByRole('button',{name:'تشغيل الكود',exact:true});
  if(!await run.count())continue;
  if((instruction.includes('ابحث عن الأخطاء في البرنامج')&&instruction.includes('فاضغط على'))||/(?:دون|من دون)\s+(?:تعديل|تغيير) البرنامج/.test(instruction)){
   if(instruction.includes('تمت طباعة'))continue;
   if(!await run.isEnabled())continue;
   const key=page.url()+'/'+await exercise.getAttribute('data-test-id')+'/run_existing';
   if(submitted.has(key))continue;
   await checkpoint();submitted.add(key);
   const sourceCode=await exercise.locator('.ace_text-layer').innerText().catch(()=>'');
   await run.evaluate(e=>{if(e.disabled||!e.checkVisibility())throw Error('Run unavailable');e.click();});
   await new Promise(r=>setTimeout(r,1200));
   await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'run_existing_source_to_observe_error',source_code:sourceCode,evidence:instruction,outcome:'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
   return true;
  }
  const input=exercise.locator('textarea.ace_text-input');
  if(!await input.count()||await input.first().isDisabled()||!await run.isEnabled())continue;
  const snippets=await exercise.locator('pre').evaluateAll(nodes=>nodes.filter(n=>n.checkVisibility()&&n.closest('pre')===n).map(n=>n.textContent).filter(Boolean));
  let kind='exact_source_copy',references=[],code,solutionKey=null,providerMetadata=null;
  const currentCode=await exercise.locator('.ace_text-layer').innerText().catch(()=>'');
  code=deriveSourceEdit(instruction,snippets,currentCode);
  // Prefer an exact, fully visible set of variable-assignment instructions
  // before asking a model or applying a more generic example pattern.
  if(!code)code=planExplicitVariableAccumulation(instruction);
  if(!code)code=planVisibleCommentAndPrint(instruction);
  if(!code) {
   const stored=(await api('/api/lessons?limit=500')).lessons;
   const taught=stored.filter(lesson=>lesson.code);
   code=planPrintExercise(instruction,taught.map(lesson=>lesson.code).join('\n'));
   // QUREO renders some curriculum examples inside a visible Ace code view rather
   // than a <pre>. Read only the user-visible lesson text as evidence; do not use
   // application state, network payloads, or hidden expected-answer fields.
   const renderedLesson=await page.locator('main').innerText();
   const visibleExamples=[...await page.locator('main pre').evaluateAll(nodes=>nodes.filter(n=>n.checkVisibility()&&!n.closest('.ace_editor')).map(n=>n.textContent).filter(text=>/\bprint\s*\(/.test(text))),renderedLesson].filter(text=>/\bprint\s*\(/.test(text));
   let arithmeticEvidence=null;
   if(!code){
    code=planArithmeticExercise(instruction,[...taught.map(l=>l.code),...visibleExamples].join('\n'));
    if(code){const passage=visibleExamples.join('\n\n');const hash=createHash('sha256').update(passage).digest('hex');arithmeticEvidence={origin:'observed_curriculum_excerpt',source_url:page.url(),passage,content_hash:hash,extracted_at:new Date().toISOString(),complete_lesson:false};await mkdir('data/autorun/observed-sources',{recursive:true,mode:0o700});await writeFile('data/autorun/observed-sources/'+hash+'.json',JSON.stringify(arithmeticEvidence,null,2),{mode:0o600});}
   }
   if(code){kind='source_pattern_application';references=taught.filter(lesson=>/\bprint\s*\(/.test(lesson.code)).map(lesson=>({lesson_id:lesson.id,source_url:lesson.source_url,content_hash:lesson.content_hash,code:lesson.code}));if(arithmeticEvidence)references.push(arithmeticEvidence);}
   else {
    solutionKey=memoryKey(instruction,stored);
    const remembered=await readSuccess(solutionKey);
    const local=remembered??await localSolution(instruction,stored.filter(s=>s.code).slice(-2));
    if(local&&await validPython(local.code)){
     code=local.code;kind=remembered?'verified_solution_memory':'ollama_source_grounded_code';providerMetadata=local;
     references=stored.filter(s=>local.source_ids.includes(s.id)).map(s=>({lesson_id:s.id,source_url:s.source_url,content_hash:s.content_hash}));
    }
   }
   if(!code&&(await api('/api/status')).ai_enabled){
    const generated=await api('/api/ask',{question:'اكتب حل تمرين Python التالي بتطبيق القواعد والأمثلة من الدروس المحفوظة فقط على النصوص المطلوبة. أرجع كود الحل داخل كتلة واحدة ```python``` واذكر مصدر القاعدة. تعليمات التمرين الحالية: '+instruction.slice(0,4500)});
    const blocks=[...String(generated.answer??'').matchAll(/```(?:python|py)?\s*\n([\s\S]*?)```/g)];
    if(generated.grounded&&generated.references?.length&&blocks.length===1){code=blocks[0][1].trim();kind='source_grounded_generated_code';references=generated.references;}
   }
   if(!code){
    const external=await webReference(instruction);
    if(external){
     const sources=[...stored.filter(s=>s.code).slice(-1),external];const researched=await localSolution(instruction,sources);
     if(researched&&await validPython(researched.code)){code=researched.code;kind='external_reference_assisted_code';providerMetadata=researched;solutionKey=null;references=sources.filter(s=>researched.source_ids.includes(s.id)).map(s=>({lesson_id:s.id>0?s.id:undefined,source_url:s.source_url,content_hash:s.content_hash,origin:s.origin??'stored_curriculum',curriculum_evidence:s.id>0}));}
    }
   }
  }
  if(!code||code.length>8000||!await validPython(code))continue;
  const attemptKey=page.url()+'/'+await exercise.getAttribute('data-test-id')+'/'+code;if(submitted.has(attemptKey))continue;
  await checkpoint();submitted.add(attemptKey);
  // Ace keeps its textarea as a hidden keyboard sink.  Focus the rendered editor
  // instead of the textarea itself; this is the same visible interaction a learner
  // performs and works after the editor is mounted/re-rendered by QUREO.
  const editor=exercise.locator('.ace_editor');
  if(!await editor.count())throw Error('محرر الكود الظاهر غير متاح');
  await editor.first().click({position:{x:45,y:21}});
  await page.keyboard.press(process.platform==='darwin'?'Meta+A':'Control+A');
  await page.keyboard.type(code,{delay:20});
  await checkpoint();await run.evaluate(e=>{if(e.disabled||!e.checkVisibility())throw Error('Run button unavailable');e.click();});
  await run.waitFor({state:'attached',timeout:5000});
  const feedbackStart=performance.now();
  while(performance.now()-feedbackStart<5000){if(await run.isDisabled())break;await new Promise(r=>setTimeout(r,150));}
  const confirmed=await run.isDisabled()&&await input.first().getAttribute('readonly')!==null&&await exercise.getByRole('button',{name:'أعد المحاولة',exact:true}).count()>0;
  if(solutionKey&&confirmed)await rememberSuccess(solutionKey,{code,source_ids:references.map(r=>r.lesson_id),provider:providerMetadata?.provider??'gemini'}, {source_url:page.url(),exercise_id:await exercise.getAttribute('data-test-id'),feedback:(await exercise.innerText()).slice(-1500)});
  await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind,source_code:code,evidence:instruction,references,provider_metadata:providerMetadata,outcome:confirmed?'platform_run_disabled_after_submission':'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
  return true;
 }
 const groups=page.locator('[data-test-id]').filter({has:page.locator('input[type="radio"]:enabled')});
 // Nested containers can repeat the same question; use the smallest first.
 if(await groups.count()){
  // Earlier answered surveys can remain in the DOM. The last enabled survey is
  // the currently rendered question; do not re-select an already locked one.
  const group=groups.last();
  const options=await group.locator('input[type="radio"]:enabled').evaluateAll(nodes=>nodes.map(n=>({id:n.id,label:n.getAttribute("label")})));
  if(options.length<2||options.some(o=>!o.label))return false;
  const question=await group.innerText();
  // Direct visible curriculum rule: quoted print content is a string; a print
  // expression without quotes is numeric. This avoids a provider call for the
  // elementary data-type check while remaining entirely source-grounded.
  const program=question.match(/print\(([^\n)]*)\)/)?.[1]?.trim()??'';
  const localChoice=program&&(/^['"]/.test(program)
   ?options.filter(o=>/سلسلة|نص/.test(o.label))
   :options.filter(o=>/رقمي|عدد/.test(o.label)));
  if(localChoice.length===1){
   const chosen=localChoice[0];const attemptKey=page.url()+'/'+chosen.id;if(submitted.has(attemptKey))return false;submitted.add(attemptKey);
   await checkpoint();await group.locator('label').evaluateAll((labels,id)=>{const label=labels.find(l=>l.htmlFor===id);const input=document.getElementById(id);if(!label||!label.checkVisibility()||!input||input.disabled)throw Error('Option unavailable');label.click();},chosen.id);
   const next=group.getByRole('button',{name:'التالي',exact:true});if(await next.count()&&await next.isEnabled()){await checkpoint();await next.evaluate(e=>{if(e.disabled)throw Error('Next disabled');e.click();});}
   await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'visible_data_type_rule_choice',question,chosen:chosen.label,evidence:'Quoted print content is explicitly taught as string; unquoted expression as numeric',outcome:'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
   return true;
  }
  // This is a course-support branch, not a knowledge or mastery question.
  const support=chooseSupportBranch(question,options);
  if(support){
   await checkpoint();
   await group.locator('label').evaluateAll((labels,id)=>{const label=labels.find(l=>l.htmlFor===id);const input=document.getElementById(id);if(!label||!label.checkVisibility()||!input||input.disabled)throw Error('Support option unavailable');label.click();},support.id);
   const next=group.getByRole('button',{name:'التالي',exact:true});
   if(await next.count()&&await next.isEnabled()){await checkpoint();await next.evaluate(e=>{if(e.disabled)throw Error('Next disabled');e.click();});}
   await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'course_support_branch',question,chosen:support.label,meaning:'Request the additional-help branch; not an assertion about the human learner feelings or mastery',human_mastery:false})+'\n',{mode:0o600});
   return true;
  }
  const status=await api('/api/status');if(!status.ai_enabled)return false;
  const answer=await api('/api/ask',{question:'أجب بالاختيار الصحيح كما هو مكتوب وفسّره من مقاطع الدروس المحفوظة فقط. '+question});
  const matching=options.filter(o=>answer.answer?.includes(o.label));
  if(!answer.grounded||matching.length!==1||!answer.references?.some(ref=>ref.passage?.includes(matching[0].label)))return false;
  await checkpoint();const chosen=matching[0];const attemptKey=page.url()+'/'+chosen.id;if(submitted.has(attemptKey))return false;submitted.add(attemptKey);
  await group.locator('label').evaluateAll((labels,id)=>{const label=labels.find(l=>l.htmlFor===id);if(!label||!label.checkVisibility())throw Error('Option unavailable');const input=document.getElementById(id);if(!input||input.disabled)throw Error('Option disabled');label.click();},chosen.id);
  const next=group.getByRole('button',{name:'التالي',exact:true});
  if(await next.count()&&await next.isEnabled()){await checkpoint();await next.evaluate(e=>{if(e.disabled)throw Error('Next disabled');e.click();});}
  await appendFile('data/autorun/automated-attempts.jsonl',JSON.stringify({at:new Date().toISOString(),source_url:page.url(),actor:'automation',kind:'source_supported_choice',question,chosen:chosen.label,references:answer.references,outcome:'submitted_not_yet_verified',human_mastery:false})+'\n',{mode:0o600});
  return true;
 }
 return false;
}
