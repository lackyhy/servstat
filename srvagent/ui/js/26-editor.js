// ---------- редактор файлов: подсветка синтаксиса, номера строк, поиск и замена, JSON с деревом ----------
// Поверх прозрачного textarea лежит <pre> с подсветкой той же разметки: правка и отмена — родные
// браузерные, подсветка перерисовывается после каждого изменения. Файлы больше 400 КБ — без подсветки.

const ED_LANGS = {json: 'JSON', yaml: 'YAML', ini: 'INI / systemd / TOML', conf: 'конфиг', sh: 'shell', nginx: 'nginx / Caddy', py: 'Python', js: 'JavaScript', go: 'Go', xml: 'XML / HTML', docker: 'Dockerfile', sql: 'SQL', text: 'текст'};
const ED_BIG = 400000, ED_LH = 18;

function edLang(path, text){
  const n = path.split('/').pop().toLowerCase(), ext = n.includes('.') ? n.split('.').pop() : '';
  if (/^(json|jsonc|json5|geojson|webmanifest)$/.test(ext)) return 'json';
  if (/^ya?ml$/.test(ext)) return 'yaml';
  if (n === 'dockerfile' || n.startsWith('dockerfile.') || ext === 'dockerfile') return 'docker';
  if (n === 'caddyfile' || ext === 'caddyfile' || /\/(nginx|caddy)\//.test(path) || n === 'nginx.conf') return 'nginx';
  if (/^(sh|bash|zsh|ksh)$/.test(ext) || /^\.(bashrc|bash_profile|profile|zshrc|bash_aliases|bash_logout)$/.test(n) || /^#!.*\b(ba|z|k|da)?sh\b/.test(text)) return 'sh';
  if (ext === 'py' || /^#!.*python/.test(text)) return 'py';
  if (/^(js|mjs|cjs|ts|tsx|jsx)$/.test(ext) || /^#!.*node/.test(text)) return 'js';
  if (ext === 'go') return 'go';
  if (ext === 'sql') return 'sql';
  if (/^(xml|html|htm|svg|plist|xsd|xsl)$/.test(ext)) return 'xml';
  if (/^(ini|cfg|toml|service|socket|timer|target|mount|automount|path|network|netdev|link|slice|scope|env|desktop|repo|properties)$/.test(ext) || n === '.env' || /\/systemd\//.test(path)) return 'ini';
  const t = text.trimStart();
  if (/^[{[]/.test(t) && t.length < 2e6){ try { JSON.parse(t); return 'json' } catch {} }
  if (/^\[[\w .:"-]+\]\s*$/m.test(text.slice(0, 3000))) return 'ini';
  if (/^(conf|config|cnf|rules|list)$/.test(ext) || /_config$|^(crontab|hosts|fstab|resolv\.conf|sysctl\.conf)$/.test(n) || path.startsWith('/etc/')) return 'conf';
  return 'text';
}

// правила подсветки: [регулярка, класс]; группы внутри — только (?:…)
const ED_STR = `"(?:[^"\\\\\\n]|\\\\.)*"`, ED_SQ = `'(?:[^'\\\\\\n]|\\\\.)*'`;
const ED_SPEC = {
  json: [[`\\/\\/[^\\n]*|\\/\\*[\\s\\S]*?\\*\\/`, 'c'], [ED_STR + `(?=\\s*:)`, 'p'], [ED_STR, 's'], [`-?\\b\\d+(?:\\.\\d+)?(?:[eE][+-]?\\d+)?\\b`, 'n'], [`\\b(?:true|false|null)\\b`, 'b']],
  yaml: [[`(?:^|[ \\t])#[^\\n]*`, 'c'], [`^(?:---|\\.\\.\\.)[ \\t]*$`, 'h'], [`"(?:[^"\\\\]|\\\\.)*"|'(?:[^']|'')*'`, 's'], [`[\\w.\\-/$@]+(?=:(?:[ \\t]|$))`, 'p'], [`[&*][\\w-]+|![\\w!]+`, 'v'], [`\\b(?:true|false|yes|no|on|off|null|True|False|Yes|No|NULL|Null)\\b|~`, 'b'], [`\\b-?\\d+(?:\\.\\d+)?\\b`, 'n'], [`^[ \\t]*-(?=[ \\t]|$)`, 'k']],
  ini: [[`^[ \\t]*[#;][^\\n]*`, 'c'], [`^[ \\t]*\\[[^\\]\\n]*\\]`, 'h'], [`^[ \\t]*[\\w.\\-@/]+(?=[ \\t]*=)`, 'p'], [ED_STR + '|' + ED_SQ, 's'], [`\\$\\{?[\\w.]+\\}?|%[a-zA-Z%]`, 'v'], [`\\b(?:true|false|yes|no|on|off)\\b`, 'b'], [`\\b\\d+(?:\\.\\d+)?[a-zA-Z%]*\\b`, 'n']],
  conf: [[`(?:^|[ \\t])#[^\\n]*`, 'c'], [ED_STR + '|' + ED_SQ, 's'], [`^[ \\t]*[\\w.\\-*@]+(?=[ \\t=:]|$)`, 'p'], [`\\$\\{?[\\w.]+\\}?`, 'v'], [`\\b(?:yes|no|true|false|on|off|any|none|all)\\b`, 'b'], [`\\b\\d+(?:\\.\\d+)*[a-zA-Z%]*\\b`, 'n']],
  sh: [[`^#![^\\n]*|(?:^|[ \\t;|&(])#[^\\n]*`, 'c'], [`"(?:[^"\\\\]|\\\\[\\s\\S])*"|'[^']*'`, 's'], [`\\$(?:\\{[^}\\n]*\\}|\\(\\(?|\\w+|[@*#?$!0-9-])`, 'v'], [`\\b(?:if|then|else|elif|fi|for|in|do|done|while|until|case|esac|function|return|local|export|readonly|declare|set|unset|shift|exit|break|continue|source|trap|eval|exec|select|time)\\b`, 'k'], [`^[ \\t]*[A-Za-z_]\\w*(?==)`, 'p'], [`\\b\\d+\\b`, 'n']],
  nginx: [[`#[^\\n]*`, 'c'], [ED_STR + '|' + ED_SQ, 's'], [`\\$\\w+|\\{[\\w.\\-]+\\}`, 'v'], [`^[ \\t]*[a-z_][\\w.\\-]*`, 'k'], [`\\b(?:on|off)\\b`, 'b'], [`\\b\\d+(?:\\.\\d+)*[kmgsdhwyKMG]?\\b`, 'n']],
  py: [[`#[^\\n]*`, 'c'], [`[rbfuRBFU]{0,2}(?:"""[\\s\\S]*?"""|'''[\\s\\S]*?''')|[rbfuRBFU]{0,2}(?:${ED_STR}|${ED_SQ})`, 's'], [`@[\\w.]+`, 'v'], [`\\b(?:and|as|assert|async|await|break|class|continue|def|del|elif|else|except|finally|for|from|global|if|import|in|is|lambda|nonlocal|not|or|pass|raise|return|try|while|with|yield|match|case)\\b`, 'k'], [`\\b(?:True|False|None|self)\\b`, 'b'], [`\\b[a-zA-Z_]\\w*(?=\\()`, 'f'], [`\\b\\d+(?:\\.\\d+)?\\b`, 'n']],
  js: [[`\\/\\/[^\\n]*|\\/\\*[\\s\\S]*?\\*\\/`, 'c'], ['`(?:[^`\\\\]|\\\\[\\s\\S])*`|' + ED_STR + '|' + ED_SQ, 's'], [`\\b(?:async|await|break|case|catch|class|const|continue|default|delete|do|else|export|extends|finally|for|from|function|if|import|in|instanceof|let|new|of|return|static|super|switch|this|throw|try|typeof|var|void|while|yield|type|interface|enum)\\b`, 'k'], [`\\b(?:true|false|null|undefined|NaN|Infinity)\\b`, 'b'], [`\\b[a-zA-Z_$][\\w$]*(?=\\()`, 'f'], [`\\b\\d+(?:\\.\\d+)?\\b`, 'n']],
  go: [[`\\/\\/[^\\n]*|\\/\\*[\\s\\S]*?\\*\\/`, 'c'], ['`[^`]*`|' + ED_STR + '|' + ED_SQ, 's'], [`\\b(?:break|case|chan|const|continue|default|defer|else|fallthrough|for|func|go|goto|if|import|interface|map|package|range|return|select|struct|switch|type|var)\\b`, 'k'], [`\\b(?:true|false|nil|iota)\\b`, 'b'], [`\\b[a-zA-Z_]\\w*(?=\\()`, 'f'], [`\\b\\d+(?:\\.\\d+)?\\b`, 'n']],
  xml: [[`<!--[\\s\\S]*?-->`, 'c'], [`<!\\[CDATA\\[[\\s\\S]*?\\]\\]>|<![\\w]+|<\\?[\\w-]+|\\?>`, 'h'], [`<\\/?[\\w:.\\-]+|\\/?>`, 't'], [`\\b[\\w:.\\-]+(?==)`, 'a'], [ED_STR + '|' + ED_SQ, 's'], [`&[\\w#]+;`, 'v']],
  docker: [[`^[ \\t]*#[^\\n]*`, 'c'], [`^[ \\t]*(?:FROM|RUN|CMD|LABEL|EXPOSE|ENV|ADD|COPY|ENTRYPOINT|VOLUME|USER|WORKDIR|ARG|ONBUILD|STOPSIGNAL|HEALTHCHECK|SHELL|MAINTAINER)\\b`, 'k'], [ED_STR + '|' + ED_SQ, 's'], [`\\$\\{?\\w+\\}?`, 'v'], [`\\b(?:AS|as)\\b`, 'k'], [`\\b\\d+\\b`, 'n']],
};
const ED_SQLKW = 'CREATE TABLE INDEX VIEW TRIGGER UNIQUE PRIMARY KEY NOT NULL DEFAULT REFERENCES SELECT FROM WHERE INSERT INTO VALUES UPDATE SET DELETE AND OR ON AS INTEGER TEXT REAL BLOB NUMERIC VARCHAR DATETIME BOOLEAN AUTOINCREMENT WITHOUT ROWID IF EXISTS BEGIN END CHECK FOREIGN CONSTRAINT COLLATE ORDER BY GROUP LIMIT JOIN LEFT INNER DROP ALTER ADD COLUMN CASCADE'.split(' ');
ED_SPEC.sql = [[`--[^\\n]*|\\/\\*[\\s\\S]*?\\*\\/`, 'c'], [`'(?:[^']|'')*'`, 's'], ['"[^"\\n]*"|`[^`\\n]*`|\\[[^\\]\\n]*\\]', 'p'], [`\\b(?:${ED_SQLKW.map(w => w + '|' + w.toLowerCase()).join('|')})\\b`, 'k'], [`\\b\\d+(?:\\.\\d+)?\\b`, 'n']];
const ED_RULES = {};
for (const [l, rs] of Object.entries(ED_SPEC)) ED_RULES[l] = {re: new RegExp(rs.map(r => '(' + r[0] + ')').join('|'), 'gm'), cls: rs.map(r => r[1])};
const ED_COMMENT = {yaml: '#', ini: '#', conf: '#', sh: '#', nginx: '#', py: '#', js: '//', go: '//', docker: '#', sql: '--'};

// edLines — HTML строк с подсветкой (токены, переходящие через строку, разрезаются)
function edLines(text, lang){
  const lines = [''], L = ED_RULES[lang];
  const put = (t, c) => t.split('\n').forEach((p, i) => { if (i) lines.push(''); if (p) lines[lines.length - 1] += c ? `<span class="t${c}">${esc(p)}</span>` : esc(p) });
  if (!L){ put(text, ''); return lines }
  const re = L.re; re.lastIndex = 0; let last = 0, m;
  while ((m = re.exec(text))){
    if (!m[0]){ re.lastIndex++; continue }
    if (m.index > last) put(text.slice(last, m.index), '');
    let g = 1; while (m[g] === undefined) g++;
    put(m[0], L.cls[g - 1]);
    last = m.index + m[0].length;
  }
  if (last < text.length) put(text.slice(last), '');
  return lines;
}

// ---------- JSON: разбор с позициями (для дерева, перехода к месту и правки значений) ----------
function jsonParse(s){
  let i = 0, comments = false;
  const n = s.length;
  const err = (msg, at = i) => { const e = new Error(msg); e.pos = Math.min(at, n); throw e };
  const ws = () => { for (;;){ const c = s.charCodeAt(i);
    if (c === 32 || c === 10 || c === 13 || c === 9 || c === 0xFEFF) i++;
    else if (c === 47 && s[i + 1] === '/'){ comments = true; const e = s.indexOf('\n', i); i = e < 0 ? n : e }
    else if (c === 47 && s[i + 1] === '*'){ comments = true; const e = s.indexOf('*/', i + 2); if (e < 0) err('незакрытый комментарий /*'); i = e + 2 }
    else return } };
  const str = () => { const a = i++;
    for (;;){ if (i >= n || s[i] === '\n') err('незакрытая строка — нет закрывающей кавычки', a); const c = s[i]; if (c === '"') break; i += c === '\\' ? 2 : 1 }
    i++; try { return JSON.parse(s.slice(a, i)) } catch { err('неверный символ после \\ в строке', a) } };
  const val = () => { ws(); const a = i, c = s[i];
    if (c === '{'){ i++; const ch = []; ws(); if (s[i] === '}'){ i++; return {t: 'o', a, b: i, ch} }
      for (;;){ ws();
        if (s[i] !== '"') err(s[i] === '}' ? 'лишняя запятая перед }' : i >= n ? 'файл кончился внутри объекта — не хватает }' : 'ожидался ключ в двойных кавычках');
        const ka = i, k = str(), kb = i; ws();
        if (s[i] !== ':') err('после ключа «' + k + '» ожидалось двоеточие');
        i++; const v = val(); ch.push({k, ka, kb, v}); ws();
        if (s[i] === ','){ i++; continue }
        if (s[i] === '}'){ i++; return {t: 'o', a, b: i, ch} }
        err(i >= n ? 'файл кончился внутри объекта — не хватает }' : 'ожидалась запятая или } — возможно, пропущена запятая'); } }
    if (c === '['){ i++; const ch = []; ws(); if (s[i] === ']'){ i++; return {t: 'a', a, b: i, ch} }
      for (;;){ ws(); if (s[i] === ']') err('лишняя запятая перед ]');
        const v = val(); ch.push({v}); ws();
        if (s[i] === ','){ i++; continue }
        if (s[i] === ']'){ i++; return {t: 'a', a, b: i, ch} }
        err(i >= n ? 'файл кончился внутри массива — не хватает ]' : 'ожидалась запятая или ] — возможно, пропущена запятая'); } }
    if (c === '"'){ const v = str(); return {t: 's', a, b: i, v} }
    const m = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/.exec(s.slice(i, i + 400));
    if (m && m[0] && m[0] !== '-'){ i += m[0].length; return {t: 'n', a, b: i, v: +m[0]} }
    for (const [w, v] of [['true', true], ['false', false], ['null', null]]) if (s.startsWith(w, i)){ i += w.length; return {t: v === null ? 'z' : 'b', a, b: i, v} }
    if (i >= n) err('файл кончился — ожидалось значение');
    err(c === "'" ? 'строки в JSON — только в двойных кавычках' : `неожиданный символ «${c}»`) };
  const root = val(); ws();
  if (i < n) err('лишнее после конца JSON');
  return {root, comments};
}
const edLineCol = (s, pos) => { let ln = 1, c = 0; for (let i = 0; i < pos && i < s.length; i++){ if (s.charCodeAt(i) === 10){ ln++; c = 0 } else c++ } return [ln, c + 1] };
const jsonPath = (base, k) => typeof k === 'number' ? `${base}[${k}]` : /^[A-Za-z_$][\w$]*$/.test(k) ? `${base}.${k}` : `${base}[${JSON.stringify(k)}]`;

// ---------- сам редактор ----------
let ED = null;
function edMount(box, {path, text, mtime, onSave}){
  const lang = edLang(path, text), isJSON = lang === 'json';
  ED = {path, lang, wrap: store.get('ed.wrap', true), mode: isJSON ? store.get('ed.jmode', innerWidth < 900 ? 'text' : 'split') : 'text',
    big: text.length > ED_BIG, open: new Set(['$']), parsed: null, perr: null, onSave, mtime, cur: -1};
  box.innerHTML = `<div class="ed ${isJSON ? 'isjson' : ''}">
    <div class="ed-bar">
      <select id="ed-lang" title="подсветка">${Object.entries(ED_LANGS).map(([k, v]) => `<option value="${k}"${k === lang ? ' selected' : ''}>${v}</option>`).join('')}</select>
      ${isJSON ? `<span class="seg" id="ed-mode"><button data-m="text">Текст</button><button data-m="split">Текст + дерево</button><button data-m="tree">Дерево</button></span>
        <button class="btn sm" id="ed-fmt" title="отступы по 2 пробела">Форматировать</button><button class="btn sm" id="ed-min" title="в одну строку">Сжать</button>
        <span id="ed-jst" class="ed-jst"></span>` : ''}
      <span class="sp" style="flex:1"></span>
      <label class="ed-chk"><input type="checkbox" id="ed-wrap"${ED.wrap ? ' checked' : ''}> переносы</label>
      <button class="btn sm" id="ed-findb" title="Ctrl/Cmd+F">Найти</button>
    </div>
    <div class="ed-find" id="ed-find" hidden>
      <input id="ed-q" placeholder="найти" spellcheck="false"><label class="ed-chk" title="регулярное выражение"><input type="checkbox" id="ed-re"> .*</label><label class="ed-chk" title="учитывать регистр"><input type="checkbox" id="ed-cs"> Aa</label>
      <span class="mute" id="ed-cnt"></span><button class="btn sm" id="ed-prev" title="Shift+Enter">↑</button><button class="btn sm" id="ed-next" title="Enter">↓</button>
      <input id="ed-r" placeholder="заменить на" spellcheck="false"><button class="btn sm" id="ed-rep">Заменить</button><button class="btn sm" id="ed-repall">Все</button>
      <button class="btn sm ghost" id="ed-fx">✕</button>
    </div>
    <div class="ed-body" id="ed-body">
      <div class="ed-area${ED.big ? ' plain' : ''}${ED.wrap ? ' wrap' : ''}" id="ed-area"><pre class="ed-hl" id="ed-hl" aria-hidden="true"></pre><textarea id="fs-ed" class="ed-ta" spellcheck="false" autocomplete="off" autocapitalize="off" wrap="${ED.wrap ? 'soft' : 'off'}"></textarea></div>
      ${isJSON ? `<div class="ed-split" id="ed-split" title="перетащите, чтобы поменять ширину"></div>
      <div class="jt" id="jt"><div class="jt-bar"><input id="jt-q" placeholder="искать ключ или значение" spellcheck="false"><button class="btn sm ghost" id="jt-exp" title="раскрыть 3 уровня">⊞</button><button class="btn sm ghost" id="jt-col" title="свернуть всё">⊟</button></div>
        <div class="jt-tree" id="jt-tree"></div><div class="jt-foot" id="jt-foot"><span class="mute">клик — показать в тексте, двойной клик по значению — изменить</span></div></div>` : ''}
    </div>
    <div class="ed-st"><span id="ed-pos" class="click" title="перейти к строке (Ctrl+G)"></span><span id="ed-info" class="mute"></span><span class="sp" style="flex:1"></span><span class="mute">Ctrl/Cmd+S — сохранить · Ctrl+/ — комментарий · Tab / Shift+Tab — отступ${ED.big ? ' · файл большой — без подсветки' : ''}</span></div>
  </div>`;
  const ta = $('#fs-ed');
  ta.value = text;
  ED.unit = edIndentUnit(text, lang);
  edApplyMode(); edRender(); edStatus();
  if (isJSON) edParse();
  ta.addEventListener('input', () => { S.edDirty = true; $('#fs-st') && ($('#fs-st').textContent = 'есть изменения'); edSchedule() });
  ta.addEventListener('scroll', edSync);
  ['keyup', 'click', 'select'].forEach(ev => ta.addEventListener(ev, () => { edStatus(); edCurLine(); edTreeFollow() }));
  ta.addEventListener('keydown', edKey);
  new ResizeObserver(() => edSize()).observe($('#ed-area'));
  $('#ed-lang').onchange = e => { ED.lang = e.target.value; edRender() };
  $('#ed-wrap').onchange = e => { ED.wrap = e.target.checked; store.set('ed.wrap', ED.wrap); $('#ed-area').classList.toggle('wrap', ED.wrap); ta.setAttribute('wrap', ED.wrap ? 'soft' : 'off'); edSize(); edSync() };
  $('#ed-findb').onclick = () => edFind(true);
  $('#ed-fx').onclick = () => edFind(false);
  $('#ed-q').addEventListener('input', () => edSearch(0));
  ['#ed-re', '#ed-cs'].forEach(s => $(s).onchange = () => edSearch(0));
  $('#ed-q').addEventListener('keydown', e => { if (e.key === 'Enter'){ e.preventDefault(); edSearch(e.shiftKey ? -1 : 1) } if (e.key === 'Escape') edFind(false) });
  $('#ed-r').addEventListener('keydown', e => { if (e.key === 'Enter'){ e.preventDefault(); edReplace(false) } if (e.key === 'Escape') edFind(false) });
  $('#ed-next').onclick = () => edSearch(1); $('#ed-prev').onclick = () => edSearch(-1);
  $('#ed-rep').onclick = () => edReplace(false); $('#ed-repall').onclick = () => edReplace(true);
  $('#ed-pos').onclick = edGoto;
  if (isJSON) edJSONInit();
  ta.focus(); ta.setSelectionRange(0, 0); ta.scrollTop = 0; ta.scrollLeft = 0; edSync();
  return ED;
}

function edIndentUnit(text, lang){
  if (lang === 'go') return '\t';
  const ls = text.split('\n', 400);
  if (ls.filter(l => l.startsWith('\t')).length > ls.filter(l => /^ {2}/.test(l)).length) return '\t';
  const ns = ls.map(l => /^( +)\S/.exec(l)?.[1].length).filter(Boolean);
  const two = ns.filter(x => x % 4).length > ns.length / 4;
  return ns.length && !two ? '    ' : '  ';
}

let edRaf = 0, edParseT = 0;
function edSchedule(){
  if (!edRaf) edRaf = requestAnimationFrame(() => { edRaf = 0; edRender(); edStatus() });
  if (ED?.lang === 'json' || $('#jt')){ clearTimeout(edParseT); edParseT = setTimeout(edParse, 250) }
}
function edRender(){
  const ta = $('#fs-ed'), hl = $('#ed-hl'); if (!ta || !hl || ED.big) return;
  const lines = edLines(ta.value, ED.lang), errLn = ED.perr ? edLineCol(ta.value, ED.perr.pos)[0] - 1 : -1;
  const g = String(lines.length).length;
  $('#ed-area').style.setProperty('--g', (g + 2.4) + 'ch');
  hl.innerHTML = lines.map((l, i) => `<div class="l${i === errLn ? ' err' : ''}">${l}</div>`).join('');
  ED.cur = -1; edCurLine(); edSize(); edSync();
}
function edSize(){ const ta = $('#fs-ed'), hl = $('#ed-hl'); if (!ta || !hl) return; hl.style.width = ED.wrap ? ta.clientWidth + 'px' : ''; hl.style.minWidth = ED.wrap ? '' : ta.clientWidth + 'px' }
function edSync(){ const ta = $('#fs-ed'), hl = $('#ed-hl'); if (!ta || !hl) return; hl.style.transform = `translate(${-ta.scrollLeft}px,${-ta.scrollTop}px)`; hl.style.setProperty('--sx', ta.scrollLeft + 'px') }
function edCurLine(){
  const ta = $('#fs-ed'), hl = $('#ed-hl'); if (!ta || !hl || ED.big) return;
  const ln = ta.value.slice(0, ta.selectionStart).split('\n').length - 1;
  if (ln === ED.cur) return;
  hl.children[ED.cur]?.classList.remove('cur'); hl.children[ln]?.classList.add('cur'); ED.cur = ln;
}
function edStatus(){
  const ta = $('#fs-ed'); if (!ta) return;
  const [ln, col] = edLineCol(ta.value, ta.selectionStart), sel = ta.selectionEnd - ta.selectionStart;
  $('#ed-pos').textContent = `стр ${ln}, стлб ${col}`;
  $('#ed-info').textContent = `${ta.value.split('\n').length} строк${sel ? ` · выделено ${sel}` : ''} · отступ ${ED.unit === '\t' ? 'табуляция' : ED.unit.length + ' пробела'}`;
}

// вставка с сохранением истории отмены (Ctrl+Z)
function edInsert(text, a, b){
  const ta = $('#fs-ed'); ta.focus();
  if (a != null) ta.setSelectionRange(a, b ?? a);
  const ok = text ? document.execCommand('insertText', false, text) : document.execCommand('delete');
  if (!ok){ ta.setRangeText(text, ta.selectionStart, ta.selectionEnd, 'end'); ta.dispatchEvent(new Event('input')) }
}
// выделить и показать место в тексте
function edReveal(a, b, focus = true){
  const ta = $('#fs-ed'), hl = $('#ed-hl');
  if (focus) ta.focus();
  ta.setSelectionRange(a, b ?? a);
  const ln = ta.value.slice(0, a).split('\n').length - 1;
  const top = hl && !ED.big && hl.children[ln] ? hl.children[ln].offsetTop : ln * ED_LH;
  if (top < ta.scrollTop + 20 || top > ta.scrollTop + ta.clientHeight - 40) ta.scrollTop = Math.max(0, top - ta.clientHeight / 3);
  edStatus(); edCurLine();
}
async function edGoto(){
  const v = await askText('Перейти к строке', ''); const n = parseInt(v); if (!n) return;
  const ta = $('#fs-ed'), ls = ta.value.split('\n'); let pos = 0;
  for (let i = 0; i < Math.min(n - 1, ls.length - 1); i++) pos += ls[i].length + 1;
  edReveal(pos);
}

function edKey(e){
  const ta = e.target, mod = e.metaKey || e.ctrlKey, v = ta.value, a = ta.selectionStart, b = ta.selectionEnd;
  if (mod && e.key.toLowerCase() === 's'){ e.preventDefault(); ED.onSave?.(); return }
  if (mod && e.key.toLowerCase() === 'f'){ e.preventDefault(); edFind(true); return }
  if (e.ctrlKey && e.key.toLowerCase() === 'g'){ e.preventDefault(); edGoto(); return }
  if (e.key === 'Escape' && !$('#ed-find').hidden){ edFind(false); return }
  const ls = v.lastIndexOf('\n', a - 1) + 1; // начало строки с курсором
  if (mod && e.key === '/'){ // комментарий у строк выделения
    const cm = ED_COMMENT[ED.lang]; if (!cm) return; e.preventDefault();
    const le = v.indexOf('\n', b - (b > a && v[b - 1] === '\n' ? 1 : 0)), end = le < 0 ? v.length : le;
    const block = v.slice(ls, end).split('\n'), on = block.every(l => !l.trim() || l.trimStart().startsWith(cm));
    const out = block.map(l => !l.trim() ? l : on ? l.replace(new RegExp('^(\\s*)' + cm.replace(/\//g, '\\/') + ' ?'), '$1') : l.replace(/^(\s*)/, `$1${cm} `)).join('\n');
    edInsert(out, ls, end); ta.setSelectionRange(ls, ls + out.length); return;
  }
  if (e.key === 'Tab'){
    e.preventDefault();
    if (a === b && !e.shiftKey){ edInsert(ED.unit); return }
    const le = v.indexOf('\n', b - (b > a && v[b - 1] === '\n' ? 1 : 0)), end = le < 0 ? v.length : le;
    const block = v.slice(ls, end).split('\n');
    const out = block.map(l => e.shiftKey ? l.replace(ED.unit === '\t' ? /^\t/ : new RegExp('^ {1,' + ED.unit.length + '}'), '') : l ? ED.unit + l : l).join('\n');
    edInsert(out, ls, end); ta.setSelectionRange(ls, ls + out.length); return;
  }
  if (e.key === 'Enter' && !mod && !e.altKey){
    e.preventDefault();
    const line = v.slice(ls, a), ind = /^[ \t]*/.exec(line)[0], prev = line.trimEnd().slice(-1), next = v[b];
    const open = '{[('.includes(prev) && prev !== '' || (ED.lang === 'yaml' && prev === ':') || (ED.lang === 'py' && prev === ':') || (ED.lang === 'nginx' && prev === '{');
    if (open && ({'{': '}', '[': ']', '(': ')'})[prev] === next){
      edInsert('\n' + ind + ED.unit + '\n' + ind); const p = a + 1 + ind.length + ED.unit.length; ta.setSelectionRange(p, p);
    } else edInsert('\n' + ind + (open ? ED.unit : ''));
    return;
  }
  if (e.key === 'Backspace' && a === b && a > ls && ED.unit !== '\t'){ // стереть отступ целиком
    const before = v.slice(ls, a);
    if (/^ +$/.test(before) && before.length % ED.unit.length === 0){ e.preventDefault(); edInsert('', a - ED.unit.length, a) }
  }
}

// ---------- поиск и замена ----------
function edFind(on){
  const f = $('#ed-find'); f.hidden = !on;
  if (on){ const ta = $('#fs-ed'), sel = ta.value.slice(ta.selectionStart, ta.selectionEnd); if (sel && !sel.includes('\n')) $('#ed-q').value = sel; $('#ed-q').focus(); $('#ed-q').select(); edSearch(0) }
  else { $('#ed-cnt').textContent = ''; $('#fs-ed').focus() }
}
function edMatches(){
  const q = $('#ed-q').value; if (!q) return [];
  let re; try { re = new RegExp($('#ed-re').checked ? q : q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), $('#ed-cs').checked ? 'g' : 'gi') } catch { $('#ed-cnt').textContent = 'ошибка в выражении'; return [] }
  const out = [], v = $('#fs-ed').value; let m;
  while ((m = re.exec(v)) && out.length < 10000){ if (!m[0]){ re.lastIndex++; continue } out.push([m.index, m.index + m[0].length]) }
  return out;
}
function edSearch(dir){
  const ta = $('#fs-ed'), ms = edMatches();
  if (!ms.length){ if ($('#ed-q').value && $('#ed-cnt').textContent !== 'ошибка в выражении') $('#ed-cnt').textContent = 'не найдено'; else if (!$('#ed-q').value) $('#ed-cnt').textContent = ''; return null }
  const from = dir < 0 ? ta.selectionStart : dir > 0 ? ta.selectionEnd : ta.selectionStart;
  let i = dir < 0 ? ms.findLastIndex(m => m[0] < from) : ms.findIndex(m => m[0] >= from);
  if (i < 0) i = dir < 0 ? ms.length - 1 : 0;
  edReveal(ms[i][0], ms[i][1], false);
  $('#ed-cnt').textContent = `${i + 1} из ${ms.length}${ms.length >= 10000 ? '+' : ''}`;
  return ms[i];
}
function edReplace(all){
  const ta = $('#fs-ed'), r = $('#ed-r').value, useRe = $('#ed-re').checked;
  const conv = s => { if (!useRe) return r; try { return s.replace(new RegExp($('#ed-q').value, $('#ed-cs').checked ? '' : 'i'), r) } catch { return r } };
  if (all){
    const ms = edMatches(); if (!ms.length) return;
    const v = ta.value; let out = '', last = 0;
    for (const [a, b] of ms){ out += v.slice(last, a) + conv(v.slice(a, b)); last = b }
    out += v.slice(last);
    edInsert(out, 0, v.length); toast(`заменено: ${ms.length}`); edSearch(0); return;
  }
  const ms = edMatches(), a = ta.selectionStart, b = ta.selectionEnd;
  if (ms.some(m => m[0] === a && m[1] === b)){ edInsert(conv(ta.value.slice(a, b)), a, b) }
  edSearch(1);
}

// ---------- JSON: проверка, дерево, форматирование ----------
function edApplyMode(){
  const body = $('#ed-body'); if (!body) return;
  body.dataset.mode = ED.mode;
  $$('#ed-mode [data-m]').forEach(b => b.classList.toggle('on', b.dataset.m === ED.mode));
  const fr = store.get('ed.split', 0.55);
  body.style.gridTemplateColumns = ED.mode === 'split' ? `minmax(200px,${fr}fr) 6px minmax(180px,${1 - fr}fr)` : '';
  $('#drawer').classList.toggle('wide', ED.lang === 'json' || ED.mode !== 'text');
  requestAnimationFrame(() => { edSize(); edSync() });
}
function edJSONInit(){
  $$('#ed-mode [data-m]').forEach(b => b.onclick = () => { ED.mode = b.dataset.m; store.set('ed.jmode', ED.mode); edApplyMode(); if (ED.mode !== 'text') edTree() });
  $('#ed-fmt').onclick = () => edFormat(2);
  $('#ed-min').onclick = () => edFormat(0);
  $('#jt-exp').onclick = () => { if (!ED.parsed) return; const walk = (n, p, d) => { if (d > 3 || !n.ch) return; ED.open.add(p); n.ch.forEach((c, i) => walk(c.v, jsonPath(p, n.t === 'a' ? i : c.k), d + 1)) }; walk(ED.parsed.root, '$', 0); edTree() };
  $('#jt-col').onclick = () => { ED.open = new Set(['$']); edTree() };
  $('#jt-q').addEventListener('input', () => edTree());
  // дерево: клик — показать в тексте, двойной клик по значению — изменить, клик по ▸ — раскрыть
  $('#jt-tree').addEventListener('click', e => {
    const more = e.target.closest('[data-more]'); if (more){ ED.more = ED.more || {}; ED.more[more.dataset.more] = (ED.more[more.dataset.more] || 200) + 500; edTree(); return }
    const r = e.target.closest('[data-p]'); if (!r) return;
    const p = r.dataset.p;
    if (e.target.closest('.jt-tg')){ ED.open.has(p) ? ED.open.delete(p) : ED.open.add(p); edTree(); return }
    if (e.target.closest('.jt-bool')){ const nd = edNodeAt(p); if (nd) edInsert(String(!nd.v), nd.a, nd.b); return }
    const nd = edNodeAt(p); if (!nd) return;
    $$('#jt-tree .sel').forEach(x => x.classList.remove('sel')); r.classList.add('sel');
    edPathFoot(p);
    edReveal(r.dataset.ka ? +r.dataset.ka : nd.a, nd.b, false);
  });
  $('#jt-tree').addEventListener('dblclick', e => {
    const r = e.target.closest('[data-p]'), val = e.target.closest('.jt-v'); if (!r || !val) return;
    const nd = edNodeAt(r.dataset.p); if (!nd || nd.ch) return;
    const inp = document.createElement('input'); inp.className = 'jt-in'; inp.value = nd.t === 's' ? nd.v : JSON.stringify(nd.v);
    val.replaceWith(inp); inp.focus(); inp.select();
    let done = false;
    const fin = ok => { if (done) return; done = true;
      if (!ok){ edTree(); return }
      let out;
      const t = inp.value.trim();
      if (nd.t === 's') out = JSON.stringify(inp.value);
      else if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(t)) out = t; // число как есть — без потери точности
      else { try { out = JSON.stringify(JSON.parse(t)) } catch { out = JSON.stringify(inp.value) } }
      edInsert(out, nd.a, nd.b); edParse(); };
    inp.addEventListener('keydown', ev => { if (ev.key === 'Enter'){ ev.preventDefault(); fin(true) } if (ev.key === 'Escape'){ ev.preventDefault(); fin(false) } });
    inp.addEventListener('blur', () => fin(true));
  });
  // перетаскивание границы между текстом и деревом
  $('#ed-split').addEventListener('pointerdown', e => {
    const body = $('#ed-body'), r = body.getBoundingClientRect(); e.target.setPointerCapture(e.pointerId);
    const mv = ev => { const fr = Math.min(0.85, Math.max(0.15, (ev.clientX - r.left) / r.width)); store.set('ed.split', fr); body.style.gridTemplateColumns = `minmax(200px,${fr}fr) 6px minmax(180px,${1 - fr}fr)`; edSize() };
    const up = () => { e.target.removeEventListener('pointermove', mv); e.target.removeEventListener('pointerup', up) };
    e.target.addEventListener('pointermove', mv); e.target.addEventListener('pointerup', up);
  });
}
function edParse(){
  if (!$('#jt') && ED.lang !== 'json') return;
  const v = $('#fs-ed').value, had = ED.perr;
  try { ED.parsed = jsonParse(v); ED.perr = null }
  catch (e) { ED.perr = {msg: e.message, pos: e.pos ?? 0} }
  const st = $('#ed-jst');
  if (st){
    if (ED.perr){ const [ln, col] = edLineCol(v, ED.perr.pos); st.className = 'ed-jst bad click'; st.textContent = `ошибка: стр ${ln}, стлб ${col} — ${ED.perr.msg}`; st.onclick = () => edReveal(ED.perr.pos, ED.perr.pos + 1) }
    else { st.className = 'ed-jst ok'; st.textContent = ED.parsed.comments ? 'JSON верный (с комментариями)' : 'JSON верный'; st.onclick = null }
  }
  if (!!had !== !!ED.perr || ED.perr) edRender();
  edTree();
}
function edNodeAt(p){
  if (!ED.parsed) return null;
  let found = null;
  const walk = (n, cur) => { if (cur === p){ found = n; return true } if (!n.ch || !p.startsWith(cur)) return false; return n.ch.some((c, i) => walk(c.v, jsonPath(cur, n.t === 'a' ? i : c.k))) };
  walk(ED.parsed.root, '$'); return found;
}
function edPathFoot(p){
  $('#jt-foot').innerHTML = `<code class="jt-path">${esc(p)}</code><button class="btn sm ghost" id="jt-cp" title="скопировать путь">⧉</button>`;
  $('#jt-cp').onclick = () => { navigator.clipboard?.writeText(p); toast('путь скопирован') };
}
function jtVal(n){
  switch (n.t){
    case 'o': return `<span class="jt-sum">{${n.ch.length}}</span>${n.ch.length ? `<span class="jt-pre">${esc(n.ch.slice(0, 4).map(c => c.k).join(', '))}${n.ch.length > 4 ? '…' : ''}</span>` : ''}`;
    case 'a': return `<span class="jt-sum">[${n.ch.length}]</span>`;
    case 's': return `<span class="jt-v ts">"${esc(n.v.length > 300 ? n.v.slice(0, 300) + '…' : n.v)}"</span>`;
    case 'n': return `<span class="jt-v tn">${n.v}</span>`;
    case 'b': return `<span class="jt-v tb jt-bool" title="клик — переключить">${n.v}</span>`;
    default: return `<span class="jt-v tb">null</span>`;
  }
}
function edTree(){
  const box = $('#jt-tree'); if (!box || ED.mode === 'text') return;
  if (!ED.parsed){ box.innerHTML = `<div class="empty">${ED.perr ? 'в JSON ошибка — дерево появится, когда её исправить' : ''}</div>`; return }
  box.classList.toggle('stale', !!ED.perr);
  const q = $('#jt-q').value.trim().toLowerCase();
  if (q){ // поиск: плоский список совпадений
    const res = [];
    const walk = (n, p, k) => { if (res.length >= 300) return;
      const hit = (k != null && String(k).toLowerCase().includes(q)) || (!n.ch && String(n.v).toLowerCase().includes(q));
      if (hit) res.push([p, n, k]);
      n.ch?.forEach((c, i) => walk(c.v, jsonPath(p, n.t === 'a' ? i : c.k), n.t === 'a' ? null : c.k)) };
    walk(ED.parsed.root, '$', null);
    box.innerHTML = res.length ? res.map(([p, n]) => `<div class="jt-r jt-hit" data-p="${esc(p)}"><span class="jt-k">${esc(p)}</span> ${jtVal(n)}</div>`).join('') + (res.length >= 300 ? '<div class="mute">показаны первые 300</div>' : '') : '<div class="empty">не найдено</div>';
    return;
  }
  const out = [];
  const row = (n, p, key, ka, d) => {
    const isBox = n.t === 'o' || n.t === 'a', open = isBox && ED.open.has(p);
    out.push(`<div class="jt-r${ED.curP === p ? ' cur' : ''}" data-p="${esc(p)}"${ka != null ? ` data-ka="${ka}"` : ''} style="padding-left:${d * 14 + 4}px">${isBox && n.ch.length ? `<span class="jt-tg">${open ? '▾' : '▸'}</span>` : '<span class="jt-tg0"></span>'}${key != null ? `<span class="${typeof key === 'number' ? 'jt-i' : 'jt-k'}">${esc(typeof key === 'number' ? key : key)}</span><span class="jt-c">:</span>` : ''}${jtVal(n)}</div>`);
    if (!open) return;
    const lim = ED.more?.[p] || 200;
    n.ch.slice(0, lim).forEach((c, i) => row(c.v, jsonPath(p, n.t === 'a' ? i : c.k), n.t === 'a' ? i : c.k, n.t === 'a' ? null : c.ka, d + 1));
    if (n.ch.length > lim) out.push(`<div class="jt-r jt-more" style="padding-left:${(d + 1) * 14 + 4}px" data-more="${esc(p)}">ещё ${n.ch.length - lim}…</div>`);
  };
  // первый показ: раскрыть корень и первый уровень
  if (!ED.treeInit){ ED.treeInit = true; const r = ED.parsed.root; if (r.ch && r.ch.length <= 40) r.ch.forEach((c, i) => { if (c.v.ch && c.v.ch.length <= 40) ED.open.add(jsonPath('$', r.t === 'a' ? i : c.k)) }) }
  row(ED.parsed.root, '$', null, null, 0);
  const st = box.scrollTop; box.innerHTML = out.join(''); box.scrollTop = st;
}
// курсор в тексте → подсветить узел дерева
let edFollowT = 0;
function edTreeFollow(){
  if (!$('#jt') || ED.mode !== 'split' || !ED.parsed || ED.perr) return;
  clearTimeout(edFollowT);
  edFollowT = setTimeout(() => {
    const pos = $('#fs-ed').selectionStart; let best = '$', chain = [];
    const walk = (n, p) => { if (!n.ch) return; n.ch.forEach((c, i) => { const s = c.ka ?? c.v.a; if (pos >= s && pos <= c.v.b){ const cp = jsonPath(p, n.t === 'a' ? i : c.k); chain.push(p); best = cp; walk(c.v, cp) } }) };
    walk(ED.parsed.root, '$');
    let changed = false; chain.forEach(p => { if (!ED.open.has(p)){ ED.open.add(p); changed = true } });
    ED.curP = best;
    if (changed) edTree();
    $$('#jt-tree .jt-r.cur').forEach(x => x.classList.remove('cur'));
    const r = [...$$('#jt-tree [data-p]')].find(x => x.dataset.p === best);
    if (r){ r.classList.add('cur'); r.scrollIntoView({block: 'nearest'}) }
    edPathFoot(best);
  }, 150);
}
async function edFormat(indent){
  const v = $('#fs-ed').value;
  if (ED.perr){ toast('сначала исправьте ошибку в JSON', true); edReveal(ED.perr.pos, ED.perr.pos + 1); return }
  if (ED.parsed?.comments && !await ask('В файле есть комментарии — при форматировании они пропадут. Продолжить?')) return;
  let out = jsonStr(v, ED.parsed.root, indent);
  if (v.endsWith('\n')) out += '\n';
  if (out === v){ toast('уже отформатировано'); return }
  edInsert(out, 0, v.length); ED.unit = indent ? '  ' : ED.unit; edParse();
}

// JSON заново из дерева: значения и ключи — как в исходнике (большие числа и экранирование не меняются)
function jsonStr(src, n, ind, d = 0){
  const nl = ind ? '\n' + ' '.repeat(ind * (d + 1)) : '', end = ind ? '\n' + ' '.repeat(ind * d) : '', sep = ind ? ': ' : ':';
  if (n.t === 'o') return n.ch.length ? '{' + n.ch.map(c => nl + src.slice(c.ka, c.kb) + sep + jsonStr(src, c.v, ind, d + 1)).join(',') + end + '}' : '{}';
  if (n.t === 'a') return n.ch.length ? '[' + n.ch.map(c => nl + jsonStr(src, c.v, ind, d + 1)).join(',') + end + ']' : '[]';
  return src.slice(n.a, n.b);
}
