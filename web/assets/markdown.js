// kanbanmd — markdown renderer
// Tiny, hand-rolled, enough for card bodies.
// Exposes window.Markdown with escapeHTML, renderInline, renderMarkdown.

(() => {
  function escapeHTML(s) {
    return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  }

  // Relative attachment paths are served at /attachments; absolute URLs pass through.
  function resolveImageSrc(src) {
    return src.startsWith('attachments/') ? `/${src}` : src;
  }

  function renderInline(s) {
    s = escapeHTML(s);
    s = s.replace(/`([^`]+)`/g, (_, x) => `<code>${x}</code>`);
    s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    s = s.replace(/(^|[^*])\*([^*]+)\*/g, '$1<em>$2</em>');
    // Links and images in ONE replace pass with a function replacer: a single
    // pass never rescans its own output, so a `[` inside alt/src can't start a
    // new match that swallows the closing quote/bracket of an emitted tag (XSS).
    s = s.replace(/(!?)\[([^\]]*)\]\(([^)]+)\)/g, (_, img, text, url) => img
      ? `<img src="${resolveImageSrc(url)}" alt="${text}">`
      : `<a href="${url}" target="_blank" rel="noreferrer">${text}</a>`);
    return s;
  }

  function renderMarkdown(md) {
    const out = [];
    const lines = md.split('\n');
    let i = 0;
    const flushPara = (buf) => { if (buf.length) out.push(`<p>${renderInline(buf.join(' '))}</p>`); };
    while (i < lines.length) {
      const l = lines[i];
      if (/^\s*$/.test(l)) { i++; continue; }
      // heading
      const h = l.match(/^(#{1,6})\s+(.*)$/);
      if (h) { out.push(`<h${h[1].length}>${renderInline(h[2])}</h${h[1].length}>`); i++; continue; }
      // hr
      if (/^---+$/.test(l.trim())) { out.push('<hr>'); i++; continue; }
      // fenced code
      if (/^```/.test(l.trim())) {
        const code = [];
        i++;
        while (i < lines.length && !/^```/.test(lines[i].trim())) { code.push(lines[i]); i++; }
        i++;
        out.push(`<pre><code>${escapeHTML(code.join('\n'))}</code></pre>`);
        continue;
      }
      // blockquote
      if (/^\s*>\s?/.test(l)) {
        const bq = [];
        while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
          bq.push(lines[i].replace(/^\s*>\s?/, ''));
          i++;
        }
        out.push(`<blockquote>${renderInline(bq.join(' '))}</blockquote>`);
        continue;
      }
      // table
      if (/\|/.test(l) && i + 1 < lines.length && /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$/.test(lines[i + 1])) {
        const splitCells = (row) => row.replace(/^\s*\||\|\s*$/g, '').split('|').map((c) => c.trim());
        const parseAlign = (sep) => splitCells(sep).map((c) => {
          const left = c.startsWith(':'), right = c.endsWith(':');
          return left && right ? 'center' : right ? 'right' : 'left';
        });
        const headers = splitCells(l);
        const aligns = parseAlign(lines[i + 1]);
        i += 2;
        const rows = [];
        while (i < lines.length && /\|/.test(lines[i]) && !/^\s*$/.test(lines[i])) {
          rows.push(splitCells(lines[i]));
          i++;
        }
        const ths = headers.map((h, ci) =>
          `<th${aligns[ci] !== 'left' ? ` style="text-align:${aligns[ci]}"` : ''}>${renderInline(h)}</th>`
        ).join('');
        const bodyRows = rows.map((cells) =>
          '<tr>' + cells.map((c, ci) =>
            `<td${aligns[ci] !== 'left' ? ` style="text-align:${aligns[ci]}"` : ''}>${renderInline(c)}</td>`
          ).join('') + '</tr>'
        ).join('\n');
        out.push(`<table><thead><tr>${ths}</tr></thead>\n<tbody>\n${bodyRows}\n</tbody></table>`);
        continue;
      }
      // list
      if (/^\s*[-*]\s+/.test(l)) {
        const items = [];
        while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
          const m = lines[i].match(/^(\s*)[-*]\s+(.*)$/);
          const content = m[2];
          const task = content.match(/^\[( |x|X)\]\s*(.*)$/);
          if (task) {
            const done = task[1].toLowerCase() === 'x';
            items.push(
              `<li class="task ${done ? 'done' : ''}">` +
                `<input type="checkbox" ${done ? 'checked' : ''} data-line="${i}">` +
                `<span>${renderInline(task[2])}</span>` +
              `</li>`
            );
          } else {
            items.push(`<li>${renderInline(content)}</li>`);
          }
          i++;
        }
        out.push(`<ul>${items.join('')}</ul>`);
        continue;
      }
      // paragraph
      const buf = [];
      while (i < lines.length && !/^\s*$/.test(lines[i]) && !/^#{1,6}\s+/.test(lines[i]) && !/^\s*[-*]\s+/.test(lines[i]) && !/^```/.test(lines[i].trim()) && !/^\s*>\s?/.test(lines[i])) {
        buf.push(lines[i]); i++;
      }
      flushPara(buf);
    }
    return out.join('\n');
  }

  window.Markdown = { escapeHTML, renderInline, renderMarkdown };
})();
