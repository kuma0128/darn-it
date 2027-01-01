const $ = id => document.getElementById(id)
const work = $('work'), main = $('main'), dress = $('dress'), dialog = $('popup')
const esc = v => String(v ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))
const icon = name => `<svg class="icon" aria-hidden="true"><use href="#i-${name}"/></svg>`
const many = (n,word) => `${n} ${word}${n === 1 ? '' : 's'}`
const external = (href, text, cls = '') => `<a class="${cls}" href="${esc(href)}" target="_blank" rel="noreferrer">${esc(text)} ${icon('up')}</a>`
const gh = 'https://github.com/'
const proof = 'd9be09b5e6a7a32ea4153f34aff84ff8561edc39'
const appRepo = 'kuma0128/darn-it'
const messages = {
  moved:'Same file', case:'Case match', anchor:'Exact heading', filename:'Same name', memory:'Remembered',
  semantic:'Pinecone match', ambiguous:'Your call', review:'Review', unresolved:'No match'
}
let report, fix, picks, request, original = '', remember = true, lastFocus, savedPicks
function readSaved(){
  try {return JSON.parse(localStorage.getItem('darn.recent') || '[]')} catch {return []}
}
function saveRepo(repo,rev){
  const saved = readSaved().filter(x=>x.repo.toLowerCase()!==repo.toLowerCase())
  try { localStorage.setItem('darn.recent', JSON.stringify([{repo,rev},...saved].slice(0,6))) } catch {}
}
function svgMark(){
  return `<svg class="flourish" viewBox="0 0 220 27" aria-hidden="true"><path d="M3 19Q69 5 158 9T211 7Q203 4 187 15T149 22" fill="none" stroke="currentColor" stroke-width="5.2" stroke-linecap="round"/></svg>`
}
function stage(name, content){
  clearThread()
  main.className = name
  work.innerHTML = content
  dress.classList.remove('mended')
  $('holes').replaceChildren()
  $('caption').replaceChildren()
  dress.querySelector('.happy').setAttribute('aria-hidden','true')
  dress.querySelector('.sad').removeAttribute('aria-hidden')
  window.scrollTo({top:0,behavior:'instant'})
  if (name!=='landing') work.querySelector('h1')?.focus({preventScroll:true})
}
function alertBox(msg = ''){
  return `<p class="alert" role="alert" id="problem" ${msg?'':'hidden'}>${esc(msg)}</p>`
}
function tell(s){$('announce').textContent=s}
function problem(s){$('problem').hidden=false;$('problem').textContent=s}
function home(msg=''){
  request?.abort()
  report=fix=request=null
  document.title='Darn It! — A mending agent for broken Markdown links'
  const recent=readSaved()
  stage('landing',`
    <div class="eyebrow">${icon('snow')} A GitHub repair agent</div>
    <h1 tabindex="-1"><em>Holes${svgMark()}</em> in<br>your docs?</h1>
    <p class="lead">I find broken Markdown links, track down where they went, and knit you a tested Git patch.</p>
    <button class="primary demo" data-action="demo">${icon('gift')} Try Santa’s demo ${icon('arrow')}</button>
    <form id="repo-form">
      <label for="repo">Or scan a public GitHub repository</label>
      <div class="field">${icon('link')}
        <input id="repo" type="text" required spellcheck="false" autocapitalize="off" autocomplete="off" maxlength="155" placeholder="owner/repo or GitHub URL" value="${esc(original)}">
        <button type="submit">Scan ${icon('arrow')}</button>
      </div>
      ${alertBox(msg)}
    </form>
    ${recent.length?`<button class="quiet recent" data-action="recent">${icon('retry')} Recent scans (${recent.length})</button>`:''}
  `)
  $('repo-form').addEventListener('submit',e=>{
    e.preventDefault()
    original=$('repo').value.trim()
    if(!original){problem('Enter a public GitHub repository.');$('repo').focus();return}
    scan(original)
  })
  if(msg) $('repo').focus({preventScroll:true})
}

function modal(title, content){
  lastFocus=document.activeElement
  $('modal-title').textContent=title
  $('modal-content').innerHTML=content
  dialog.showModal()
  dialog.scrollTop=0
}
dialog.addEventListener('close',()=>lastFocus?.focus({preventScroll:true}))
dialog.addEventListener('click',e=>{if(e.target===dialog){
  const b=dialog.getBoundingClientRect()
  if(e.clientX<b.left||e.clientX>b.right||e.clientY<b.top||e.clientY>b.bottom)dialog.close()
}})

function help(){
  modal('How it works',`
  <p class="watch">${external('/demo.mp4','Watch the 28-second demo')}</p>
  <ol class="steps">
   <li><b>Unpack the repo.</b><p>I read a public GitHub snapshot on a Fly.io Sprite. Each broken local Markdown link makes a hole. I skip external websites and never run repository code.</p></li>
   <li><b>Find the missing piece.</b><p>I compare paths and previous file contents. For renamed sections I send public link labels, paths and headings through the Sprites Pinecone connector. Similarity narrows the search. A second model ranks the results.</p></li>
   <li><b>Make the call.</b><p>I leave ties open. You can change or skip any suggestion. Leave “Remember” checked to save a vector and opaque IDs in Pinecone for this browser and repo. You can forget them in Scan details.</p></li>
   <li><b>Try the patch.</b><p>I check the edited links, run <code>git apply --check --apply</code> on a fresh copy, and compare the output byte for byte. You get the diff. Only you can change the original repository.</p></li>
  </ol>
  <details class="fineprint"><summary>Limits &amp; privacy</summary>
  <p>Up to 24 MiB compressed, 30,000 archive entries, 400 Markdown files, 384 KiB per file and 5 MiB total text. I show at most 32 holes per pass and use semantic search on up to five. GitHub-style headings are approximated. Check meaning before applying.</p>
  <p>Recent repository names and revisions stay in this browser. The Sprite keeps a scan receipt for up to a day of active use and caches anonymous rankings for two weeks. The optional memory cookie lasts 30 days. Forget saved choices before clearing cookies to remove them from Pinecone.</p>
  </details>
  <button class="text-link" data-action="example">Scan a live example · golang/example</button>
  <p class="colophon">Built for ${external('https://fly.io/hackmas/','Fly.io Hack-mas')} · ${external(gh+appRepo,'Source code')}</p>`)
}

async function post(route,data,signal){
  const res=await fetch('/api/'+route,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data),signal})
  if(!res.ok){
    let detail
    try {detail=(await res.json()).error} catch {}
    throw new Error(detail||'The Sprite couldn’t finish this request. Please retry.')
  }
  return res
}
async function scan(repo, demo=false){
  request?.abort()
  const controller=new AbortController()
  request=controller
  report=fix=null
  stage('checking',`
    <div class="eyebrow">${icon('ball')} ${demo?'North Pole flight manual':esc(repo)}</div>
    <h1 tabindex="-1">Pulling the<br><em>thread…</em></h1>
    <div class="meter" aria-hidden="true"><i></i></div>
    <div id="steps" role="status"><p>Waking the Sprite…</p></div>
    <button class="quiet" data-action="home">${icon('x')} Cancel</button>`)
  const name=repo.replace(/^(?:https:\/\/)?github\.com\//i,'').replace(/\/$/,'').replace(/\.git$/,'')
  const previous=demo?'':readSaved().find(x=>x.repo.toLowerCase()===name.toLowerCase())?.rev||''
  try{
    const res=await post('scan',{demo,repo,previous},controller.signal)
    const reader=res.body.pipeThrough(new TextDecoderStream()).getReader()
    let buf='',out,first=true
    while(true){
      const {value,done}=await reader.read()
      if(done)break
      buf+=value
      const lines=buf.split('\n');buf=lines.pop()
      for(const line of lines){
        if(!line.trim())continue
        const event=JSON.parse(line)
        if(event.error)throw new Error(event.error)
        if(event.step&&$('steps')){
          if(first){$('steps').replaceChildren();first=false}
          const row=document.createElement('p');row.textContent=event.step;$('steps').append(row)
        }
        if(event.report)out=event.report
      }
    }
    if(controller.signal.aborted)return
    if(!out)throw new Error('The connection was interrupted. Try the scan again.')
    request=null
    report=out
    if(!demo)saveRepo(out.repo,out.rev)
    picks=out.items.map(x=>x.pick)
    remember=true
    if(out.tally.broken===0)finished()
    else review()
  }catch(e){if(!controller.signal.aborted)home(e instanceof TypeError?'The connection dropped. Try again.':e.message)}
}

function snapshot(){
  return `<div class="repo-line"><button aria-label="Back to start" class="small-back" data-action="home">${icon('back')}</button>
  <span>${esc(report.demo?'North Pole flight manual':report.repo)}</span> ${external(gh+report.repo+'/tree/'+report.rev,report.rev.slice(0,7),'revision')}</div>`
}
function source(item){
  return gh+report.repo+'/blob/'+report.rev+'/'+item.file.split('/').map(encodeURIComponent).join('/')+'#L'+item.line
}
function destination(c){
  return gh+report.repo+'/blob/'+report.rev+'/'+c.path.split('/').map(encodeURIComponent).join('/')+(c.anchor?'#'+encodeURIComponent(c.anchor):'')
}
function contextLine(item){
  if(!item.context)return ''
  return `<blockquote>${esc(item.context)}</blockquote>`
}
function holeRow(item,i,open){
  const selected=picks[i]
  const opts=item.options.map((o,j)=>`
    <div class="opt">
     <label><input type="radio" name="option-${i}" value="${j}" data-hole="${i}" ${selected===j?'checked':''}>
       <span><code>${esc(o.link)}</code>${o.score!=null?`<small>${esc(o.title)} · cosine ${(o.similarity||0).toFixed(3)} · rank ${o.score.toFixed(3)}</small>`:''}</span>
     </label>
     <a href="${esc(destination(o))}" target="_blank" rel="noreferrer" aria-label="View ${esc(o.link)} on GitHub">${icon('up')}</a>
    </div>`).join('')
  return `<details class="finding" id="hole-${i}" ${open?'open':''}>
    <summary><span class="num">${i+1}</span><span class="desc"><b>${esc(item.label)}</b><span class="path"></span></span>
     <span class="method"></span> ${icon('chevron')}</summary>
    <div class="inner">
      <p>${esc(item.why)} ${external(source(item),'Line '+item.line)}</p>
      ${contextLine(item)}
      <p class="old"><s><code>${esc(item.before)}</code></s></p>
      <div class="opts">${opts}${opts?`<label class="skip"><input name="option-${i}" data-hole="${i}" value="-1" type="radio" ${selected===-1?'checked':''}> Leave this link alone</label>`:''}</div>
    </div>
  </details>`
}

function review(){
  const n=report.tally.broken
  const first=report.items.findIndex((x,i)=>picks[i]<0&&x.options.length)
  stage('review',`
    ${snapshot()}
    <h1 tabindex="-1">I found <em>${many(n,'hole')}.</em></h1>
    <div class="overview"><span id="summary"></span><button class="quiet" data-action="trace">Scan details ${icon('up')}</button></div>
    <div class="findings">${report.items.map((x,i)=>holeRow(x,i,i===first)).join('')}</div>
    <div class="notice">${report.notice?.map(n=>`<p>${esc(n)}</p>`).join('')||''}</div>
    <div class="review-actions">
      <label id="remember-row" hidden><input type="checkbox" id="remember" ${remember?'checked':''}> Remember my choice in Pinecone</label>
      <button id="make" data-action="make" class="primary"></button>
      ${alertBox()}
    </div>`)
  work.querySelectorAll('.finding').forEach((el,i)=>{
    el.addEventListener('toggle',()=>{
      if(el.open){
        work.querySelectorAll('.finding').forEach(other=>{if(other!==el)other.open=false})
        dress.querySelectorAll('.hole').forEach((h,j)=>h.classList.toggle('hot',i===j))
      }else dress.querySelectorAll('.hole')[i]?.classList.remove('hot')
    })
  })
  work.querySelectorAll('input[data-hole]').forEach(el=>el.addEventListener('change',()=>{
    picks[+el.dataset.hole]=+el.value
    updateReview()
    if(picks.every(i=>i>=0)&&$('make').getBoundingClientRect().bottom>innerHeight-18){
      $('make').scrollIntoView({block:'nearest',behavior:matchMedia('(prefers-reduced-motion: reduce)').matches?'instant':'smooth'})
    }
    tell(picks[+el.dataset.hole]<0?'Link skipped':'Selected '+report.items[+el.dataset.hole].options[+el.value].link)
  }))
  $('remember').addEventListener('change',e=>{remember=e.target.checked})
  markers()
  updateReview()
}

function updateReview(){
  report.items.forEach((item,i)=>{
    const row=$('hole-'+i)
    const selected=picks[i]
    row.classList.toggle('pending',selected===-1)
    row.querySelector('.path').textContent=selected===-1?item.before:item.options[selected].link
    row.querySelector('.method').textContent=selected!==item.pick?(selected===-1?'Skipped':'Your pick'):messages[item.method]
    dress.querySelectorAll('.hole')[i]?.classList.toggle('picked',selected>=0)
  })
  const n=picks.filter(i=>i>=0).length, pending=report.tally.broken-n
  $('summary').textContent=`${n} selected · ${pending?pending+' left to review':'ready to verify'}`
  const possible=report.items.some(x=>x.options.length)
  $('make').disabled=!n&&possible
  $('make').dataset.action=possible?'make':'home'
  $('make').innerHTML=possible?`${icon('ball')} Mend ${many(n,'link')} ${icon('arrow')}`:'Check another repository'
  $('remember-row').hidden=!report.connected||!report.items.some((x,i)=>x.rememberable&&picks[i]>=0&&picks[i]!==x.pick)
}

async function make(){
  if(request)return
  const controller=new AbortController()
  request=controller
  const enabled=remember&&!$('remember-row').hidden
  work.querySelectorAll('input, #make').forEach(c=>c.disabled=true)
  $('make').textContent='Testing with git apply…'
  $('problem').hidden=true
  dress.classList.add('sewing')
  try {
    const res=await post('mend',{id:report.id,picks,remember:enabled},controller.signal)
    const result=await res.json()
    if(controller.signal.aborted)return
    fix=result
    savedPicks=picks.slice()
    if(fix.saved)report.hasMemory=true
    finished()
  } catch(e){
    if(!controller.signal.aborted){
      work.querySelectorAll('input, #make').forEach(c=>c.disabled=false)
      updateReview();problem(e.message)
    }
  } finally{
    dress.classList.remove('sewing')
    if(request===controller)request=null
  }
}


function auditLink(){
  return report.demo&&fix?.fixed===3&&report.items.every((x,i)=>x.options[savedPicks[i]]?.link===['dispatch/preflight.md','flight.md#touchdown-in-poor-visibility','toys/returns.md'][i])
}
function finished(){
  const t=fix?.after||report.tally
  const clean=t.checked>0&&t.broken===0
  const title=!t.checked?'No local links.':!fix?'No holes found.':clean?'All sewn up!':`${many(fix.fixed,'link')} mended.`
  const sub=!t.checked?'No verifiable local links were found in these Markdown files.':fix?
    `${t.valid} of ${t.checked} links resolve in the patched copy. ${t.broken?many(t.broken,'link')+' left for review.':'The original repo is untouched.'}`:
    `All ${t.checked} local ${t.checked===1?'link checks out':'links check out'} in the files I read.`
  stage('done',`
    ${snapshot()}
    <h1 tabindex="-1">${title}</h1>
    <p class="lead">${esc(sub)}</p>
    ${fix?`<div class="receipt">
     <div><span>${icon('check')} git apply --check</span><b>Passed</b></div>
     <div><span>${icon('check')} Exact output match</span><b>${many(fix.files,'file')}</b></div>
     <div><span>${icon('check')} Links repaired</span><b>${fix.fixed} / ${report.tally.broken}</b></div>
     </div>
     <div class="pair">
       <button class="primary" data-action="download">${icon('download')} Download patch</button>
       <button class="outline" data-action="diff">${icon('code')} View diff</button>
     </div>
     ${fix.saved?`<p class="remembered">${icon('star')} I saved your choice. Scan again to see what I learned.</p>`:''}
     ${fix.notice?`<p class="notice">${esc(fix.notice)}</p>`:''}
     `:''}
    ${!fix&&(t.omitted||t.skipped)?`<p class="notice">Skipped ${many(t.skipped,'destination')} and ${many(t.omitted,'document')} outside the scan.</p>`:''}
    <div class="shortcuts">
     ${fix?`<button class="quiet" data-action="edit">Review choices</button>`:''}
     <button class="quiet" data-action="again">${icon('retry')} Scan again</button>
     <button class="quiet" data-action="trace">Scan details</button>
    </div>
    ${auditLink()?`<p class="proof">${external(gh+appRepo+'/commit/'+proof,'See this patch applied on GitHub')}</p>`:''}
    ${report.demo&&clean?`<p class="proof"><button class="quiet" data-action="example">Scan a live repo · golang/example ${icon('arrow')}</button></p>`:''}
    ${alertBox()}`)
  if(clean){
    compare(true,!!fix)
    if(fix)celebrate()
  }else if(fix)markers(true)
  tell(title+' '+sub)
}

const positions=[[24.4,48],[84.5,65],[53,85.5],[77,38],[15,66.5],[35,16],[66,16],[32,82],[70,84]]
function markers(after=false){
  $('holes').innerHTML=report.items.slice(0,positions.length).map((item,i)=>{
    const [x,y]=positions[i]
    const done=after&&picks[i]>=0
    const label=(done?'Resolved link ':'Review hole ')+(i+1)+', '+item.label
    return `<button class="hole${done?' stitched':''}" data-action="hole" data-i="${i}" aria-label="${esc(label)}" title="${esc(label)}" style="left:${x}%;top:${y}%"><span>${done?icon('check'):i+1}</span></button>`
  }).join('')
  $('caption').innerHTML=`<p class="caption">${icon('ball')} ${report.items.length>positions.length?'First nine holes shown':'Select a hole to inspect its link'}</p>`
}

function clearThread(){
  $('garment').querySelector('.thread')?.remove()
  dress.querySelectorAll('.knitwear').forEach(img=>img.getAnimations().forEach(a=>a.cancel()))
}

function compare(after,animate=false){
  clearThread()
  dress.classList.toggle('mended',after)
  dress.querySelector('.sad').setAttribute('aria-hidden',String(after))
  dress.querySelector('.happy').setAttribute('aria-hidden',String(!after))
  if(!fix)return
  $('holes').replaceChildren()
  if(!after)markers()
  $('caption').innerHTML=`<div class="compare" role="group" aria-label="Compare snapshots">
    <button data-action="before" aria-pressed="${!after}">Before · ${report.tally.valid}/${report.tally.checked}</button>
    <button data-action="after" aria-pressed="${after}">After · ${fix.after.valid}/${fix.after.checked}</button>
  </div>`
  if(!animate||!after||matchMedia('(prefers-reduced-motion: reduce)').matches)return
  // Lay the thread through the repaired locations in reading order. No
  // blocking transition: the verified patch is already available.
  const ns='http://www.w3.org/2000/svg'
  const svg=document.createElementNS(ns,'svg')
  svg.setAttribute('viewBox','0 0 100 81.76')
  svg.setAttribute('aria-hidden','true')
  svg.classList.add('thread')
  const yarn=document.createElementNS(ns,'path')
  let d='M 0 43'
  for(const [x,yp] of positions.slice(0,report.items.length)){
    const y=yp*.8176
    d+=` Q ${x-14} ${y-11} ${x-3} ${y-3} l 6 6 -6 -1 6 -4 -6 1 6 2`
  }
  yarn.setAttribute('d',d+' Q 81 76 99 54')
  yarn.setAttribute('pathLength','1')
  svg.append(yarn);$('garment').append(svg)
  const anim=yarn.animate([{strokeDashoffset:1},{strokeDashoffset:0,offset:.75},{strokeDashoffset:0,opacity:0}],{duration:1150,easing:'ease-in-out'})
  anim.onfinish=()=>svg.remove()
  dress.querySelector('.sad').animate([{visibility:'visible'},{visibility:'visible'}],{duration:825})
  dress.querySelector('.happy').animate([{clipPath:'inset(0 100% 0 0)'},{clipPath:'inset(0)'}],{delay:430,fill:'backwards',duration:420,easing:'ease-in-out'})
}

function celebrate(){
  if(matchMedia('(prefers-reduced-motion: reduce)').matches)return
  const palette=['#ffbe40','#f8edcd','#e5523e','#94cfb9']
  for(let i=0;i<42;i++){
    const el=document.createElement('i')
    el.className='confetti'
    el.style.backgroundColor=palette[i%4]
    const a=2*Math.PI*i/42, r=40+Math.random()*25
    dress.append(el)
    const dx=Math.sin(a)*r*dress.offsetWidth/100,dy=Math.cos(a)*r*dress.offsetHeight/100
    const fx=el.animate([
      {transform:'translate(0,0)',opacity:0},
      {opacity:1,offset:.15},
      {transform:`translate(${dx}px, ${dy-60}px) rotate(${i*39}deg)`,opacity:.98,offset:.68},
      {transform:`translate(${dx*1.05}px, ${dy+30}px) rotate(${i*61}deg)`,opacity:0}
    ],{duration:900+Math.random()*650,easing:'ease-out',delay:Math.random()*160})
    fx.onfinish=()=>el.remove()
  }
}
function scanDetails(){
  const r=report,t=r.tally
  modal('Scan details',`
    <p>${external(gh+r.repo+'/tree/'+r.rev,r.repo+' @ '+r.rev.slice(0,7))}
    ${r.demo?' · Demo from two archived Git commits.':''}</p>
    <dl>
    <dt>Markdown files read</dt><dd>${t.docs}</dd>
    <dt>Local destinations checked</dt><dd>${t.checked}</dd>
    <dt>Broken before repairs</dt><dd>${t.broken}</dd>
    <dt>External or unverified links</dt><dd>${t.skipped}</dd>
    <dt>Files outside limits</dt><dd>${t.omitted}</dd>
    </dl>
    <h3>How I chose</h3>
    <p>${r.base?`Compared with ${external(gh+r.repo+'/tree/'+r.base,r.base.slice(0,7))} for exact file moves.`:'This scan uses a single revision.'}
    ${r.embedded?`Pinecone embedded ${many(r.embedded,'query').replace('querys','queries')} via the Sprites gateway. ${r.ranked} new and ${r.cached} cached rankings. ${many(r.recalled,'match').replace('matchs','matches')} from memory.`:'No semantic search completed for this scan.'}</p>
    <p>${r.embedded?'I shortlist destinations by cosine similarity using multilingual-e5-large. Then bge-reranker-v2-m3 scores each pair for relevance. Higher scores are better. ':''}The link checks test existence. You decide whether the destination makes sense.</p>
    ${r.hasMemory?`<button class="text-link" data-action="forget">Forget choices for this repo</button><p id="forgot" role="status"></p>`:''}
    ${r.notice?.map(n=>`<p>${esc(n)}</p>`).join('')||''}
    <button class="text-link" data-action="again">${icon('retry')} Scan again</button>`)
}
function recent(){
  modal('Recent scans',`<p>Recheck the default branch. I’ll compare it with the revision saved in this browser to spot moved files.</p>
    ${readSaved().map((r,i)=>`<button class="recall" data-action="reopen" data-i="${i}"><span>${esc(r.repo)} <code>${esc(r.rev.slice(0,7))}</code></span> ${icon('arrow')}</button>`).join('')}
    <p><button class="text-link" data-action="clear">Clear local history</button></p>`)
}
function diff(){
  const rows=fix.diff.split('\n').map(line=>{
    const cls=line.startsWith('+++')||line.startsWith('---')?'head':line.startsWith('-')?'removed':line.startsWith('+')?'added':line.startsWith('@@')?'hunk':''
    return `<span class="${cls}">${esc(line)}</span>`
  }).join('\n')
  modal('Your Git patch',`<p>Checked against ${external(gh+report.repo+'/tree/'+report.rev,report.rev.slice(0,7))}. ${report.demo?'Use this specific demo revision. The main branch has the repairs already.':''}</p>
   <pre tabindex="0">${rows}</pre>
   <div class="modal-actions"><button class="ink" data-action="download">${icon('download')} Download</button>
   <button class="text-link" data-action="copy">${icon('copy')} Copy diff</button></div>
   <h3>Use in a clean checkout</h3>
   <p>Save the file at the root of your local checkout. First check it, then apply it.</p>
   <pre class="cli">git apply --check darn-it.patch\ngit apply darn-it.patch</pre>`)
}
function download(){
  const url=URL.createObjectURL(new Blob([fix.diff],{type:'text/x-patch;charset=utf-8'}))
  const a=document.createElement('a')
  a.href=url;a.download='darn-it.patch'
  document.body.append(a);a.click();a.remove()
  setTimeout(()=>URL.revokeObjectURL(url),30000)
  tell('Patch ready as darn-it.patch')
}
function again(){
  if(dialog.open)dialog.close()
  scan(report.repo,report.demo)
}
document.addEventListener('click',async e=>{
  const el=e.target.closest('[data-action]')
  if(!el)return
  const i=Number(el.dataset.i)
  e.preventDefault()
  switch(el.dataset.action){
    case 'about':help();break
    case 'home':home();break
    case 'close':dialog.close();break
    case 'demo':scan(appRepo,true);break
    case 'example':
      if(dialog.open)dialog.close()
      original='golang/example'
      scan(original)
      break
    case 'recent':recent();break
    case 'clear':
      try{localStorage.removeItem('darn.recent')}catch{}
      dialog.close();home();break
    case 'reopen':{
      const entry=readSaved()[i];dialog.close()
      if(entry){original=entry.repo;scan(entry.repo)}
      break
    }
    case 'trace':scanDetails();break
    case 'edit':review();break
    case 'make':make();break
    case 'before':compare(false);$('caption').querySelector('[data-action=before]').focus({preventScroll:true});break
    case 'after':compare(true,true);$('caption').querySelector('[data-action=after]').focus({preventScroll:true});break
    case 'download':download();break
    case 'diff':diff();break
    case 'again':again();break
    case 'copy':try{
      await navigator.clipboard.writeText(fix.diff)
      el.textContent='Copied!'
    }catch{el.textContent='Copy unavailable · Download instead'}
      break
    case 'hole':{
      if(!main.classList.contains('review'))review()
      const row=$('hole-'+i)
      row.open=true
      row.querySelector('summary').focus({preventScroll:true})
      row.scrollIntoView({block:'nearest'})
      break
    }
    case 'forget':{
      const current=report
      el.disabled=true
      try{
        await post('forget',{repo:current.repo})
        current.hasMemory=false
        if(report!==current||!el.isConnected)break
        el.textContent='Choices forgotten'
        $('forgot').textContent='Scan again for a fresh recommendation.'
      }catch(e){el.disabled=false;if(el.isConnected&&$('forgot'))$('forgot').textContent=e.message}
      break
    }
  }
})
function decorate(){
  const lights=[[31.6,17.1,'#ff4843'],[36,25,'#67ff5f'],[27.3,30.5,'#ffdd47'],[44.7,17.5,'#22c3ff'],[62.3,25.4,'#ff3226'],[69.6,18.3,'#ffe260'],[75.6,28.7,'#35bdff']]
  dress.querySelector('.lights').innerHTML=lights.map(([x,y,c],i)=>`<i style="left:${x}%;top:${y}%;color:${c};--delay:${i*-.62}s"></i>`).join('')
  dress.querySelector('.stars').innerHTML=[[3,25,26],[13,12,12],[91,10,23],[98,28,14],[95,88,29],[18,93,17],[63,99,13],[0,72,15]].map(([x,y,n],i)=>`<b style="left:${x}%;top:${y}%;font-size:${n}px;animation-delay:-${i*.7}s">${icon(i%3?'star':'snow')}</b>`).join('')
  document.querySelector('.sky').innerHTML=Array.from({length:44},(_,i)=>`<b style="left:${i*47.31%100}%;top:${i*63.7%99}%;width:${2+(i%3)}px;opacity:${.13+i%4*.067}"></b>`).join('')
}
decorate()
if(location.hash==='#demo')scan(appRepo,true)
else home()
