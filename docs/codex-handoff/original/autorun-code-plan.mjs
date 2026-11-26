// Apply an actually taught print pattern to explicit quoted exercise targets.
export function planPrintExercise(instruction,sourceCode){
 if(!/\bprint\s*\(\s*["']/.test(sourceCode))return null;
 const targets=[...instruction.split('نسخ النص')[0].matchAll(/(?:اطبع|(?:تتم\s+)?طباعة)\s+["“«]([^"”»\r\n]*)["”»]/g)].map(m=>m[1]);
 if(!targets.length||targets.length>10)return null;
 return targets.map(text=>'print('+JSON.stringify(text)+')').join('\n');
}

export function deriveSourceEdit(instruction,snippets,currentCode){
 const example=snippets.find(text=>text.trim());if(!example)return null;
 if(/أدخل البرنامج نفسه|أدخل البرنامج.*كما|أدخل البرنامج التالي|عدّل البرنامج.*مطابق/.test(instruction))return example;
 const match=instruction.match(/عدّل السطر\s+(الأول|الثاني|الثالث|الرابع|الخامس|[1-9])/);
 if(match&&!example.includes('\n')){
  const ordinals={'الأول':1,'الثاني':2,'الثالث':3,'الرابع':4,'الخامس':5};const n=ordinals[match[1]]??Number(match[1]);
  const lines=currentCode.split('\n');if(!n||n>lines.length)return null;lines[n-1]=example;return lines.join('\n');
 }
 return null;
}

export function planArithmeticExercise(instruction,sourceCode){
 const taught=[...sourceCode.matchAll(/print\s*\(\s*\d+(?:\.\d+)?\s*([+\-*/%])\s*\d+(?:\.\d+)?\s*\)/g)].map(m=>m[1]);
 if(!taught.length)return null;
 const match=instruction.split('تلميحات')[0].match(/(?:يحسب|احسب|حساب)\s+["“«]?([0-9][0-9+\-*/%().\s×xX÷]{1,100})["”»]?/);
 if(!match)return null;
 // In the rendered Arabic lesson, multiplication is written as “x” while the
 // immediately preceding curriculum example explicitly teaches Python's “*”.
 const expression=match[1].trim().replace(/[×xX]/g,'*').replace(/÷/g,'/');const operators=expression.match(/[+\-*/%]/g)??[];
 if(!operators.length||operators.some(op=>!taught.includes(op))||/\*\*|\/\//.test(expression))return null;
 return 'print('+expression.replace(/\s+/g,'')+')';
}

// Build the long-form assignment syntax when the lesson visibly spells out
// every step.  Do not substitute Python's `+=` shorthand: QUREO can require
// the exact introductory form it has just taught.
export function planExplicitVariableAccumulation(instruction){
 const text=instruction.split('تلميحات')[0];
 const start=text.match(/أسند\s+(\d+)\s+إلى\s+([A-Za-z_]\w*)/);
 if(!start)return null;
 const name=start[2];
 const additions=[...text.matchAll(new RegExp(`أسند\\s+إلى\\s+${name}\\s+قيمة\\s+${name}\\s+مضافا\\s+إليها\\s+(\\d+)`,'g'))].map(m=>m[1]);
 const wantsPrint=new RegExp(`اطبع\\s+قيمة\\s+${name}`).test(text);
 if(!wantsPrint||!additions.length||additions.length>8)return null;
 return [`${name} = ${start[1]}`,...additions.map(value=>`${name} = ${name} + ${value}`),`print(${name})`].join('\n');
}

// A review exercise can explicitly ask for one displayed sentence as a comment
// plus a quoted string to print.  Both values must be present in the visible
// instruction; this never manufactures a comment or output target.
export function planVisibleCommentAndPrint(instruction){
 const text=instruction.split('تلميحات')[0];
 const comment=text.match(/(?:اجعل|ضع)\s+(?:الجملة|النص)\s+["“«]([^"”»\r\n]+)["”»]\s+تعليق/);
 const print=text.match(/اطبع\s+["“«]([^"”»\r\n]+)["”»]/);
 if(!comment||!print)return null;
 return '# '+comment[1].trim()+'\nprint('+JSON.stringify(print[1].trim())+')';
}
