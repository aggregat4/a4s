// Notes prototype core: note store, ranked full-text search, tag tree, tag
// suggestions, and the note pane with a styled, always-editable Markdown editor.
// Design reference only: persistence is localStorage; the real app uses
// IndexedDB, CRDTs and sync (see ../specs/notes-spec.md).
(() => {
  const LS_KEY = 'notes-prototype-v1';

  // ---------- store ----------
  const load = () => {
    try { return JSON.parse(localStorage.getItem(LS_KEY)) || {}; } catch { return {}; }
  };
  let local = Object.assign({ added: [], edits: {}, deleted: [], opens: {} }, load());
  const save = () => { try { localStorage.setItem(LS_KEY, JSON.stringify(local)); } catch { /* ignore */ } };

  // As the spec's import rule: a front-matter title that the text does not
  // start with becomes the first line, so the title always lives in the text.
  for (const n of window.NOTES) {
    const norm = t => t.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '');
    const first = n.body.split('\n').find(l => l.trim()) || '';
    if (n.title && norm(first) !== norm(n.title)) n.body = `# ${n.title}\n\n${n.body}`;
  }

  let notes = [];
  const listeners = new Set();
  const rebuild = () => {
    const del = new Set(local.deleted);
    notes = [...local.added, ...window.NOTES]
      .filter(n => !del.has(n.id))
      .map(n => Object.assign({}, n, local.edits[n.id] || {}));
    buildIndex();
    listeners.forEach(fn => fn());
  };

  const deviceName = () => {
    const ua = navigator.userAgent;
    if (/iPad|Tablet/.test(ua)) return 'tablet';
    if (/Mobi|Android|iPhone/.test(ua)) return 'phone';
    return 'desktop';
  };

  // Tag rules (spec §4.2): `#` at line start or after whitespace, then a letter
  // in any script, then letters, digits, `-`, `_` or `/`. Hex colours such as
  // #F0C674 are not tags. Code is not excluded here; the real parser skips
  // code spans and fenced blocks.
  const TAG_RE = /(?<=^|\s)#(\p{L}[\p{L}\p{N}_/-]*)/gu;
  const isHexColour = t => /^(?=.*\d)([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i.test(t);
  const inlineTags = text => [...new Set([...text.matchAll(TAG_RE)]
    .map(m => m[1].replace(/\/+$/, '').toLowerCase())
    .filter(t => t && !isHexColour(t)))];

  const titleFrom = body => (body.split('\n').find(l => l.trim()) || 'Untitled')
    .replace(/^#+\s*/, '').slice(0, 80).trim();

  // Sample notes carry only text: derive title and tags from it, as the real
  // app does. Notes extracted from a vault also bring their folder tags.
  for (const n of window.NOTES) {
    n.title ||= titleFrom(n.body);
    n.tags = [...new Set([...(n.tags || []), ...inlineTags(n.body)])];
  }

  const createNote = (text, { tags = [], context = null } = {}) => {
    const now = new Date();
    const body = text.trim();
    const urls = body.match(/https?:\/\/\S+/g) || [];
    const note = {
      id: 'local-' + crypto.randomUUID(),
      title: titleFrom(body),
      body,
      tags: [...new Set([...tags, ...inlineTags(body)])],
      created: now.toISOString(),
      modified: now.toISOString(),
      device: deviceName(),
      tz: Intl.DateTimeFormat().resolvedOptions().timeZone,
      source: urls.length && urls[0].length > body.length - 20 ? 'link' : 'typed',
      context,
    };
    local.added.unshift(note);
    save(); rebuild();
    return note;
  };

  const updateNote = (id, patch) => {
    const added = local.added.find(n => n.id === id);
    const full = Object.assign({}, patch, { modified: new Date().toISOString() });
    if (added) Object.assign(added, full);
    else local.edits[id] = Object.assign({}, local.edits[id] || {}, full);
    save(); rebuild();
  };

  const deleteNote = id => { local.deleted.push(id); save(); rebuild(); };
  const markOpened = id => { local.opens[id] = Date.now(); save(); };
  const reset = () => { local = { added: [], edits: {}, deleted: [], opens: {} }; save(); rebuild(); };

  // ---------- search (BM25 + prefix + recency/frecency boost) ----------
  // Words are runs of letters and digits in any script. Each word is
  // lowercased and folded: a few letters become their usual spelling
  // (ß → ss), then accents are removed (ü → u), so "grosse" finds "Größe".
  const WORD_RE = /[\p{L}\p{N}]+/gu;
  const FOLD = { 'ß': 'ss', 'æ': 'ae', 'ø': 'o', 'œ': 'oe', 'ł': 'l', 'đ': 'd', 'þ': 'th' };
  const fold = w => w.toLowerCase().replace(/[ßæøœłđþ]/g, c => FOLD[c])
    .normalize('NFKD').replace(/\p{M}/gu, '');
  const tokenize = s => ((s || '').match(WORD_RE) || []).map(fold).filter(Boolean);
  // Words in text whose folded form starts with one of the query terms
  const matchingWords = (text, terms) => [...text.matchAll(WORD_RE)]
    .filter(m => { const w = fold(m[0]); return terms.some(t => w.startsWith(t)); });

  let index = { postings: new Map(), vocab: [], lens: [], avg: 1 };
  const FIELD_WEIGHT = { title: 3, tags: 2, body: 1 };

  function buildIndex() {
    const postings = new Map();
    const lens = [];
    notes.forEach((n, i) => {
      let len = 0;
      const add = (text, w) => tokenize(text).forEach(t => {
        len += w;
        let p = postings.get(t);
        if (!p) postings.set(t, p = new Map());
        p.set(i, (p.get(i) || 0) + w);
      });
      add(n.title, FIELD_WEIGHT.title);
      add(n.tags.join(' '), FIELD_WEIGHT.tags);
      add(n.body, FIELD_WEIGHT.body);
      lens.push(len || 1);
    });
    index = { postings, vocab: [...postings.keys()].sort(), lens, avg: lens.reduce((a, b) => a + b, 0) / (lens.length || 1) };
  }

  const expand = term => {
    // exact term plus vocabulary terms with this prefix (for search-as-you-type)
    const out = [];
    const { vocab } = index;
    let lo = 0, hi = vocab.length;
    while (lo < hi) { const m = (lo + hi) >> 1; if (vocab[m] < term) lo = m + 1; else hi = m; }
    for (let i = lo; i < vocab.length && vocab[i].startsWith(term) && out.length < 60; i++) {
      out.push([vocab[i], vocab[i] === term ? 1 : 0.6]);
    }
    return out;
  };

  const parseQuery = q => {
    const f = { terms: [], tags: [], before: null, after: null, untagged: false, raw: q };
    for (const part of q.trim().split(/\s+/).filter(Boolean)) {
      let m;
      if ((m = part.match(/^#(.+)/))) f.tags.push(m[1].toLowerCase());
      else if ((m = part.match(/^before:(\d{4}(-\d{2}(-\d{2})?)?)$/))) f.before = m[1];
      else if ((m = part.match(/^after:(\d{4}(-\d{2}(-\d{2})?)?)$/))) f.after = m[1];
      else if (part === 'is:untagged') f.untagged = true;
      else f.terms.push(...tokenize(part));
    }
    return f;
  };

  const hasTag = (n, t) => n.tags.some(x => x === t || x.startsWith(t + '/'));

  const passes = (n, f) =>
    f.tags.every(t => hasTag(n, t)) &&
    (!f.untagged || n.tags.length === 0) &&
    (!f.before || n.created.slice(0, f.before.length) < f.before) &&
    (!f.after || n.created.slice(0, f.after.length) > f.after);

  const search = (q, { sort = 'relevance' } = {}) => {
    const t0 = performance.now();
    const f = parseQuery(q);
    let results;
    if (!f.terms.length) {
      results = notes.filter(n => passes(n, f)).map(n => ({ note: n, score: 0 }));
    } else {
      const N = notes.length, k1 = 1.2, b = 0.75;
      let scores = null;
      for (const term of f.terms) {
        const termScores = new Map();
        for (const [v, w] of expand(term)) {
          const p = index.postings.get(v);
          const idf = Math.log(1 + (N - p.size + 0.5) / (p.size + 0.5));
          for (const [doc, tf] of p) {
            const s = w * idf * (tf * (k1 + 1)) / (tf + k1 * (1 - b + b * index.lens[doc] / index.avg));
            termScores.set(doc, Math.max(termScores.get(doc) || 0, s));
          }
        }
        // AND semantics across query terms
        if (scores === null) scores = termScores;
        else {
          const next = new Map();
          for (const [doc, s] of scores) if (termScores.has(doc)) next.set(doc, s + termScores.get(doc));
          scores = next;
        }
      }
      const now = Date.now();
      results = [...scores].map(([doc, s]) => {
        const n = notes[doc];
        const ageDays = (now - Date.parse(n.modified)) / 864e5;
        const opened = local.opens[n.id] ? (now - local.opens[n.id]) / 864e5 : Infinity;
        const boost = 1 + 0.25 * Math.exp(-ageDays / 180) + 0.35 * Math.exp(-opened / 14);
        return { note: n, score: s * boost };
      }).filter(r => passes(r.note, f));
    }
    if (sort === 'relevance' && f.terms.length) results.sort((a, b) => b.score - a.score);
    else if (sort === 'oldest') results.sort((a, b) => a.note.created.localeCompare(b.note.created));
    else results.sort((a, b) => b.note.created.localeCompare(a.note.created));
    results.forEach(r => { r.snippet = snippet(r.note, f.terms); });
    return { results, ms: performance.now() - t0, filter: f };
  };

  // ---------- rendering helpers ----------
  const esc = s => String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

  const highlight = (text, terms) => {
    if (!terms.length) return esc(text);
    let out = '', last = 0;
    for (const m of matchingWords(text, terms)) {
      out += esc(text.slice(last, m.index)) + '<mark>' + esc(m[0]) + '</mark>';
      last = m.index + m[0].length;
    }
    return out + esc(text.slice(last));
  };

  function snippet(n, terms) {
    const plain = n.body.replace(/[#*`>_[\]]+/g, ' ').replace(/\s+/g, ' ').trim();
    if (!plain) return '';
    let at = 0;
    if (terms.length) {
      const [first] = matchingWords(plain, terms);
      if (first) at = Math.max(0, first.index - 50);
    }
    const s = (at > 0 ? '…' : '') + plain.slice(at, at + 170) + (plain.length > at + 170 ? '…' : '');
    return highlight(s, terms);
  }

  const fmt = {
    date: iso => new Date(iso).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' }),
    dateTime: iso => new Date(iso).toLocaleString(undefined, { weekday: 'short', year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }),
    time: iso => new Date(iso).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }),
    day: iso => new Date(iso).toLocaleDateString(undefined, { weekday: 'long', year: 'numeric', month: 'long', day: 'numeric' }),
    rel: iso => {
      const d = (Date.now() - Date.parse(iso)) / 1000;
      if (d < 60) return 'just now';
      if (d < 3600) return Math.floor(d / 60) + ' min ago';
      if (d < 86400) return Math.floor(d / 3600) + ' h ago';
      if (d < 86400 * 30) return Math.floor(d / 86400) + ' d ago';
      return fmt.date(iso);
    },
  };

  // ---------- tag tree ----------
  const tagTree = list => {
    const root = { name: '', path: '', ids: new Set(), children: new Map() };
    for (const n of list) for (const t of n.tags) {
      let node = root, path = '';
      for (const part of t.split('/')) {
        path = path ? path + '/' + part : part;
        if (!node.children.has(part)) node.children.set(part, { name: part, path, ids: new Set(), children: new Map() });
        node = node.children.get(part);
        node.ids.add(n.id);
      }
    }
    return root;
  };
  const allTags = () => {
    const s = new Set();
    for (const n of notes) for (const t of n.tags) { const p = t.split('/'); p.forEach((_, i) => s.add(p.slice(0, i + 1).join('/'))); }
    return [...s].sort();
  };

  // Tags of the most similar notes, as suggestions for an untagged note
  const suggestTags = (note, limit = 5) => {
    const text = note.title + ' ' + note.body;
    const counts = new Map();
    for (const t of tokenize(text)) counts.set(t, (counts.get(t) || 0) + 1);
    const N = notes.length;
    const top = [...counts].filter(([t]) => t.length > 2 && index.postings.has(t))
      .map(([t, c]) => [t, c * Math.log(N / index.postings.get(t).size)])
      .sort((a, b) => b[1] - a[1]).slice(0, 8).map(([t]) => t);
    const scores = new Map();
    for (const t of top) {
      const p = index.postings.get(t);
      for (const [doc, tf] of p) {
        const other = notes[doc];
        if (other.id === note.id) continue;
        for (const tag of other.tags) scores.set(tag, (scores.get(tag) || 0) + tf / p.size);
      }
    }
    return [...scores].sort((a, b) => b[1] - a[1]).slice(0, limit).map(([t]) => t);
  };

  // ---------- note detail / editor component ----------
  const el = (tag, cls, html) => { const e = document.createElement(tag); if (cls) e.className = cls; if (html != null) e.innerHTML = html; return e; };

  const tagChips = (tags, { onRemove } = {}) => tags.map(t =>
    `<span class="chip">#${esc(t)}${onRemove ? `<button type="button" class="chip-x" data-remove="${esc(t)}" aria-label="Remove tag ${esc(t)}">×</button>` : ''}</span>`).join('');

  const metaLine = n => [
    `<span title="Created">${esc(fmt.dateTime(n.created))}</span>`,
    n.modified !== n.created ? `<span title="Modified">edited ${esc(fmt.rel(n.modified))}</span>` : '',
    n.device ? `<span title="Device">${esc(n.device)}</span>` : '',
    n.tz ? `<span title="Time zone">${esc(n.tz)}</span>` : '',
    n.context ? `<span title="Context when created">from ${esc(n.context)}</span>` : '',
  ].filter(Boolean).join('<span class="sep" aria-hidden="true">·</span>');

  // ---------- styled Markdown editor (always editable) ----------
  // The text is the model. Every edit is applied to the text and the editor is
  // re-rendered with Markdown styling; syntax characters stay visible but
  // faded. Stands in for the CodeMirror editor of the real app.
  const INLINE_RE = /(`[^`\n]+`)|(\*\*[^*\n]+\*\*)|(\[\[[^\]\n]+\]\])|(\[[^\]\n]+\]\([^)\s]+\))|(https?:\/\/[^\s)<>]+)|((?<=^|\s)#\p{L}[\p{L}\p{N}_/-]*)/giu;

  const inlineHtml = (raw, terms) => {
    const plain = s => highlight(s, terms);
    const mk = s => `<span class="md-mark">${esc(s)}</span>`;
    let out = '', last = 0;
    for (const m of raw.matchAll(INLINE_RE)) {
      const t = m[0];
      out += plain(raw.slice(last, m.index));
      if (m[1]) out += `<code class="md-code">${mk('`')}${esc(t.slice(1, -1))}${mk('`')}</code>`;
      else if (m[2]) out += `<strong>${mk('**')}${plain(t.slice(2, -2))}${mk('**')}</strong>`;
      else if (m[3]) out += `<span class="md-wikilink">${mk('[[')}${esc(t.slice(2, -2))}${mk(']]')}</span>`;
      else if (m[4]) { const i = t.indexOf(']('); out += `<span class="md-link" data-href="${esc(t.slice(i + 2, -1))}" title="Ctrl+click to open">${mk('[')}${plain(t.slice(1, i))}${mk(t.slice(i))}</span>`; }
      else if (m[5]) out += `<span class="md-url" data-href="${esc(t)}" title="Ctrl+click to open">${esc(t)}</span>`;
      else if (m[6]) out += isHexColour(t.slice(1)) ? plain(t) : `<span class="md-tag">${esc(t)}</span>`;
      last = m.index + t.length;
    }
    return out + plain(raw.slice(last));
  };

  const renderMarkdownLines = (text, terms) => {
    let fence = false;
    return text.split('\n').map((l, i) => {
      let cls = 'md-line', inner, m;
      if (/^\s*```/.test(l)) { cls += ' md-fence'; inner = `<span class="md-mark">${esc(l)}</span>`; fence = !fence; }
      else if (fence) { cls += ' md-codeblock'; inner = esc(l); }
      else if ((m = l.match(/^(#{1,6}\s+)(.*)$/))) { cls += ` md-h md-h${Math.min(m[1].trim().length, 3)}`; inner = `<span class="md-mark">${esc(m[1])}</span>${inlineHtml(m[2], terms)}`; }
      else if ((m = l.match(/^(\s*)([-*+]|\d+[.)])(\s+)(\[[ xX]\]\s+)?(.*)$/))) {
        cls += ' md-li';
        inner = esc(m[1]) + `<span class="md-bullet">${esc(m[2])}</span>${esc(m[3])}` + (m[4] ? `<span class="md-mark">${esc(m[4])}</span>` : '') + inlineHtml(m[5], terms);
      }
      else if ((m = l.match(/^(>\s?)(.*)$/))) { cls += ' md-quote'; inner = `<span class="md-mark">${esc(m[1])}</span>${inlineHtml(m[2], terms)}`; }
      else inner = inlineHtml(l, terms);
      if (i === 0) cls += ' md-title';
      return `<div class="${cls}">${inner || '<br>'}</div>`;
    }).join('');
  };

  const createEditor = (host, initial, { terms = [], onChange } = {}) => {
    const ed = document.createElement('div');
    ed.className = 'md-editor';
    ed.contentEditable = 'true';
    ed.spellcheck = true;
    ed.setAttribute('role', 'textbox');
    ed.setAttribute('aria-multiline', 'true');
    ed.setAttribute('aria-label', 'Note text');
    host.append(ed);

    let text = initial;
    let timer = null, dirty = false;
    const undoStack = [], redoStack = [];
    let lastPush = 0;

    const render = () => { ed.innerHTML = renderMarkdownLines(text, terms); };
    const lineStarts = () => { const s = [0]; for (let i = 0; i < text.length; i++) if (text[i] === '\n') s.push(i + 1); return s; };

    const toOffset = (node, off) => {
      if (node === ed) { const starts = lineStarts(); return off >= ed.children.length ? text.length : starts[off]; }
      let line = node;
      while (line && line.parentNode !== ed) line = line.parentNode;
      if (!line) return text.length;
      const idx = [...ed.children].indexOf(line);
      const r = document.createRange();
      r.selectNodeContents(line);
      r.setEnd(node, off);
      return lineStarts()[idx] + r.toString().length;
    };

    const toDom = off => {
      const starts = lineStarts();
      let idx = starts.length - 1;
      while (idx > 0 && starts[idx] > off) idx--;
      const line = ed.children[idx];
      let rest = off - starts[idx];
      const walker = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
      let n, lastNode = null;
      while ((n = walker.nextNode())) {
        if (rest <= n.length) return [n, rest];
        rest -= n.length; lastNode = n;
      }
      return lastNode ? [lastNode, lastNode.length] : [line, 0];
    };

    const selection = () => {
      const s = getSelection();
      if (!s.rangeCount || !ed.contains(s.anchorNode)) return [text.length, text.length];
      const r = s.getRangeAt(0);
      const a = toOffset(r.startContainer, r.startOffset), b = toOffset(r.endContainer, r.endOffset);
      return [Math.min(a, b), Math.max(a, b)];
    };

    const setCaret = off => {
      const [n, o] = toDom(off);
      const s = getSelection();
      s.removeAllRanges();
      const r = document.createRange();
      r.setStart(n, o); r.collapse(true);
      s.addRange(r);
    };

    const changed = () => {
      dirty = true;
      clearTimeout(timer);
      timer = setTimeout(flush, 400);
    };
    function flush() { clearTimeout(timer); if (dirty) { dirty = false; onChange?.(text); } }

    const apply = (start, end, insert, { coalesce = false } = {}) => {
      const now = Date.now();
      if (!coalesce || now - lastPush > 1000) undoStack.push({ text, caret: start });
      lastPush = coalesce ? now : 0;
      redoStack.length = 0;
      text = text.slice(0, start) + insert + text.slice(end);
      render();
      setCaret(start + insert.length);
      changed();
    };

    const restore = (from, to) => {
      const st = from.pop();
      if (!st) return;
      to.push({ text, caret: selection()[0] });
      text = st.text; render(); setCaret(Math.min(st.caret, text.length)); changed();
    };

    const prevCp = i => (i >= 2 && /[\uDC00-\uDFFF]/.test(text[i - 1]) ? i - 2 : i - 1);
    const nextCp = i => (/[\uD800-\uDBFF]/.test(text[i]) ? i + 2 : i + 1);

    ed.addEventListener('beforeinput', e => {
      const [s, t] = selection();
      const data = e.data ?? e.dataTransfer?.getData('text/plain') ?? '';
      switch (e.inputType) {
        case 'insertText': case 'insertReplacementText':
          e.preventDefault(); apply(s, t, data, { coalesce: true }); break;
        case 'insertFromPaste': case 'insertFromDrop':
          e.preventDefault(); apply(s, t, data.replace(/\r\n?/g, '\n')); break;
        case 'insertParagraph': case 'insertLineBreak': {
          e.preventDefault();
          // continue lists; an empty list item ends the list
          const lineStart = text.lastIndexOf('\n', s - 1) + 1;
          const line = text.slice(lineStart, s);
          const m = line.match(/^(\s*)([-*+]|\d+[.)])(\s+)(\[[ xX]\]\s+)?/);
          if (m && line.length === m[0].length) apply(lineStart, t, '');
          else if (m) {
            const num = /^\d+/.test(m[2]) ? (parseInt(m[2], 10) + 1) + m[2].slice(-1) : m[2];
            apply(s, t, '\n' + m[1] + num + m[3] + (m[4] ? '[ ] ' : ''));
          } else apply(s, t, '\n');
          break;
        }
        case 'deleteContentBackward':
          e.preventDefault(); if (s !== t) apply(s, t, ''); else if (s > 0) apply(prevCp(s), s, ''); break;
        case 'deleteContentForward':
          e.preventDefault(); if (s !== t) apply(s, t, ''); else if (s < text.length) apply(s, nextCp(s), ''); break;
        case 'deleteWordBackward':
          e.preventDefault(); if (s !== t) apply(s, t, ''); else apply(s - text.slice(0, s).match(/\s*[^\s]*$/)[0].length, s, ''); break;
        case 'deleteWordForward':
          e.preventDefault(); if (s !== t) apply(s, t, ''); else apply(s, s + text.slice(s).match(/^\s*[^\s]*/)[0].length, ''); break;
        case 'deleteSoftLineBackward': case 'deleteHardLineBackward':
          e.preventDefault(); apply(s !== t ? s : text.lastIndexOf('\n', s - 1) + 1, t, ''); break;
        case 'deleteByCut': case 'deleteByDrag': case 'deleteContent':
          e.preventDefault(); apply(s, t, ''); break;
        case 'historyUndo': e.preventDefault(); restore(undoStack, redoStack); break;
        case 'historyRedo': e.preventDefault(); restore(redoStack, undoStack); break;
        default:
          if (e.inputType.startsWith('format')) e.preventDefault();
          // composition (mobile keyboards) runs natively; see compositionend
      }
    });

    ed.addEventListener('compositionend', () => {
      const [s] = selection();
      const fromDom = [...ed.childNodes].map(n => n.textContent).join('\n');
      if (fromDom !== text) { undoStack.push({ text, caret: s }); text = fromDom; render(); setCaret(Math.min(s, text.length)); changed(); }
    });

    ed.addEventListener('keydown', e => {
      const mod = e.ctrlKey || e.metaKey;
      if (mod && e.key.toLowerCase() === 'z') { e.preventDefault(); e.shiftKey ? restore(redoStack, undoStack) : restore(undoStack, redoStack); }
      else if (mod && e.key.toLowerCase() === 'y') { e.preventDefault(); restore(redoStack, undoStack); }
      else if (e.key === 'Escape') ed.blur();
    });

    ed.addEventListener('click', e => {
      const link = e.target.closest('[data-href]');
      if (link && (e.ctrlKey || e.metaKey)) { e.preventDefault(); window.open(link.dataset.href, '_blank', 'noopener'); }
    });
    ed.addEventListener('blur', flush);

    render();
    return {
      el: ed,
      flush,
      focusEnd: () => { ed.focus(); setCaret(text.length); },
    };
  };

  // Renders a note into `host`: the editor, then tags, metadata and Trash in a
  // footer, so the top of the pane is the note itself.
  const renderDetail = (host, note, { onBack, onDeleted, onSaved, startEditing = false, terms = [] } = {}) => {
    host._editor?.flush();
    host._editor = null;
    host.innerHTML = '';
    if (!note) { host.append(el('div', 'empty', '<p>Select a note</p>')); return; }
    markOpened(note.id);
    const opts = { onBack, onDeleted, onSaved, terms };
    const wrap = el('article', 'detail');
    wrap.innerHTML = `
      ${onBack ? '<button type="button" class="btn ghost back" data-act="back" aria-label="Back to list">← Back</button>' : ''}
      <div class="editor-host"></div>
      <footer class="detail-foot">
        <div class="detail-tags">${tagChips(note.tags, { onRemove: true })}
          <form class="tag-add"><input name="tag" list="all-tags" placeholder="add tag, e.g. house/garden" aria-label="Add tag" autocomplete="off"></form>
        </div>
        <div class="foot-row">
          <p class="meta">${metaLine(note)}</p>
          <div class="trash-zone">
            <button type="button" class="btn small" data-act="trash-ask">Move to Trash…</button>
            <span class="trash-confirm" hidden>
              <span>Move this note to Trash?</span>
              <button type="button" class="btn small danger" data-act="trash-yes">Move to Trash</button>
              <button type="button" class="btn small" data-act="trash-no">Cancel</button>
            </span>
          </div>
        </div>
      </footer>`;
    host.append(wrap);
    ensureTagList();

    const editor = createEditor(wrap.querySelector('.editor-host'), note.body, {
      terms,
      onChange: text => {
        const n = current(note.id);
        const fieldTags = n.tags.filter(t => !inlineTags(n.body).includes(t));
        updateNote(note.id, { body: text, title: titleFrom(text), tags: [...new Set([...fieldTags, ...inlineTags(text)])] });
        onSaved?.(current(note.id));
      },
    });
    host._editor = editor;
    if (startEditing) editor.focusEnd();

    const rerender = () => renderDetail(host, current(note.id), opts);
    wrap.addEventListener('click', e => {
      const act = e.target.closest('[data-act]')?.dataset.act;
      const rm = e.target.closest('[data-remove]')?.dataset.remove;
      const ask = wrap.querySelector('[data-act="trash-ask"]'), confirmBox = wrap.querySelector('.trash-confirm');
      if (act === 'back') { editor.flush(); onBack(); }
      if (act === 'trash-ask') { ask.hidden = true; confirmBox.hidden = false; confirmBox.querySelector('[data-act="trash-no"]').focus(); }
      if (act === 'trash-no') { ask.hidden = false; confirmBox.hidden = true; }
      if (act === 'trash-yes') { editor.flush(); host._editor = null; deleteNote(note.id); onDeleted?.(); }
      if (rm) { editor.flush(); updateNote(note.id, { tags: current(note.id).tags.filter(t => t !== rm) }); onSaved?.(current(note.id)); rerender(); }
    });
    wrap.querySelector('.tag-add').addEventListener('submit', e => {
      e.preventDefault();
      const v = e.target.tag.value.trim().replace(/^#/, '').toLowerCase();
      if (v) { editor.flush(); updateNote(note.id, { tags: [...new Set([...current(note.id).tags, v])] }); onSaved?.(current(note.id)); rerender(); }
    });
  };

  const current = id => notes.find(n => n.id === id);
  const ensureTagList = () => {
    let dl = document.getElementById('all-tags');
    if (!dl) { dl = document.createElement('datalist'); dl.id = 'all-tags'; document.body.append(dl); }
    dl.innerHTML = allTags().map(t => `<option value="${esc(t)}">`).join('');
  };

  rebuild();

  window.Proto = {
    get notes() { return notes; }, onChange: fn => listeners.add(fn), current,
    search, parseQuery, tagTree, allTags, suggestTags, createNote, updateNote, deleteNote,
    renderDetail, highlight, esc, fmt, tagChips, metaLine, deviceName, inlineTags, ensureTagList,
  };
})();
