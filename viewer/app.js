// Ortel viewer: reads window.ORTEL_DATA (written by `ortel build-site` or served by `ortel serve`) and draws the
// map as nested boxes you open in place, with arrows routed to the nearest box on screen. Plain JS, no build step.
{
  const D = window.ORTEL_DATA;
  const $ = (s) => document.querySelector(s);
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const KIND_ORDER = ['system', 'container', 'component', 'interface', 'datastore', 'infra_resource', 'external', 'actor'];
  const KIND_NAME = { system: 'system', container: 'container', component: 'component', interface: 'interface', datastore: 'datastore', infra_resource: 'infrastructure', external: 'external system', actor: 'person' };
  const GROUP_NAME = { container: 'Containers', component: 'Components', interface: 'Interfaces', datastore: 'Datastores', infra_resource: 'Infrastructure' };
  const store = {
    get(k, d) { try { const v = localStorage.getItem('ortel:' + k); return v == null ? d : JSON.parse(v); } catch { return d; } },
    set(k, v) { try { localStorage.setItem('ortel:' + k, JSON.stringify(v)); } catch { /* storage off: fine */ } },
  };

  if (!D || !Array.isArray(D.elements)) {
    $('#boxes').innerHTML = '<p class="empty">No map data found. Build the site with <code>ortel build-site</code> or run <code>ortel serve</code>.</p>';
  } else {
    start();
  }

  function start() {
    const byId = new Map(D.elements.map((e) => [e.id, e]));
    const kids = new Map();
    const order = (a, b) => KIND_ORDER.indexOf(a.kind) - KIND_ORDER.indexOf(b.kind) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id);
    for (const e of [...D.elements].sort(order)) {
      const p = e.parent || '';
      if (!kids.has(p)) kids.set(p, []);
      kids.get(p).push(e.id);
    }
    const children = (id) => kids.get(id) || [];
    const ancestors = (id) => { const out = []; for (let p = byId.get(id)?.parent; p; p = byId.get(p)?.parent) out.push(p); return out; };
    const isAncestor = (a, b) => ancestors(b).includes(a);
    const filesOf = new Map();
    for (const f of D.files || []) if (f.owner) { if (!filesOf.has(f.owner)) filesOf.set(f.owner, []); filesOf.get(f.owner).push(f); }

    const scope = (D.project?.name || 'x') + ':' + (D.repo?.commit || '');
    const tops = children('');
    let open = new Set(store.get('open:' + scope, tops.filter((id) => byId.get(id).kind === 'system')));
    let sel = '';
    let edgeSel = null;
    const tDerived = $('#t-derived'), tDeploy = $('#t-deploy');
    tDerived.checked = store.get('derived', false);
    tDeploy.checked = store.get('deploy', false);

    // Header.
    $('#pname').textContent = D.project?.title || D.project?.name || 'Ortel';
    document.title = ($('#pname').textContent) + ' map';
    const short = (D.repo?.commit || '').slice(0, 12);
    $('#repo').innerHTML = esc(D.repo?.id || '') + (short ? ' at ' + (D.repo.web ? `<a href="${esc(D.repo.web)}" target="_blank" rel="noopener">${esc(short)}</a>` : esc(short)) : '');

    // Boxes.
    function boxHTML(id) {
      const e = byId.get(id);
      const cs = children(id);
      const isOpen = cs.length > 0 && open.has(id);
      const meta = [KIND_NAME[e.kind] || e.kind];
      if (e.filesTotal) meta.push(e.filesTotal + (e.filesTotal === 1 ? ' file' : ' files'));
      if (cs.length && !isOpen) meta.push(cs.length + ' inside');
      let h = `<div class="box k-${esc(e.kind)}${isOpen ? ' open' : ''}${id === sel ? ' sel' : ''}" data-id="${esc(id)}" style="--k:var(--c-${esc(e.kind)})">`;
      h += `<div class="hd"><button type="button" class="tw${cs.length ? '' : ' leaf'}" aria-label="${isOpen ? 'Close' : 'Open'} ${esc(e.name)}" aria-expanded="${isOpen}">${isOpen ? '▾' : '▸'}</button>`;
      h += `<span class="nm" title="${esc(e.summary)}">${esc(e.name)}</span><span class="meta">${esc(meta.join(' · '))}</span></div>`;
      if (isOpen) {
        h += '<div class="kids">';
        const groups = new Map();
        for (const c of cs) { const k = byId.get(c).kind; if (!groups.has(k)) groups.set(k, []); groups.get(k).push(c); }
        for (const [k, ids] of groups) {
          h += `<div class="grp">${groups.size > 1 || e.kind === 'system' ? `<p class="lbl">${esc(GROUP_NAME[k] || k)}</p>` : ''}${ids.map(boxHTML).join('')}</div>`;
        }
        h += '</div>';
      }
      return h + '</div>';
    }

    function render() {
      const lane = (label, ids) => ids.length ? `<div class="lane">${label ? `<p class="lbl">${esc(label)}</p>` : ''}${ids.map(boxHTML).join('')}</div>` : '';
      const by = (k) => tops.filter((id) => byId.get(id).kind === k);
      const rest = tops.filter((id) => !['actor', 'external'].includes(byId.get(id).kind));
      $('#boxes').innerHTML = lane('People', by('actor')) + lane('', rest) + lane('External systems', by('external')) || '<p class="empty">The map has no elements.</p>';
      store.set('open:' + scope, [...open]);
      drawEdges();
    }

    // Edges: every map relation (and, if asked, every derived arrow) is drawn between the nearest boxes on screen.
    function visible(id) {
      for (let x = id; x; x = byId.get(x)?.parent) {
        const anc = ancestors(x);
        if (anc.every((a) => open.has(a))) return x;
      }
      return '';
    }
    function edgeList() {
      const list = [];
      for (const r of D.relations || []) {
        if (r.kind === 'deploys' && !tDeploy.checked) continue;
        list.push({ type: r.kind === 'deploys' ? 'deploys' : 'rel', r });
      }
      if (tDerived.checked) for (const d of D.derived || []) list.push({ type: 'derived', r: d });
      const agg = new Map();
      for (const it of list) {
        const a = visible(it.r.from), b = visible(it.r.to);
        if (!a || !b || a === b || isAncestor(a, b) || isAncestor(b, a)) continue;
        const k = a + '\n' + b + '\n' + it.type;
        if (!agg.has(k)) agg.set(k, { a, b, type: it.type, items: [] });
        agg.get(k).items.push(it);
      }
      return [...agg.values()];
    }
    let edges = [];
    function drawEdges() {
      const svg = $('#edges');
      const stage = $('#stage').getBoundingClientRect();
      const rects = new Map();
      for (const el of document.querySelectorAll('.box')) {
        const r = el.querySelector('.hd').getBoundingClientRect();
        const full = el.getBoundingClientRect();
        // Open boxes connect at their header; closed ones at the whole box.
        const use = el.classList.contains('open') ? r : full;
        rects.set(el.dataset.id, { x: use.left - stage.left, y: use.top - stage.top, w: use.width, h: use.height });
      }
      edges = edgeList();
      const touches = (g) => sel && g.items.some((it) => [it.r.from, it.r.to].some((x) => x === sel || isAncestor(sel, x)));
      let h = '<defs>' + ['soft', 'hot'].map((n) => `<marker id="m-${n}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0L10,5L0,10z" fill="${n === 'hot' ? 'var(--accent)' : 'var(--soft)'}"/></marker>`).join('') + '</defs>';
      edges.forEach((g, i) => {
        const A = rects.get(g.a), B = rects.get(g.b);
        if (!A || !B) return;
        const ca = { x: A.x + A.w / 2, y: A.y + A.h / 2 }, cb = { x: B.x + B.w / 2, y: B.y + B.h / 2 };
        const p1 = border(A, ca, cb), p2 = border(B, cb, ca);
        const dx = p2.x - p1.x, dy = p2.y - p1.y, len = Math.hypot(dx, dy) || 1;
        const bend = Math.min(60, len * 0.15);
        const mx = (p1.x + p2.x) / 2 - (dy / len) * bend, my = (p1.y + p2.y) / 2 + (dx / len) * bend;
        const d = `M${p1.x.toFixed(1)},${p1.y.toFixed(1)}Q${mx.toFixed(1)},${my.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`;
        const hot = edgeSel === i || touches(g);
        const cls = `e ${g.type === 'derived' ? 'derived' : g.type === 'deploys' ? 'deploys' : ''}${hot ? ' hot' : (sel || edgeSel != null) ? ' cold' : ''}`;
        const tip = g.items.map((it) => `${byId.get(it.r.from)?.name || it.r.from} ${it.type === 'derived' ? it.r.kind : it.r.kind} ${byId.get(it.r.to)?.name || it.r.to}`).join('\n');
        h += `<path class="${cls}" d="${d}" marker-end="url(#m-${hot ? 'hot' : 'soft'})"/>`;
        h += `<path class="hit" data-edge="${i}" d="${d}"><title>${esc(tip)}</title></path>`;
        if (g.items.length > 1) h += `<text class="n" x="${(0.25 * p1.x + 0.5 * mx + 0.25 * p2.x).toFixed(1)}" y="${(0.25 * p1.y + 0.5 * my + 0.25 * p2.y + 4).toFixed(1)}" text-anchor="middle">${g.items.length}</text>`;
      });
      svg.innerHTML = h;
      for (const el of document.querySelectorAll('.box')) {
        const id = el.dataset.id;
        el.classList.toggle('sel', id === sel);
      }
    }
    function border(R, c, t) {
      const dx = t.x - c.x, dy = t.y - c.y;
      if (!dx && !dy) return c;
      const s = Math.min(dx ? (R.w / 2) / Math.abs(dx) : Infinity, dy ? (R.h / 2) / Math.abs(dy) : Infinity);
      return { x: c.x + dx * s, y: c.y + dy * s };
    }

    // Panel.
    const kindChip = (e) => `<span class="kind" style="--k:var(--c-${esc(e.kind)})">${esc(KIND_NAME[e.kind] || e.kind)}</span>`;
    const elLink = (id) => { const e = byId.get(id); return `<a class="el" data-go="${esc(id)}" href="#${esc(id)}">${esc(e ? e.name : id)}</a>`; };
    const fileURL = (p, lines) => {
      if (!D.repo?.web) return '';
      let u = D.repo.web + p.split('/').map(encodeURIComponent).join('/');
      if (lines) {
        const [a, b] = String(lines).split('-');
        u += '#L' + a + (b ? (D.repo.lineStyle === 'gitlab' ? '-' + b : '-L' + b) : '');
      }
      return u;
    };
    const fileLink = (p, lines) => {
      const u = fileURL(p, lines);
      const label = esc(p) + (lines ? ':' + esc(lines) : '');
      return u ? `<a href="${esc(u)}" target="_blank" rel="noopener"><code>${label}</code></a>` : `<code>${label}</code>`;
    };
    const evList = (ev) => ev && ev.length ? `<ul class="ev">${ev.map((x) => `<li>${fileLink(x.path, x.lines)}${x.fact ? ` <code>${esc(x.fact)}</code>` : ''}${x.note ? ' ' + esc(x.note) : ''}</li>`).join('')}</ul>` : '';
    function md(s) {
      const inline = (t) => esc(t).replace(/`([^`]+)`/g, '<code>$1</code>').replace(/\*\*([^*]+)\*\*/g, '<b>$1</b>');
      return s.split(/\n{2,}/).map((block) => {
        const lines = block.split('\n');
        if (lines.every((l) => /^\s*[-*] /.test(l))) return '<ul>' + lines.map((l) => '<li>' + inline(l.replace(/^\s*[-*] /, '')) + '</li>').join('') + '</ul>';
        return '<p>' + inline(block) + '</p>';
      }).join('');
    }
    function relItem(r, dir) {
      const other = dir === 'out' ? r.to : r.from;
      const verb = dir === 'out' ? r.kind : r.kind + ' this, from';
      return `<li><span class="rk">${esc(verb)}${r.protocol ? ' · ' + esc(r.protocol) : ''}${r.inferred ? ' · inferred' : ''}</span><br>${elLink(other)}${r.summary ? '<br>' + esc(r.summary) : ''}${evList(r.evidence)}</li>`;
    }
    function derivedItem(d, dir) {
      const other = dir === 'out' ? d.to : d.from;
      return `<li><span class="rk">${esc(d.kind === 'grpc' ? 'gRPC client of' : 'imports code of')}${dir === 'in' ? ' this, from' : ''}</span><br>${elLink(other)}<br><code>${esc(d.labels.join(', '))}</code>${evList(d.evidence)}</li>`;
    }
    function fileTree(list, limit) {
      const shown = list.slice(0, limit);
      let h = '<ul class="files">', dir = null;
      for (const f of shown) {
        const i = f.path.lastIndexOf('/');
        const d = i < 0 ? '' : f.path.slice(0, i + 1);
        if (d !== dir) { dir = d; if (d) h += `<li class="dir">${esc(d)}</li>`; }
        const u = fileURL(f.path);
        const name = esc(f.path.slice(i + 1));
        h += `<li>${u ? `<a href="${esc(u)}" target="_blank" rel="noopener">${name}</a>` : name}${f.lang ? ` <span class="lang">${esc(f.lang)}</span>` : ''}</li>`;
      }
      h += '</ul>';
      if (list.length > shown.length) h += `<button type="button" class="more" data-more="${list.length}">Show all ${list.length} files</button>`;
      return h;
    }
    function section(title, body) { return body ? `<h2>${esc(title)}</h2>${body}` : ''; }
    const chips = (xs) => xs && xs.length ? `<div class="chips">${xs.map((x) => `<span class="chip">${esc(x)}</span>`).join('')}</div>` : '';

    function elementPage(id, fileLimit) {
      const e = byId.get(id);
      const crumbs = ancestors(id).reverse().map(elLink).join(' <span>›</span> ');
      let h = `<div class="crumb">${crumbs || '&nbsp;'}</div><h1>${esc(e.name)}</h1><p>${kindChip(e)}<code class="id">${esc(e.id)}</code></p>`;
      h += `<p>${esc(e.summary)}</p>`;
      if (e.details) h += `<div class="md">${md(e.details)}</div>`;
      h += chips(e.tech);
      const outs = (D.relations || []).filter((r) => r.from === id), ins = (D.relations || []).filter((r) => r.to === id);
      h += section('Uses', outs.length ? `<ul class="rl">${outs.map((r) => relItem(r, 'out')).join('')}</ul>` : '');
      h += section('Used by', ins.length ? `<ul class="rl">${ins.map((r) => relItem(r, 'in')).join('')}</ul>` : '');
      const cs = children(id);
      h += section('Inside', cs.length ? `<ul class="rl">${cs.map((c) => `<li>${kindChip(byId.get(c))}${elLink(c)}<br>${esc(byId.get(c).summary)}</li>`).join('')}</ul>` : '');
      const facts = [];
      if (e.langs) facts.push(`<p>Languages: ${Object.entries(e.langs).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([l, n]) => `${esc(l)} ${n}`).join(', ')}</p>`);
      if (e.units?.length) facts.push(`<p>Build and deploy units:</p>${chips(e.units.map((u) => `${u.kind} ${u.name}`))}`);
      if (e.serves?.length) facts.push(`<p>Serves gRPC:</p>${chips(e.serves)}`);
      if (e.calls?.length) facts.push(`<p>Calls gRPC:</p>${chips(e.calls)}`);
      if (e.routes?.length) facts.push(`<p>HTTP routes:</p>${chips(e.routes)}`);
      if (e.env?.length) facts.push(`<p>Reads environment variables:</p>${chips(e.env)}`);
      h += section('From the code', facts.join(''));
      const dOut = (D.derived || []).filter((d) => d.from === id), dIn = (D.derived || []).filter((d) => d.to === id);
      h += section('Arrows found in the code', dOut.length + dIn.length ? `<ul class="rl">${dOut.map((d) => derivedItem(d, 'out')).join('')}${dIn.map((d) => derivedItem(d, 'in')).join('')}</ul>` : '');
      h += section('Owns', e.paths?.length ? chips(e.paths) : '');
      const fl = filesOf.get(id) || [];
      h += section(`Files (${fl.length}${e.filesTotal > fl.length ? `, ${e.filesTotal} with what is inside` : ''})`, fl.length ? fileTree(fl, fileLimit) : '');
      h += section('Evidence', evList(e.evidence));
      return h;
    }
    function edgePage(g) {
      let h = `<div class="crumb"><a data-go="" href="#">Overview</a></div><h1>${esc(byId.get(g.a).name)} → ${esc(byId.get(g.b).name)}</h1>`;
      h += `<p>${g.items.length === 1 ? 'One arrow' : g.items.length + ' arrows'} between these boxes${g.type === 'derived' ? ', found in the code' : ''}.</p><ul class="rl">`;
      for (const it of g.items) {
        const r = it.r;
        h += `<li>${elLink(r.from)} <span class="rk">${esc(it.type === 'derived' ? (r.kind === 'grpc' ? 'gRPC client of' : 'imports code of') : r.kind)}${r.protocol ? ' · ' + esc(r.protocol) : ''}</span> ${elLink(r.to)}`;
        if (r.summary) h += '<br>' + esc(r.summary);
        if (r.labels) h += `<br><code>${esc(r.labels.join(', '))}</code>`;
        h += evList(r.evidence) + '</li>';
      }
      return h + '</ul>';
    }
    function overview() {
      const n = (k) => D.elements.filter((e) => e.kind === k).length;
      const unplaced = (D.files || []).filter((f) => !f.owner).length;
      let h = `<h1>${esc(D.project?.title || D.project?.name || 'Map')}</h1>`;
      h += `<p>The map of ${esc(D.repo?.id || 'the repository')}${short ? ' at ' + esc(short) : ''}. Click a box to read about it; use ▸ to open it in place.</p>`;
      h += '<div class="stats">' + [['containers', n('container')], ['datastores', n('datastore')], ['interfaces', n('interface')], ['relations', (D.relations || []).length], ['files', (D.files || []).length]].map(([l, v]) => `<div><b>${v}</b>${esc(l)}</div>`).join('') + '</div>';
      h += `<p class="key"><svg width="34" height="8"><path d="M0,4H34" stroke="var(--soft)" stroke-width="1.6"/></svg>relation from the map &nbsp; <svg width="34" height="8"><path d="M0,4H34" stroke="var(--c-interface)" stroke-width="1.6" stroke-dasharray="5 4"/></svg>found in the code &nbsp; <svg width="34" height="8"><path d="M0,4H34" stroke="var(--c-infra_resource)" stroke-width="1.6" stroke-dasharray="2 3"/></svg>deploys</p>`;
      if (unplaced) h += `<p>${unplaced} files belong to no element.</p>`;
      const a = D.analysis || {};
      h += section('How this map was made', `<p>Written by an agent following brief <code>${esc(a.brief || '?')}</code> in job <code>${esc(a.job || '?')}</code>${a.tool ? `, ortel ${esc(a.tool)}` : ''}. Every relation and element cites the files it comes from; the CLI checked them against the facts.</p>`);
      h += section('Top level', `<ul class="rl">${tops.map((id) => `<li>${kindChip(byId.get(id))}${elLink(id)}<br>${esc(byId.get(id).summary)}</li>`).join('')}</ul>`);
      return h;
    }
    function showPanel(fileLimit = 150) {
      const p = $('#panel');
      if (edgeSel != null && edges[edgeSel]) p.innerHTML = edgePage(edges[edgeSel]);
      else if (sel && byId.has(sel)) p.innerHTML = elementPage(sel, fileLimit);
      else p.innerHTML = overview();
      p.scrollTop = 0;
    }

    function select(id, reveal) {
      sel = byId.has(id) ? id : '';
      edgeSel = null;
      if (sel && reveal) {
        let changed = false;
        for (const a of ancestors(sel)) if (!open.has(a)) { open.add(a); changed = true; }
        if (changed) render();
      }
      drawEdges();
      showPanel();
      if (sel && reveal) document.querySelector(`.box[data-id="${CSS.escape(sel)}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      const want = sel ? '#' + sel : '';
      if (location.hash !== want) history.replaceState(null, '', want || location.pathname + location.search);
    }

    // Events.
    $('#boxes').addEventListener('click', (ev) => {
      const box = ev.target.closest('.box');
      if (!box) return;
      const id = box.dataset.id;
      if (ev.target.closest('.tw')) {
        open.has(id) ? open.delete(id) : open.add(id);
        render();
        return;
      }
      if (ev.target.closest('.hd')) select(id === sel ? '' : id, false);
    });
    $('#boxes').addEventListener('dblclick', (ev) => {
      const box = ev.target.closest('.box');
      if (!box || !children(box.dataset.id).length || ev.target.closest('.tw')) return;
      const id = box.dataset.id;
      open.has(id) ? open.delete(id) : open.add(id);
      render();
    });
    $('#edges').addEventListener('click', (ev) => {
      const t = ev.target.closest('[data-edge]');
      if (!t) return;
      edgeSel = Number(t.dataset.edge);
      sel = '';
      drawEdges();
      showPanel();
    });
    $('#panel').addEventListener('click', (ev) => {
      const a = ev.target.closest('[data-go]');
      if (a) { ev.preventDefault(); select(a.dataset.go, true); return; }
      const m = ev.target.closest('[data-more]');
      if (m) showPanel(Number(m.dataset.more));
    });
    for (const t of [tDerived, tDeploy]) t.addEventListener('change', () => { store.set('derived', tDerived.checked); store.set('deploy', tDeploy.checked); edgeSel = null; drawEdges(); showPanel(); });
    $('#b-all').addEventListener('click', () => { open = new Set(D.elements.filter((e) => children(e.id).length).map((e) => e.id)); render(); });
    $('#b-none').addEventListener('click', () => { open = new Set(tops.filter((id) => byId.get(id).kind === 'system')); render(); });
    document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape' && document.activeElement !== $('#q')) select('', false); });
    window.addEventListener('hashchange', () => select(decodeURIComponent(location.hash.slice(1)), true));
    const ro = new ResizeObserver(() => drawEdges());
    ro.observe($('#boxes'));

    // Search: element names, ids and summaries, then files (which jump to their owner).
    const q = $('#q'), hits = $('#hits');
    let found = [], cur = 0;
    function search() {
      const s = q.value.trim().toLowerCase();
      if (!s) { hits.hidden = true; return; }
      const els = D.elements.filter((e) => (e.name + ' ' + e.id + ' ' + (e.tech || []).join(' ')).toLowerCase().includes(s))
        .concat(D.elements.filter((e) => !(e.name + ' ' + e.id).toLowerCase().includes(s) && e.summary.toLowerCase().includes(s)));
      const fs = (D.files || []).filter((f) => f.owner && f.path.toLowerCase().includes(s)).slice(0, 20);
      found = [...new Set(els)].slice(0, 20).map((e) => ({ id: e.id, h: `${esc(e.name)}<small>${esc(KIND_NAME[e.kind] || e.kind)} · ${esc(e.id)}</small>` }))
        .concat(fs.map((f) => ({ id: f.owner, h: `<code>${esc(f.path)}</code><small>in ${esc(byId.get(f.owner)?.name || f.owner)}</small>` })));
      cur = 0;
      hits.innerHTML = found.length ? found.map((x, i) => `<button type="button" data-i="${i}" class="${i === cur ? 'on' : ''}">${x.h}</button>`).join('') : '<p class="empty" style="padding:8px 12px;margin:0">Nothing matches.</p>';
      hits.hidden = false;
    }
    q.addEventListener('input', search);
    q.addEventListener('keydown', (ev) => {
      if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
        ev.preventDefault();
        if (!found.length) return;
        cur = (cur + (ev.key === 'ArrowDown' ? 1 : found.length - 1)) % found.length;
        hits.querySelectorAll('button').forEach((b, i) => b.classList.toggle('on', i === cur));
      } else if (ev.key === 'Enter' && found[cur]) {
        select(found[cur].id, true); hits.hidden = true;
      } else if (ev.key === 'Escape') { q.value = ''; hits.hidden = true; }
    });
    hits.addEventListener('click', (ev) => { const b = ev.target.closest('[data-i]'); if (b) { select(found[Number(b.dataset.i)].id, true); hits.hidden = true; } });
    document.addEventListener('click', (ev) => { if (!ev.target.closest('#find')) hits.hidden = true; });

    render();
    const first = decodeURIComponent(location.hash.slice(1));
    if (first && byId.has(first)) select(first, true); else showPanel();
  }
}
