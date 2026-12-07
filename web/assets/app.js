// kanbanmd — client
// Thin SPA: fetch board, render, handle DnD, edit in a side panel, live-sync via SSE.

(() => {
  const $ = (s, r = document) => r.querySelector(s);
  const h = (tag, props = {}, ...kids) => {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(props)) {
      if (k === 'class') el.className = v;
      else if (k === 'dataset') Object.assign(el.dataset, v);
      else if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2), v);
      else if (v !== undefined && v !== null && v !== false) el.setAttribute(k, v);
    }
    for (const kid of kids.flat()) {
      if (kid == null || kid === false) continue;
      el.append(kid.nodeType ? kid : document.createTextNode(kid));
    }
    return el;
  };

  // ---- state ----
  const state = {
    board: null,
    openCardId: null,
    openCardData: null,
    dirty: false,
    saveTimer: null,
    // Counter of in-flight self-initiated writes. Each write bumps this,
    // each received SSE reload event decrements it. Non-zero → suppress auto-reload.
    pendingSelf: 0,
    hub: null,
    pickerOpen: false,
  };

  const markSelfWrite = () => { state.pendingSelf++; };

  // ---- sync indicator ----
  const sync = $('#syncIndicator');
  const setSync = (s, label) => {
    sync.dataset.state = s;
    sync.querySelector('.label').textContent = label;
  };

  // ---- API ----
  const api = {
    board: () => fetch('/api/board').then((r) => r.json()),
    card:  (id) => fetch(`/api/card/${id}`).then((r) => r.json()),
    createCard: (column, title) => fetch('/api/card', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ column, title }),
    }).then((r) => r.json()),
    updateCard: (id, patch) => fetch(`/api/card/${id}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    }).then((r) => r.json()),
    deleteCard: (id) => fetch(`/api/card/${id}`, { method: 'DELETE' }),
    setLayout: (columns) => fetch('/api/layout', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ columns }),
    }),
    addColumn: (name) => fetch('/api/column', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name }),
    }),
    renameColumn: (oldName, newName) => fetch(`/api/column/${encodeURIComponent(oldName)}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: newName }),
    }),
    deleteColumn: (name) => fetch(`/api/column/${encodeURIComponent(name)}`, { method: 'DELETE' }),
    hub: () => fetch('/api/hub').then((r) => r.json()),
    switchBoard: (slug) => fetch(`/api/hub/board/${slug}/switch`, { method: 'POST' }),
    createBoard: (name) => fetch('/api/hub/board', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name }),
    }),
    renameBoard: (slug, name) => fetch(`/api/hub/board/${slug}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name }),
    }),
    deleteBoard: (slug) => fetch(`/api/hub/board/${slug}`, { method: 'DELETE' }),
  };

  // ---- render ----
  async function loadBoard() {
    const b = await api.board();
    state.board = b;
    $('#boardTitle').textContent = b.title || 'Board';
    const dir = b.dir.replace(/\/\.kanbanmd$/, '');
    $('#boardDir').textContent = dir;
    renderBoard(b);
  }

  // ---- hub / board picker ----

  async function loadHub() {
    try {
      const h = await api.hub();
      state.hub = h;
      const picker = $('#boardPicker');
      picker.style.display = h && h.boards ? 'inline-flex' : 'none';
      if (h && h.boards) {
        $('#boardPickerName').textContent = h.current;
      }
    } catch {
      // Not in hub mode — keep picker hidden
    }
  }

  function showPickerMenu(show) {
    const menu = $('#boardPickerMenu');
    if (!show) { menu.style.display = 'none'; state.pickerOpen = false; return; }
    if (!state.hub) return;
    menu.innerHTML = '';
    state.hub.boards.forEach((b) => {
      const item = h('div', { class: 'board-picker-item' + (b.current ? ' current' : '') },
        h('span', { class: 'check' }, '✓'),
        h('span', { class: 'name' }, b.name),
        h('span', { class: 'action', onclick: (e) => { e.stopPropagation(); doRename(b.slug, b.name); } }, '✎'),
        b.current ? null : h('span', { class: 'action', onclick: (e) => { e.stopPropagation(); doSwitch(b.slug); } }, '↵'),
        b.current ? null : h('span', { class: 'action danger', onclick: (e) => { e.stopPropagation(); doDelete(b.slug, b.name); } }, '×'),
      );
      menu.append(item);
    });
    menu.append(h('hr', { class: 'board-picker-divider' }));
    menu.append(h('div', { class: 'board-picker-create', onclick: () => doCreate() }, '＋ Create new board'));

    // Position below trigger
    const trigger = $('#boardPickerTrigger');
    const rect = trigger.getBoundingClientRect();
    menu.style.top = (rect.bottom + 4) + 'px';
    menu.style.left = rect.left + 'px';
    menu.style.display = 'block';
    state.pickerOpen = true;
  }

  async function doSwitch(slug) {
    if (slug === state.hub.current) return;
    showPickerMenu(false);
    await api.switchBoard(slug);
    await loadBoard();
    await loadHub();
  }

  async function doCreate() {
    const name = prompt('Board name');
    if (!name || !name.trim()) return;
    showPickerMenu(false);
    await api.createBoard(name.trim());
    await loadBoard();
    await loadHub();
  }

  async function doDelete(slug, name) {
    if (!confirm(`Delete board "${name}" and all its cards?`)) return;
    showPickerMenu(false);
    await api.deleteBoard(slug);
    await loadHub();
  }

  async function doRename(slug, oldName) {
    const name = prompt(`Rename "${oldName}" to:`);
    if (!name || !name.trim()) return;
    showPickerMenu(false);
    await api.renameBoard(slug, name.trim());
    await loadHub();
    await loadBoard();
  }

  document.addEventListener('click', (e) => {
    if (state.pickerOpen && !e.target.closest('.board-picker')) {
      showPickerMenu(false);
    }
  });

  $('#boardPickerTrigger').addEventListener('click', () => {
    showPickerMenu(!state.pickerOpen);
  });

  function renderBoard(b) {
    const root = $('#board');
    root.innerHTML = '';
    b.columns.forEach((col, i) => root.append(columnEl(col, i)));
  }

  function columnEl(col, index) {
    const body = h('div', { class: 'column-body', 'data-column': col.name });
    col.cards.forEach((c) => body.append(cardEl(c)));
    const addBtn = h('button', {
      class: 'card-add',
      onclick: () => startAddCard(col.name, body, addBtn),
    }, '＋ add card');
    body.append(addBtn);

    attachColumnDropHandlers(body);

    const titleEl = h('h2', {
      class: 'column-title',
      spellcheck: 'false',
      onclick: () => enableColumnRename(titleEl, col.name),
    }, col.name);

    return h('section', { class: 'column' },
      h('div', { class: 'column-header' },
        h('div', { class: 'column-title-wrap' },
          h('span', { class: 'column-ordinal' }, String(index + 1).padStart(2, '0')),
          titleEl,
        ),
        h('div', { class: 'column-right' },
          h('span', { class: 'column-count' }, String(col.cards.length)),
          h('div', { class: 'column-actions' },
            h('button', { title: 'Delete column', onclick: () => confirmDeleteColumn(col.name) }, '×'),
          ),
        ),
      ),
      body,
    );
  }

  function cardEl(c) {
    const complete = c.progress.total > 0 && c.progress.done === c.progress.total;
    const progressEl = c.progress.total > 0
      ? h('span', { class: 'progress-chip' + (complete ? ' complete' : '') },
          `${c.progress.done}/${c.progress.total}`)
      : null;
    const priorityEl = c.priority
      ? h('span', { class: 'priority-tag', 'data-p': c.priority }, c.priority)
      : null;

    const el = h('article', {
      class: 'card',
      draggable: 'true',
      'data-id': c.id,
      onclick: (e) => { if (!e.defaultPrevented) openCard(c.id); },
    },
      h('div', { class: 'card-title' }, c.title),
      h('div', { class: 'card-meta' },
        h('span', { class: 'card-id' }, c.id),
        h('div', { class: 'card-meta-right' }, progressEl, priorityEl),
      ),
    );

    el.addEventListener('dragstart', (e) => {
      el.classList.add('dragging');
      e.dataTransfer.effectAllowed = 'move';
      e.dataTransfer.setData('text/plain', c.id);
    });
    el.addEventListener('dragend', () => el.classList.remove('dragging'));
    return el;
  }

  function attachColumnDropHandlers(body) {
    body.addEventListener('dragover', (e) => {
      e.preventDefault();
      body.classList.add('drop-target');
      const after = getDragAfterElement(body, e.clientY);
      const dragging = document.querySelector('.card.dragging');
      if (!dragging) return;
      if (!after) body.insertBefore(dragging, body.querySelector('.card-add'));
      else body.insertBefore(dragging, after);
    });
    body.addEventListener('dragleave', (e) => {
      if (!body.contains(e.relatedTarget)) body.classList.remove('drop-target');
    });
    body.addEventListener('drop', (e) => {
      e.preventDefault();
      body.classList.remove('drop-target');
      persistLayout();
    });
  }

  function getDragAfterElement(container, y) {
    const els = [...container.querySelectorAll('.card:not(.dragging)')];
    return els.reduce((closest, child) => {
      const box = child.getBoundingClientRect();
      const offset = y - box.top - box.height / 2;
      if (offset < 0 && offset > closest.offset) return { offset, element: child };
      return closest;
    }, { offset: -Infinity }).element;
  }

  async function persistLayout() {
    const columns = [...document.querySelectorAll('.column')].map((colEl) => {
      const name = colEl.querySelector('.column-title').textContent.trim();
      const cardIds = [...colEl.querySelectorAll('.card')].map((c) => c.dataset.id);
      return { name, cardIds };
    });
    setSync('saving', 'saving');
    markSelfWrite();
    try {
      await api.setLayout(columns);
      setSync('synced', 'saved');
    } catch {
      setSync('idle', 'error');
    }
  }

  // ---- add card ----
  function startAddCard(columnName, body, addBtn) {
    const input = h('input', { placeholder: 'Card title, then Enter', autofocus: 'true' });
    const form = h('div', { class: 'card-form' }, input);
    const submit = async () => {
      const t = input.value.trim();
      form.remove();
      if (!t) return;
      markSelfWrite();
      await api.createCard(columnName, t);
      await loadBoard();
    };
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') submit();
      if (e.key === 'Escape') form.remove();
    });
    input.addEventListener('blur', submit);
    addBtn.before(form);
    input.focus();
  }

  // ---- column rename / delete ----
  function enableColumnRename(titleEl, oldName) {
    titleEl.contentEditable = 'true';
    titleEl.focus();
    const commit = async () => {
      titleEl.contentEditable = 'false';
      const newName = titleEl.textContent.trim();
      if (!newName || newName === oldName) {
        titleEl.textContent = oldName;
        return;
      }
      markSelfWrite();
      await api.renameColumn(oldName, newName);
      await loadBoard();
    };
    titleEl.addEventListener('blur', commit, { once: true });
    titleEl.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') { e.preventDefault(); titleEl.blur(); }
      if (e.key === 'Escape') { titleEl.textContent = oldName; titleEl.blur(); }
    });
  }

  async function confirmDeleteColumn(name) {
    if (!confirm(`Delete column "${name}" and all its cards?`)) return;
    markSelfWrite();
    await api.deleteColumn(name);
    await loadBoard();
  }

  $('#addColumnBtn').addEventListener('click', async () => {
    const name = prompt('Column name');
    if (!name) return;
    markSelfWrite();
    try {
      await api.addColumn(name.trim());
      await loadBoard();
    } catch (e) { alert(e.message || 'error'); }
  });

  // ---- panel ----
  const panel = $('#panel');
  const panelBackdrop = $('#panelBackdrop');
  const panelTitle = $('#panelTitle');
  const panelBody = $('#panelBody');
  const panelPreview = $('#panelPreview');
  const panelId = $('#panelId');
  const panelUpdated = $('#panelUpdated');
  const panelSaveState = $('#panelSaveState');
  const panelDelete = $('#panelDelete');
  const panelClose = $('#panelClose');
  const priorityPicker = $('#priorityPicker');

  async function openCard(id) {
    const c = await api.card(id);
    state.openCardId = id;
    state.openCardData = c;
    state.dirty = false;
    panelId.textContent = c.id;
    panelUpdated.textContent = c.updated ? `upd ${new Date(c.updated).toLocaleString()}` : '';
    panelTitle.value = c.title;
    panelBody.value = c.body || '';
    updatePreview();
    setPriorityActive(c.priority || '');
    panelSaveState.textContent = 'saved';
    document.body.classList.add('panel-open');
    panel.classList.add('open');
    panel.setAttribute('aria-hidden', 'false');
    setTimeout(() => panelTitle.focus(), 200);
  }

  function closePanel() {
    if (state.dirty) saveNow();
    state.openCardId = null;
    state.openCardData = null;
    document.body.classList.remove('panel-open');
    panel.classList.remove('open');
    panel.setAttribute('aria-hidden', 'true');
  }

  panelClose.addEventListener('click', closePanel);
  panelBackdrop.addEventListener('click', closePanel);
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && state.openCardId) closePanel();
  });

  function setPriorityActive(v) {
    priorityPicker.querySelectorAll('button').forEach((b) => {
      b.classList.toggle('active', b.dataset.value === v);
    });
  }

  priorityPicker.addEventListener('click', (e) => {
    const b = e.target.closest('button');
    if (!b) return;
    setPriorityActive(b.dataset.value);
    scheduleSave();
  });

  panelTitle.addEventListener('input', scheduleSave);
  panelBody.addEventListener('input', () => { updatePreview(); scheduleSave(); });

  // ---- paste images into the body ----
  // Insert at a caret captured BEFORE any await: panel state read at completion
  // time may already belong to another card if the user moved on mid-upload.
  function insertAtCaret(text, start, end) {
    // Keep the image on its own line unless the caret is already at one.
    const ins = (start > 0 && panelBody.value[start - 1] !== '\n' ? '\n' : '') + text
      + (end < panelBody.value.length && panelBody.value[end] !== '\n' ? '\n' : '');
    panelBody.value = panelBody.value.slice(0, start) + ins + panelBody.value.slice(end);
    const pos = start + ins.length;
    panelBody.setSelectionRange(pos, pos);
    return pos;
  }

  // Parens are excluded: the renderer's src rule stops at the first ')', so a
  // URL like https://…/Foo_(bar).png pastes as plain text instead of a broken img.
  const IMAGE_URL_RE = /^(https?:\/\/[^()\s]+?\.(?:png|jpe?g|gif|webp|svg|avif)(?:\?[^()\s]*)?(?:#[^()\s]*)?)$/i;

  panelBody.addEventListener('paste', async (e) => {
    const dt = e.clipboardData;
    if (!dt) return;
    // Clipboard holding both image files and text: the text is dropped on purpose — image pastes win.
    const files = [...dt.files].filter((f) => f.type.startsWith('image/'));
    // Capture the open card and caret before any await so an upload that
    // outlasts the panel session can't land markdown in the wrong card.
    const cardId = state.openCardId;
    let start = panelBody.selectionStart;
    let end = panelBody.selectionEnd;
    if (files.length) {
      e.preventDefault();
      const failed = [];
      for (const file of files) {
        try {
          const r = await fetch('/api/attachment', {
            method: 'POST',
            headers: { 'Content-Type': file.type },
            body: file,
          });
          if (!r.ok) throw new Error(((await r.text()) || '').trim() || `upload failed (${r.status})`);
          const j = await r.json();
          if (!j.name) throw new Error('upload failed');
          if (state.openCardId !== cardId) break; // card closed/switched during upload — discard
          insertAtCaret(`![image](attachments/${j.name})`, start, end);
          // Save per file: the panel can close mid-loop and the earlier
          // insertions must not be lost with it.
          updatePreview();
          scheduleSave();
          start = panelBody.selectionStart;
          end = start;
        } catch (err) {
          failed.push(err.message || 'upload failed');
        }
      }
      if (failed.length && state.openCardId === cardId) setSync('idle', failed.join('; '));
      return;
    }
    const text = dt.getData('text').trim();
    if (!text || /\s/.test(text)) return;
    const m = text.match(IMAGE_URL_RE);
    if (!m) return;
    e.preventDefault();
    insertAtCaret(`![image](${m[1]})`, start, end);
    updatePreview();
    scheduleSave();
  });

  panelDelete.addEventListener('click', async () => {
    if (!state.openCardId) return;
    if (!confirm('Delete this card?')) return;
    markSelfWrite();
    await api.deleteCard(state.openCardId);
    closePanel();
    await loadBoard();
  });

  function currentPatch() {
    const priorityBtn = priorityPicker.querySelector('button.active');
    return {
      title: panelTitle.value.trim() || 'Untitled',
      priority: priorityBtn ? priorityBtn.dataset.value : '',
      body: panelBody.value,
    };
  }

  function scheduleSave() {
    state.dirty = true;
    panelSaveState.textContent = 'unsaved';
    if (state.saveTimer) clearTimeout(state.saveTimer);
    state.saveTimer = setTimeout(saveNow, 650);
  }

  async function saveNow() {
    if (!state.openCardId || !state.dirty) return;
    const id = state.openCardId;
    const patch = currentPatch();
    state.dirty = false;
    state.saveTimer = null;
    setSync('saving', 'saving');
    markSelfWrite();
    panelSaveState.textContent = 'saving';
    try {
      await api.updateCard(id, patch);
      panelSaveState.textContent = 'saved';
      setSync('synced', 'saved');
      await loadBoard();
    } catch {
      panelSaveState.textContent = 'error';
      setSync('idle', 'error');
    }
  }

  // ---- markdown preview (renderer lives in markdown.js) ----
  function updatePreview() {
    panelPreview.innerHTML = Markdown.renderMarkdown(panelBody.value || '');
    // Wire up checkbox toggles to rewrite the body in place.
    panelPreview.querySelectorAll('input[type=checkbox][data-line]').forEach((cb) => {
      cb.addEventListener('change', () => {
        const lineNo = Number(cb.dataset.line);
        const lines = panelBody.value.split('\n');
        if (lineNo < 0 || lineNo >= lines.length) return;
        lines[lineNo] = cb.checked
          ? lines[lineNo].replace(/\[ \]/, '[x]')
          : lines[lineNo].replace(/\[[xX]\]/, '[ ]');
        panelBody.value = lines.join('\n');
        updatePreview();
        scheduleSave();
      });
    });
  }

  // ---- SSE live sync ----
  function connectEvents() {
    const es = new EventSource('/api/events');
    es.addEventListener('hello', () => setSync('synced', 'live'));
    es.addEventListener('reload', async () => {
      // Ignore reloads triggered by our own writes.
      if (state.pendingSelf > 0) { state.pendingSelf--; return; }
      setSync('external', 'external change');
      await loadBoard();
      setTimeout(() => setSync('synced', 'live'), 800);
    });
    es.addEventListener('switch', async () => {
      await loadBoard();
      await loadHub();
      setSync('synced', 'live');
    });
    es.onerror = () => {
      setSync('idle', 'reconnecting');
      es.close();
      setTimeout(connectEvents, 1500);
    };
  }

  // ---- boot ----
  window.addEventListener('beforeunload', () => { if (state.dirty) saveNow(); });
  loadBoard().then(() => { setSync('synced', 'live'); loadHub(); connectEvents(); });
})();
