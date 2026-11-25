// Notes prototype: the hybrid layout (search, date list, tag tree, inbox
// triage, capture). Design reference only.
(() => {
  const P = Proto;
  const $ = id => document.getElementById(id);
  const main = $('main'), list = $('list'), detail = $('detail'), q = $('q');
  const dlg = $('capture'), cform = $('capture-form');
  const state = { scope: 'all', tag: null, sel: null, expanded: new Set(), extraTags: [] };
  let shown = []; // ids in list order
  // one pane at a time (phone and mid widths): list and note are separate views
  const narrow = () => matchMedia('(width <= 1100px)').matches;
  const typing = () => ['TEXTAREA', 'INPUT', 'SELECT'].includes(document.activeElement.tagName) || document.activeElement.isContentEditable || dlg.open;

  // ---------- sidebar ----------
  const renderSidebar = () => {
    const notes = P.notes;
    const inbox = notes.filter(n => !n.tags.length).length;
    $('inbox-badge').textContent = inbox;
    const fixed = (key, label, count) =>
      `<li class="tree-item"><span class="tree-toggle"></span><button type="button" class="tree-link" data-scope="${key}" aria-current="${state.scope === key}">${label}<span class="count">${count}</span></button></li>`;
    $('fixed').innerHTML = fixed('inbox', 'Inbox', inbox) + fixed('all', 'All notes', notes.length);
    const node = n => {
      const kids = [...n.children.values()].sort((a, b) => a.name.localeCompare(b.name));
      const open = state.expanded.has(n.path) || (state.tag || '').startsWith(n.path + '/');
      return `<li>
        <div class="tree-item">
          ${kids.length ? `<button type="button" class="tree-toggle" data-toggle="${P.esc(n.path)}" aria-expanded="${open}" aria-label="Expand ${P.esc(n.name)}">${open ? '▾' : '▸'}</button>` : '<span class="tree-toggle"></span>'}
          <button type="button" class="tree-link" data-tag="${P.esc(n.path)}" aria-current="${state.scope === 'tag' && state.tag === n.path}">${P.esc(n.name)}<span class="count">${n.ids.size}</span></button>
        </div>
        ${kids.length && open ? `<ul>${kids.map(node).join('')}</ul>` : ''}
      </li>`;
    };
    $('tree').innerHTML = [...P.tagTree(notes).children.values()].sort((a, b) => a.name.localeCompare(b.name)).map(node).join('');
  };

  // ---------- list ----------
  const row = (note, snippet, terms, timeOnly) => `
    <button type="button" class="note-row" role="option" data-id="${note.id}" aria-selected="${state.sel === note.id}">
      <div class="row-title"><span>${P.highlight(note.title, terms)}</span><span class="row-date">${timeOnly ? P.fmt.time(note.created) : P.esc(P.fmt.date(note.created))}</span></div>
      ${snippet ? `<div class="row-snippet">${snippet}</div>` : ''}
      <div class="row-tags">${P.tagChips(note.tags)}</div>
    </button>`;

  const renderList = () => {
    const scopeQ = state.scope === 'inbox' ? 'is:untagged ' : state.scope === 'tag' ? `#${state.tag} ` : '';
    const pick = $('sort').value;
    const hasTerms = P.parseQuery(q.value).terms.length > 0;
    // Inbox is worked oldest-first; elsewhere newest-first unless searching
    const sort = pick !== 'auto' ? pick : hasTerms ? 'relevance' : state.scope === 'inbox' ? 'oldest' : 'newest';
    const { results, ms, filter } = P.search(scopeQ + q.value, { sort });
    shown = results.map(r => r.note.id);
    const label = state.scope === 'inbox' ? 'Inbox' : state.scope === 'tag' ? '#' + state.tag : 'All notes';
    $('scope').textContent = `${label} · ${results.length} · ${ms.toFixed(1)} ms`;

    let html = '';
    if (sort === 'relevance') {
      html = results.map(r => row(r.note, r.snippet, filter.terms, false)).join('');
    } else {
      let month = '', day = '';
      for (const r of results) {
        const d = new Date(r.note.created);
        const m = d.toLocaleDateString(undefined, { year: 'numeric', month: 'long' });
        if (m !== month) { month = m; html += `<h3 class="month-head">${m}</h3>`; }
        if (d.toDateString() !== day) { day = d.toDateString(); html += `<div class="day-head">${P.esc(P.fmt.day(r.note.created))}</div>`; }
        html += row(r.note, r.snippet, filter.terms, true);
      }
    }
    list.innerHTML = html || `<div class="empty"><p>${state.scope === 'inbox' ? 'Inbox is empty. 🎉'
      : state.scope === 'tag' && q.value.trim() ? `No matches in #${P.esc(state.tag)}.<br><button type="button" class="btn" data-act="search-all">Search all notes</button>`
      : 'No matching notes.'}</p></div>`;
    if (state.sel && !shown.includes(state.sel)) state.sel = null;
    if (!state.sel && shown.length && !narrow()) select(shown[0], { scroll: false });
    else renderRight();
    return filter;
  };

  // ---------- right pane: detail, plus triage tools in the inbox ----------
  const renderRight = () => {
    const note = state.sel && P.current(state.sel);
    const triage = state.scope === 'inbox' && note && !note.tags.length;
    $('triage').hidden = !triage;
    if (triage) {
      $('progress').textContent = `${shown.indexOf(note.id) + 1} of ${shown.length}`;
      const sugg = P.suggestTags(note);
      $('suggestions').innerHTML = sugg.length
        ? 'Suggested: ' + sugg.map((t, i) => `<button type="button" class="chip chip-suggest" data-suggest="${P.esc(t)}"><kbd>${i + 1}</kbd> #${P.esc(t)}</button>`).join('')
        : '<span class="meta">No suggestions — type a tag.</span>';
      $('tag-form').tag.value = '';
    }
    if (!note) { detail.innerHTML = '<div class="empty"><p>Press <kbd>/</kbd> to search, <kbd>n</kbd> for a new note.</p></div>'; return; }
    P.renderDetail(detail, note, {
      terms: P.parseQuery(q.value).terms,
      onBack: () => { main.dataset.view = 'list'; },
      onDeleted: () => { state.sel = nextId(note.id); renderAll(); },
      // keep the list row's title in step with the first line of the note
      onSaved: n => { const t = list.querySelector(`[data-id="${n.id}"] .row-title span`); if (t) t.textContent = n.title; },
    });
  };

  const select = (id, { scroll = true } = {}) => {
    state.sel = id;
    list.querySelectorAll('[data-id]').forEach(b => b.setAttribute('aria-selected', b.dataset.id === id));
    if (scroll) list.querySelector(`[data-id="${id}"]`)?.scrollIntoView({ block: 'nearest' });
    renderRight();
  };
  const nextId = id => { const i = shown.indexOf(id); return shown[i + 1] || shown[i - 1] || null; };
  const move = d => {
    if (!shown.length) return;
    const i = shown.indexOf(state.sel);
    select(shown[Math.max(0, Math.min(shown.length - 1, i + d))]);
  };

  const renderAll = () => { renderSidebar(); renderList(); };
  P.onChange(renderSidebar);

  const setScope = (scope, tag = null) => {
    state.scope = scope; state.tag = tag; state.sel = null;
    if (scope === 'inbox') q.value = ''; // the inbox is for sorting; searching leaves it
    if (tag) state.expanded.add(tag);
    main.dataset.view = 'list';
    renderAll();
    list.scrollTop = 0;
    // With one pane, opening the Inbox goes straight into sorting its oldest
    // note; the list is one step back.
    if (scope === 'inbox' && narrow() && shown.length) { select(shown[0]); main.dataset.view = 'detail'; }
  };

  // ---------- triage actions ----------
  const applyTag = tag => {
    const id = state.sel;
    tag = tag.trim().replace(/^#/, '').toLowerCase();
    if (!id || !tag) return;
    const after = nextId(id);
    P.updateNote(id, { tags: [...new Set([...P.current(id).tags, tag])] });
    state.sel = after;
    renderList();
  };
  const skip = () => { const n = nextId(state.sel); if (n && shown.indexOf(n) > shown.indexOf(state.sel)) select(n); };

  // ---------- capture ----------
  const contextTag = () => state.scope === 'tag' ? state.tag : null;
  const updateStamp = () => {
    const tags = [...new Set([...state.extraTags, ...P.inlineTags(cform.text.value)])];
    $('stamp').textContent = `${P.fmt.dateTime(new Date().toISOString())} · ${Intl.DateTimeFormat().resolvedOptions().timeZone} · ${P.deviceName()} · `
      + (tags.length ? tags.map(t => '#' + t).join(' ') : 'goes to Inbox');
    const ctx = contextTag();
    $('ctx-suggest').innerHTML = ctx
      ? (state.extraTags.includes(ctx)
        ? `<span class="chip">#${P.esc(ctx)}<button type="button" class="chip-x" data-act="drop-ctx" aria-label="Remove tag">×</button></span>`
        : `<button type="button" class="chip chip-suggest" data-act="add-ctx">+ #${P.esc(ctx)}</button>`)
      : '';
  };
  const openCapture = () => {
    state.extraTags = [];
    dlg.showModal();
    cform.text.focus();
    updateStamp();
  };
  const saveCapture = () => {
    const text = cform.text.value;
    if (!text.trim()) return dlg.close();
    const n = P.createNote(text, { tags: state.extraTags, context: state.scope === 'tag' ? '#' + state.tag : state.scope });
    cform.text.value = '';
    dlg.close();
    // Show the new note where it now lives
    if (!n.tags.length && state.scope !== 'inbox' && state.scope !== 'all') state.scope = 'all';
    q.value = '';
    state.sel = n.id;
    renderAll();
    select(n.id);
    if (narrow()) main.dataset.view = 'detail';
  };

  // ---------- events ----------
  $('fixed').addEventListener('click', e => { const b = e.target.closest('[data-scope]'); if (b) setScope(b.dataset.scope); });
  $('tree').addEventListener('click', e => {
    const t = e.target.closest('[data-toggle]');
    if (t) { const p = t.dataset.toggle; state.expanded.has(p) ? state.expanded.delete(p) : state.expanded.add(p); return renderSidebar(); }
    const l = e.target.closest('[data-tag]');
    if (l) setScope('tag', l.dataset.tag);
  });
  list.addEventListener('click', e => {
    const b = e.target.closest('[data-id]');
    if (b) { select(b.dataset.id, { scroll: false }); main.dataset.view = 'detail'; }
  });
  q.addEventListener('input', () => {
    // Search covers all notes; the inbox is for sorting, not a search scope
    if (state.scope === 'inbox' && q.value.trim()) { state.scope = 'all'; renderSidebar(); }
    state.sel = null; renderList(); list.scrollTop = 0;
  });
  q.addEventListener('keydown', e => {
    if (e.key === 'ArrowDown') { e.preventDefault(); move(1); }
    if (e.key === 'ArrowUp') { e.preventDefault(); move(-1); }
    if (e.key === 'Enter' && state.sel) { e.preventDefault(); main.dataset.view = 'detail'; detail.querySelector('.md-editor')?.focus(); }
  });
  $('search-form').addEventListener('submit', e => e.preventDefault());
  $('sort').addEventListener('change', () => { renderList(); list.scrollTop = 0; });
  $('suggestions').addEventListener('click', e => { const c = e.target.closest('[data-suggest]'); if (c) applyTag(c.dataset.suggest); });
  $('tag-form').addEventListener('submit', e => { e.preventDefault(); applyTag(e.target.tag.value); });

  cform.addEventListener('submit', e => { e.preventDefault(); saveCapture(); });
  cform.text.addEventListener('keydown', e => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); saveCapture(); } });
  cform.text.addEventListener('input', updateStamp);
  dlg.addEventListener('click', e => { if (e.target === dlg) dlg.close(); }); // click on backdrop; draft is kept

  document.addEventListener('click', e => {
    const act = e.target.closest('[data-act]')?.dataset.act;
    if (act === 'capture') openCapture();
    if (act === 'close-capture') dlg.close();
    if (act === 'add-ctx') { state.extraTags.push(contextTag()); updateStamp(); cform.text.focus(); }
    if (act === 'drop-ctx') { state.extraTags = state.extraTags.filter(t => t !== contextTag()); updateStamp(); cform.text.focus(); }
    if (act === 'skip') skip();
    if (act === 'go-list') main.dataset.view = 'list';
    if (act === 'go-tags') main.dataset.view = 'tags';
    if (act === 'go-inbox') setScope('inbox');
    if (act === 'search-all') { state.scope = 'all'; state.tag = null; renderAll(); }
  });
  document.addEventListener('keydown', e => {
    if (typing()) { if (e.key === 'Escape' && document.activeElement === q) { q.value = ''; renderList(); q.blur(); } return; }
    if (e.key === '/') { e.preventDefault(); q.focus(); q.select(); }
    else if (e.key === 'n') { e.preventDefault(); openCapture(); }
    else if (e.key === 'i') setScope('inbox');
    else if (e.key === 'j' || e.key === 'ArrowDown') { e.preventDefault(); move(1); }
    else if (e.key === 'k' || e.key === 'ArrowUp') { e.preventDefault(); move(-1); }
    else if (!$('triage').hidden) {
      const btns = [...$('suggestions').querySelectorAll('[data-suggest]')];
      if (/^[1-5]$/.test(e.key) && btns[e.key - 1]) applyTag(btns[e.key - 1].dataset.suggest);
      if (e.key === 's') skip();
      if (e.key === 't') { e.preventDefault(); $('tag-form').tag.focus(); }
    }
  });
  setInterval(() => { if (dlg.open) updateStamp(); }, 30000);

  P.ensureTagList();
  renderAll();
})();
