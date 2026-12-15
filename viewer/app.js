// Ortel viewer: reads window.ORTEL_DATA (written by `ortel build-site` or served by `ortel serve`) and draws the map
// on a canvas you pan and zoom. Cards open in place; the layout (vendor/elk.bundled.js, the Eclipse Layout Kernel)
// layers them along the arrows and routes the arrows at right angles. Plain JS, no build step.
{
  const D = window.ORTEL_DATA;
  const $ = (s) => document.querySelector(s);
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const KIND_ORDER = ['system', 'container', 'component', 'interface', 'datastore', 'infra_resource', 'external', 'actor', 'file', 'symbol', 'folder'];
  const KIND_NAME = { system: 'System', container: 'Container', component: 'Component', interface: 'Interface', datastore: 'Datastore', infra_resource: 'Infrastructure', external: 'External system', actor: 'Person', folder: 'Folder', file: 'File', symbol: 'Declaration' };
  const SYM_SHOWN = 8;
  // How a declaration's kind reads: code that runs when its file loads is a declaration of kind module; the
  // blocks of API definitions and infrastructure files read by what they are.
  const DECL_NAMES = {
    module: 'top-level code', 'proto-service': 'gRPC service', 'proto-rpc': 'rpc', 'http-route': 'HTTP route', 'proto-message': 'message', 'proto-enum': 'enum',
    'tf-resource': 'Terraform resource', 'tf-data': 'Terraform data source', 'tf-module': 'Terraform module', 'tf-provider': 'Terraform provider',
    'tf-variable': 'Terraform variable', 'tf-output': 'Terraform output', 'workflow-job': 'CI job',
    'k8s-object': 'Kubernetes object', 'k8s-patch': 'kustomize patch', 'build-artifact': 'skaffold artifact', 'docker-stage': 'build stage',
  };
  const declName = (k) => DECL_NAMES[k] || k || '';
  // Icons for declarations with a special role (worked out in internal/view: Role).
  const ROLES = {
    entry: ['where the program starts', '<path d="M5 2.5v11l9-5.5z"/>'],
    init: ['runs when its package loads', '<path d="M9.5 1 3 9.5h4.5L6.5 15 13 6.5H8.5z"/>'],
    constructor: ['constructor: builds an instance', '<path d="M8 1.5 14 5v6l-6 3.5L2 11V5z" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"/><path d="M2.5 5.2 8 8.4l5.5-3.2M8 8.4V14" fill="none" stroke="currentColor" stroke-width="1.4"/>'],
    test: ['test', '<path d="M2.5 8.5 6.5 12.5 13.5 4" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/>'],
  };
  const roleIcon = (r) => (ROLES[r] ? `<svg class="role r-${r}" viewBox="0 0 16 16" role="img" aria-label="${ROLES[r][0]}"><title>${ROLES[r][0]}</title>${ROLES[r][1]}</svg>` : '');
  const CARD_W = 250;
  const store = {
    get(k, d) { try { const v = localStorage.getItem('ortel:' + k); return v == null ? d : JSON.parse(v); } catch { return d; } },
    set(k, v) { try { localStorage.setItem('ortel:' + k, JSON.stringify(v)); } catch { /* storage off: fine */ } },
  };

  if (!D || !Array.isArray(D.elements)) {
    $('#status').textContent = 'No map data found. Build the site with `ortel build-site` or run `ortel serve`.';
  } else if (typeof ELK === 'undefined') {
    $('#status').textContent = 'The layout engine (vendor/elk.bundled.js) did not load.';
  } else {
    start();
  }

  function start() {
    const elk = new ELK();
    // Map elements and the code level below them (folders and files) share one tree.
    const code = (D.code || []).map((c) => ({ ...c, code: true, summary: '' }));
    const byId = new Map([...D.elements, ...code].map((e) => [e.id, e]));
    const kids = new Map();
    // Declarations keep their order in the file; everything else sorts by kind, then name.
    const order = (a, b) => KIND_ORDER.indexOf(a.kind) - KIND_ORDER.indexOf(b.kind) || (a.kind === 'symbol' && b.kind === 'symbol' ? a.line - b.line : 0) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id);
    for (const e of [...D.elements, ...code].sort(order)) {
      const p = e.parent || '';
      if (!kids.has(p)) kids.set(p, []);
      kids.get(p).push(e.id);
    }
    const children = (id) => kids.get(id) || [];
    const mapKids = (id) => children(id).filter((c) => !byId.get(c).code);
    const ancestors = (id) => { const out = []; for (let p = byId.get(id)?.parent; p; p = byId.get(p)?.parent) out.push(p); return out; };
    const isAncestor = (a, b) => ancestors(b).includes(a);
    const within = (x, root) => x === root || isAncestor(root, x);
    // A method inside its type reads as Type.method wherever it is named outside the type's own card.
    const name = (id) => { const e = byId.get(id); if (!e) return id; const p = e.kind === 'symbol' && byId.get(e.parent); return p && p.kind === 'symbol' ? p.name + '.' + e.name : e.name; };
    // Calls from and to each declaration, counting test code only while it is shown.
    let callsOut = new Map(), callsIn = new Map();
    function countCalls() {
      callsOut = new Map(); callsIn = new Map();
      for (const l of D.codeLinks || []) {
        if ((l.kind !== 'call' && l.kind !== 'rpc' && l.kind !== 'http') || (!tTest.checked && (byId.get(l.from)?.test || byId.get(l.to)?.test))) continue;
        callsOut.set(l.from, (callsOut.get(l.from) || 0) + 1); callsIn.set(l.to, (callsIn.get(l.to) || 0) + 1);
      }
    }
    const isHier = (l) => l.kind === 'extends' || l.kind === 'implements';
    // A code link to or from test code is listed only while tests are shown.
    // Test code shows with Tests; how images are built and run shows with Deployments.
    const linkShown = (l) => (tTest.checked || !(byId.get(l.from)?.test || byId.get(l.to)?.test)) && (tDeploy.checked || (l.kind !== 'build' && l.kind !== 'image'));
    const filesOf = new Map();
    for (const f of D.files || []) if (f.owner) { if (!filesOf.has(f.owner)) filesOf.set(f.owner, []); filesOf.get(f.owner).push(f); }

    const scope = (D.project?.name || 'x') + ':' + (D.repo?.commit || '');
    const tops = children('');
    const systems = tops.filter((id) => byId.get(id).kind === 'system');
    let open = new Set(store.get('open:' + scope, systems));
    let sel = '', hover = '', edgeSel = -1;
    // Following a request: the route or rpc it starts at, and the code links, relations and declarations on its way.
    let trace = null;
    let dir = store.get('dir', 'RIGHT');
    const tDeploy = $('#t-deploy'), tInfra = $('#t-infra'), tGen = $('#t-gen'), tTest = $('#t-test');
    tDeploy.checked = store.get('deploy', false);
    tInfra.checked = store.get('infra', true);
    tGen.checked = store.get('gen', false);
    tTest.checked = store.get('test', false);

    // Header.
    $('#pname').textContent = D.project?.title || D.project?.name || 'Ortel';
    document.title = $('#pname').textContent + ' map';
    const short = (D.repo?.commit || '').slice(0, 12);
    $('#repo').innerHTML = esc(D.repo?.id || '') + (short ? ' at ' + (D.repo.web ? `<a href="${esc(D.repo.web)}" target="_blank" rel="noopener">${esc(short)}</a>` : esc(short)) : '');

    // ---- What is on screen -------------------------------------------------------------------------------------
    const shown = (id) => { const e = byId.get(id); return (tInfra.checked || e.kind !== 'infra_resource') && (tGen.checked || !e.generated) && (tTest.checked || !e.test); };
    const visKids = (id) => children(id).filter(shown);
    const isGroup = (id) => open.has(id) && visKids(id).length > 0;
    // The card an element is drawn in: itself, or the nearest closed ancestor (the gateway).
    function gate(id) {
      if (!byId.has(id)) return '';
      const chain = [id, ...ancestors(id)].reverse(); // top first
      for (const x of chain) {
        if (!shown(x)) return '';
        if (!isGroup(x)) return x;
      }
      return id;
    }
    function wireType(it) {
      if (it.codeLink && (it.r.kind === 'build' || it.r.kind === 'image')) return 'deploys';
      if (it.codeLink) return it.r.kind === 'rpc' || it.r.kind === 'handles' || it.r.kind === 'http' ? 'rpc' : isHier(it.r) ? 'inherit' : it.r.via ? 'iface' : 'code';
      const k = it.r.kind;
      if (k === 'calls' || k === 'publishes' || k === 'subscribes') return 'calls';
      if (k === 'reads' || k === 'writes') return 'data';
      if (k === 'deploys' || k === 'runs_on') return 'deploys';
      return 'other';
    }
    // The code links a relation stands for are drawn as that relation, so the same connection never shows twice.
    const absorbed = new Set();
    for (const r of D.relations || []) for (const i of r.links || []) absorbed.add(i);
    function wires() {
      const agg = new Map();
      const put = (a, b, it) => {
        if (!a || !b || a === b || isAncestor(a, b) || isAncestor(b, a)) return;
        const type = wireType(it);
        const k = a + '\n' + b + '\n' + type;
        if (!agg.has(k)) agg.set(k, { a, b, type, items: [] });
        agg.get(k).items.push(it);
      };
      // Without code behind it, a relation's end is its element's card, or, once that card is open, the cards on
      // screen holding the code its evidence points at: declarations when the evidence places it in them, else files.
      const ends = (id, nodes) => {
        const g = gate(id);
        if (g !== id || !nodes?.length || !isGroup(id)) return [g];
        const at = new Set();
        for (const n of nodes) { const x = byId.has(n) && gate(n); if (x && x !== id && isAncestor(id, x)) at.add(x); }
        return at.size ? [...at] : [g];
      };
      for (const r of D.relations || []) {
        if ((r.kind === 'deploys' || r.kind === 'runs_on') && !tDeploy.checked) continue;
        // With code behind it, one arrow for each pair of cards on screen that hold the two ends of that code.
        const pairs = new Map();
        for (const i of r.links || []) {
          const l = D.codeLinks[i], a = gate(l.from), b = gate(l.to);
          if (!a || !b || !linkShown(l)) continue;
          if (!pairs.has(a + '\n' + b)) pairs.set(a + '\n' + b, { a, b, links: [] });
          pairs.get(a + '\n' + b).links.push(l);
        }
        if (pairs.size) for (const p of pairs.values()) put(p.a, p.b, { r, links: p.links });
        else for (const a of ends(r.from, r.fromCode)) for (const b of ends(r.to, r.toCode)) put(a, b, { r });
      }
      (D.codeLinks || []).forEach((l, i) => { if (!absorbed.has(i) && linkShown(l)) put(gate(l.from), gate(l.to), { r: l, codeLink: true }); });
      return [...agg.values()].map((w, i) => ({ ...w, id: 'w' + i, label: wireLabel(w) }));
    }
    function verb(it) {
      if (it.codeLink) return isHier(it.r) ? it.r.kind : it.r.kind === 'grpc' ? 'gRPC client of ' + it.r.labels.join(', ') : it.r.kind === 'rpc' ? 'calls over gRPC' : it.r.kind === 'http' ? 'calls over HTTP' : it.r.kind === 'handles' ? 'handled by' : it.r.kind === 'build' ? 'built from' : it.r.kind === 'image' ? 'image run by' : it.r.kind === 'call' ? (it.r.via ? 'may call, through an interface' : 'calls') : 'imports ' + it.r.labels.map((x) => x.split('/').pop()).join(', ');
      const p = it.r.protocol;
      return p ? `${it.r.kind} · ${p.length <= 5 ? p.toUpperCase().replace('GRPC', 'gRPC') : p}` : it.r.kind;
    }
    function wireLabel(w) {
      if (w.items.length === 1) {
        const it = w.items[0];
        // A call drawn straight between two declaration cards needs no words: the arrow says it all.
        if (it.codeLink && it.r.kind === 'call' && it.r.from === w.a && it.r.to === w.b) return '';
        if (it.codeLink && it.r.kind === 'rpc' && it.r.from === w.a && it.r.to === w.b) return 'gRPC';
        // A deployment's settings drawn to the code reading them.
        if (it.links?.every((l) => l.kind === 'config')) { const ns = [...new Set(it.links.flatMap((l) => l.labels))]; return 'sets ' + (ns.length <= 2 ? ns.join(', ') : ns.slice(0, 2).join(', ') + ' +' + (ns.length - 2)); }
        // A skaffold artifact drawn to what runs its image.
        if (it.links?.every((l) => l.kind === 'image')) return 'image run by';
        // An rpc drawn straight to the method handling it.
        if (it.links?.every((l) => l.kind === 'handles')) return it.links.length === 1 && it.links[0].from === w.a && it.links[0].to === w.b ? 'handled by' : 'handled by: ' + [...new Set(it.links.map((l) => l.labels[0].split('.').pop()))].join(', ');
        // A relation drawn between code cards names the calls behind it.
        if (it.links && (byId.get(w.a).code || byId.get(w.b).code)) {
          const ls = [...new Set(it.links.flatMap((l) => l.labels))];
          return verb(it) + ': ' + (ls.length <= 2 ? ls.join(', ') : ls.slice(0, 2).join(', ') + ' +' + (ls.length - 2));
        }
        const into = isAncestor(w.b, it.r.to) ? ' → ' + name(it.r.to) : '';
        const from = isAncestor(w.a, it.r.from) ? name(it.r.from) + ': ' : '';
        return from + verb(it) + into;
      }
      const counts = new Map();
      for (const it of w.items) { const v = it.codeLink ? (isHier(it.r) ? it.r.kind : it.r.kind === 'grpc' ? 'gRPC' : it.r.kind === 'rpc' ? 'gRPC calls' : it.r.kind === 'http' ? 'HTTP calls' : it.r.kind === 'handles' ? 'handled by' : it.r.kind === 'build' ? 'built from' : it.r.kind === 'image' ? 'image run by' : it.r.kind === 'call' ? (it.r.via ? 'may call' : 'calls') : 'imports') : it.r.kind; counts.set(v, (counts.get(v) || 0) + 1); }
      return [...counts].map(([v, n]) => `${n} ${v}`).join(', ');
    }

    // ---- Cards ---------------------------------------------------------------------------------------------------
    function symbolCard(e, group) {
      const cs = visKids(e.id);
      let lines = e.line ? 'L' + e.line + (e.end && e.end !== e.line ? '–' + e.end : '') : '';
      // A gRPC service sits in the element that exposes it, not in its .proto file: name the file it comes from.
      if (e.decl === 'proto-service' || e.decl === 'http-route') lines = e.path.split('/').pop() + ' ' + lines;
      // An rpc shows what it takes and returns, and whether either is a stream.
      const short = (m) => (m.stream ? 'stream ' : '') + m.type.split('.').pop();
      if (e.rpc) lines = short(e.rpc.request) + ' → ' + short(e.rpc.response);
      const kd = e.rpc && (e.rpc.request.stream || e.rpc.response.stream) ? 'streaming rpc' : declName(e.decl);
      let h = `<div class="head">${fold(e, cs, group)}<div class="hb"><div class="hd"><span class="kd">${esc(kd)}</span><span class="tech">${esc(lines)}</span>`;
      h += `</div><div class="nm"><span class="nt">${roleIcon(e.role)}${esc(e.name)}</span></div></div></div>`;
      if (!group) {
        const ft = [];
        if (callsOut.get(e.id)) ft.push(`calls ${callsOut.get(e.id)}`);
        if (callsIn.get(e.id)) ft.push(`called by ${callsIn.get(e.id)}`);
        if (e.testedBy) ft.push(`tested by ${e.testedBy.length}`);
        const child = e.decl === 'proto-service' ? 'rpc' : 'method';
        if (cs.length) ft.push(`${cs.length} ${child}${cs.length === 1 ? '' : 's'}`);
        if (ft.length) h += `<div class="ft">${ft.map((x) => `<span>${esc(x)}</span>`).join(' · ')}</div>`;
      }
      return h;
    }
    function codeCard(e, group) {
      if (e.kind === 'symbol') return symbolCard(e, group);
      const cs = visKids(e.id);
      let h = `<div class="head">${fold(e, cs, group)}<div class="hb"><div class="hd"><span class="kd">${esc(e.kind === 'file' ? (e.lang || 'File') : 'Folder')}</span>${e.generated ? '<span class="tech">generated</span>' : ''}${e.test ? '<span class="tech">test</span>' : ''}`;
      // A file is named by its path below its element's folder: the folder part is shown quietly before the name.
      const cut = e.kind === 'file' ? e.name.lastIndexOf('/') + 1 : 0;
      h += `</div><div class="nm"><span class="nt">${cut ? `<span class="dir">${esc(e.name.slice(0, cut))}</span>` : ''}${esc(e.name.slice(cut))}</span></div></div></div>`;
      if (e.kind === 'folder' && !group) {
        const ins = cs.slice(0, 4).map((c) => `<span class="in">${esc(name(c).split('/').pop())}</span>`);
        if (cs.length > 4) ins.push(`<span class="in">+${cs.length - 4}</span>`);
        h += `<div class="ft"><span>${e.files} ${e.files === 1 ? 'file' : 'files'}</span>${ins.join('')}</div>`;
      }
      if (e.kind === 'file' && e.symbols?.length && !(group && cs.length)) {
        h += '<ul class="syms">' + e.symbols.slice(0, SYM_SHOWN).map((x) => `<li><span class="sk">${esc(declName(x.kind))}</span> ${roleIcon(x.role)}${esc(x.name)}</li>`).join('') + '</ul>';
        if (e.symbols.length > SYM_SHOWN) h += `<div class="ft">+${e.symbols.length - SYM_SHOWN} more</div>`;
      }
      return h;
    }
    function cardHTML(id, group) {
      const e = byId.get(id);
      if (e.code) return codeCard(e, group);
      const cs = visKids(id);
      const tech = (e.tech || []).slice(0, 4).join(' · ');
      let h = `<div class="head">${fold(e, cs, group)}<div class="hb"><div class="hd"><span class="kd">${esc(KIND_NAME[e.kind] || e.kind)}</span>${tech ? `<span class="tech">${esc(tech)}</span>` : ''}`;
      h += `</div><div class="nm"><span class="nt">${esc(e.name)}</span></div></div></div><p class="sm">${esc(e.summary)}</p>`;
      if (!group) {
        const ft = [];
        if (e.filesTotal) ft.push(`<span>${e.filesTotal} ${e.filesTotal === 1 ? 'file' : 'files'}</span>`);
        const ins = cs.slice(0, 3).map((c) => `<span class="in">${esc(name(c))}</span>`);
        if (cs.length > 3) ins.push(`<span class="in">+${cs.length - 3}</span>`);
        if (!mapKids(id).length && cs.length) ins.splice(0, ins.length, `<span class="in">code: ${cs.length} ${cs.length === 1 ? 'entry' : 'entries'}</span>`);
        if (ft.length || ins.length) h += `<div class="ft">${ft.join('')}${ins.join('')}</div>`;
      }
      return h;
    }
    function nodeClass(id, group) {
      return `node k-${byId.get(id).kind}${group ? ' group' : ''}`;
    }
    // Measures every card (and every open card's header) at its real width, for the layout.
    function measure(ids) {
      const m = $('#measure');
      m.innerHTML = ids.map(({ id, group }) => `<div class="${nodeClass(id, group)}" style="position:static;width:${group ? 760 : CARD_W}px" data-id="${esc(id)}">${cardHTML(id, group)}</div>`).join('');
      const out = new Map();
      for (const el of m.children) out.set(el.dataset.id, Math.ceil(el.offsetHeight));
      m.innerHTML = '';
      return out;
    }

    // ---- Layout --------------------------------------------------------------------------------------------------
    let laid = null, current = [], seq = 0;
    async function layout(anchor) {
      countCalls();
      const my = ++seq;
      const visible = [];
      const walk = (id) => { if (!shown(id)) return; const g = isGroup(id); visible.push({ id, group: g }); if (g) visKids(id).forEach(walk); };
      tops.forEach(walk);
      const sizes = measure(visible);
      const node = (id) => {
        const e = byId.get(id);
        const opts = {};
        if (e.kind === 'actor') opts['elk.layered.layering.layerConstraint'] = 'FIRST';
        if (isGroup(id)) {
          opts['elk.padding'] = `[top=${sizes.get(id) + 18},left=18,bottom=18,right=18]`;
          return { id, layoutOptions: opts, children: visKids(id).map(node) };
        }
        return { id, width: CARD_W, height: sizes.get(id), layoutOptions: opts };
      };
      const ws = wires();
      const graph = {
        id: '__root',
        layoutOptions: {
          'elk.algorithm': 'layered',
          'elk.direction': dir,
          'elk.hierarchyHandling': 'INCLUDE_CHILDREN',
          'elk.edgeRouting': 'ORTHOGONAL',
          'elk.json.edgeCoords': 'ROOT',
          'elk.json.shapeCoords': 'ROOT',
          'elk.spacing.nodeNode': '36',
          'elk.layered.spacing.nodeNodeBetweenLayers': '70',
          'elk.spacing.edgeNode': '22',
          'elk.spacing.edgeEdge': '14',
          'elk.layered.spacing.edgeNodeBetweenLayers': '24',
          'elk.layered.spacing.edgeEdgeBetweenLayers': '14',
          'elk.spacing.edgeLabel': '6',
          'elk.edgeLabels.inline': 'true',
          'elk.layered.considerModelOrder.strategy': 'NODES_AND_EDGES',
          'elk.layered.nodePlacement.strategy': 'NETWORK_SIMPLEX',
          'elk.spacing.componentComponent': '48',
          'elk.padding': '[top=40,left=40,bottom=40,right=40]',
        },
        children: tops.filter(shown).map(node),
        edges: ws.map((w) => ({ id: w.id, sources: [w.a], targets: [w.b], labels: w.label ? [{ id: w.id + 'l', text: w.label, width: textW(w.label) + 14, height: 20 }] : [] })),
      };
      const before = anchor ? screenOf(anchor) : null;
      let res;
      try {
        res = await elk.layout(graph);
      } catch (err) {
        $('#status').hidden = false;
        $('#status').textContent = 'The layout failed: ' + err.message;
        return;
      }
      if (my !== seq) return; // a newer layout started meanwhile
      laid = res;
      current = ws;
      draw();
      $('#status').hidden = true;
      store.set('open:' + scope, [...open]);
      if (before) { const after = screenOf(anchor); if (after) { view.x += before.x - after.x; view.y += before.y - after.y; apply(); } }
    }
    const ctx = document.createElement('canvas').getContext('2d');
    function textW(s) { ctx.font = '600 11px Inter, system-ui, sans-serif'; return Math.ceil(ctx.measureText(s).width); }

    // ---- Drawing -------------------------------------------------------------------------------------------------
    const boxes = new Map(); // id -> {x,y,w,h}
    function draw() {
      boxes.clear();
      const groups = [], leaves = [];
      const walk = (n) => {
        for (const c of n.children || []) {
          boxes.set(c.id, { x: c.x, y: c.y, w: c.width, h: c.height });
          (c.children && c.children.length ? groups : leaves).push(c);
          walk(c);
        }
      };
      walk(laid);
      // A card's tooltip is what an agent wrote about it (briefs/describe.md), or its map summary.
      const tip = (id) => { const e = byId.get(id); const t = e.text || e.summary; return t ? ` title="${esc(t)}"` : ''; };
      const card = (c, group) => `<div class="${nodeClass(c.id, group)}" data-id="${esc(c.id)}"${tip(c.id)} style="left:${c.x}px;top:${c.y}px;width:${c.width}px;height:${c.height}px;--k:var(--c-${esc(byId.get(c.id).kind)})">${cardHTML(c.id, group)}</div>`;
      $('#nodes').innerHTML = groups.map((c) => card(c, true)).join('') + leaves.map((c) => card(c, false)).join('');

      const svg = $('#wires');
      svg.setAttribute('width', laid.width);
      svg.setAttribute('height', laid.height);
      const byWire = new Map((laid.edges || []).map((e) => [e.id, e]));
      let h = '<defs>' + ['calls', 'data', 'deploys', 'code', 'rpc', 'iface', 'inherit', 'other', 'hot'].map((t) =>
        `<marker id="ah-${t}" viewBox="0 0 10 10" refX="9.5" refY="5" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M0,0.5L10,5L0,9.5z" style="fill:${t === 'hot' ? 'var(--accent)' : `var(--w-${t})`}"/></marker>`).join('') + '</defs>';
      let labels = '';
      current.forEach((w, i) => {
        const e = byWire.get(w.id);
        if (!e || !e.sections) return;
        const d = e.sections.map((s) => rounded([s.startPoint, ...(s.bendPoints || []), s.endPoint], 8)).join(' ');
        const gated = w.items.some((it) => it.r.to !== w.b);
        const end = e.sections[e.sections.length - 1].endPoint;
        h += `<g class="w" data-w="${i}"><path class="wire ${w.type}${w.items.length > 1 ? ' agg' : ''}" d="${d}" marker-end="url(#ah-${w.type})"/>`;
        if (gated) h += `<circle class="gate" cx="${end.x}" cy="${end.y}" r="0"/>`;
        h += `<path class="hit" d="${d}"><title>${esc(w.items.map((it) => `${name(it.r.from)} ${verb(it)} ${name(it.r.to)}`).join('\n'))}</title></path></g>`;
        const l = e.labels && e.labels[0];
        if (l) labels += `<g class="lbl" data-w="${i}"><rect x="${l.x}" y="${l.y}" width="${l.width}" height="${l.height}" rx="5"/><text x="${l.x + 7}" y="${l.y + 14}">${esc(l.text)}</text></g>`;
      });
      svg.innerHTML = h + labels;
      highlight();
    }
    function rounded(pts, r) {
      let d = `M${pts[0].x},${pts[0].y}`;
      for (let i = 1; i < pts.length - 1; i++) {
        const p = pts[i - 1], c = pts[i], n = pts[i + 1];
        const d1 = Math.hypot(c.x - p.x, c.y - p.y), d2 = Math.hypot(n.x - c.x, n.y - c.y);
        const k = Math.min(r, d1 / 2, d2 / 2);
        const a = { x: c.x - ((c.x - p.x) / d1) * k, y: c.y - ((c.y - p.y) / d1) * k };
        const b = { x: c.x + ((n.x - c.x) / d2) * k, y: c.y + ((n.y - c.y) / d2) * k };
        d += `L${a.x},${a.y}Q${c.x},${c.y} ${b.x},${b.y}`;
      }
      const z = pts[pts.length - 1];
      return d + `L${z.x},${z.y}`;
    }
    // Highlights what the hovered or selected card connects to; everything else fades.
    function highlight() {
      // The arrows to light for a card: for an open card, those that leave or enter it, not those between its
      // own contents.
      const wiresOf = (focus) => {
        const outward = (it) => within(it.r.from, focus) !== within(it.r.to, focus);
        return current.flatMap((w, i) => (w.a === focus || w.b === focus || w.items.some(outward) ? [i] : []));
      };
      let focus = hover || sel;
      // Passing over an open card with no connections (the empty space of a system, say) changes nothing.
      if (hover && hover !== sel && isGroup(hover) && !wiresOf(hover).length) focus = sel;
      const hotW = new Set(), hotN = new Set();
      if (edgeSel >= 0 && current[edgeSel]) { hotW.add(edgeSel); hotN.add(current[edgeSel].a); hotN.add(current[edgeSel].b); }
      if (focus) {
        hotN.add(focus);
        for (const i of wiresOf(focus)) { hotW.add(i); hotN.add(current[i].a); hotN.add(current[i].b); }
      }
      if (trace) {
        // The request's way lights up instead: its arrows, the cards they join and the cards of what it reaches.
        hotW.clear(); hotN.clear();
        const onWay = (it) => (it.codeLink && trace.links.has(it.r)) || it.links?.some((l) => trace.links.has(l)) || (!it.links && trace.rels.has(it.r));
        current.forEach((w, i) => { if (w.items.some(onWay)) { hotW.add(i); hotN.add(w.a); hotN.add(w.b); } });
        for (const n of trace.nodes) { const g = gate(n); if (g) hotN.add(g); }
      }
      const lit = trace ? trace.id : focus;
      const any = hotW.size > 0 || !!lit;
      for (const g of document.querySelectorAll('#wires g.w, #wires g.lbl')) {
        const i = Number(g.dataset.w);
        const hot = hotW.has(i);
        g.classList.toggle('dim', any && !hot);
        g.classList.toggle('hot', hot);
        const p = g.querySelector('.wire');
        if (p) { p.classList.toggle('hot', hot); p.setAttribute('marker-end', `url(#ah-${hot ? 'hot' : current[i].type})`); }
      }
      for (const n of document.querySelectorAll('#nodes .node')) {
        const id = n.dataset.id;
        const related = hotN.has(id) || [...hotN].some((h) => isAncestor(id, h));
        n.classList.toggle('dim', any && !related && !n.classList.contains('group'));
        n.classList.toggle('hot', any && hotN.has(id) && id !== sel);
        n.classList.toggle('sel', id === sel);
      }
    }

    // ---- Pan and zoom --------------------------------------------------------------------------------------------
    const canvas = $('#canvas'), world = $('#world');
    const view = store.get('view:' + scope, null) || { x: 0, y: 0, k: 1 };
    let fitted = !!store.get('view:' + scope, null);
    // Moves are drawn once per frame and saved once things settle, so panning stays smooth.
    let frame = 0, saveTimer = 0;
    function apply() {
      if (!frame) frame = requestAnimationFrame(() => {
        frame = 0;
        world.style.transform = `translate(${view.x}px,${view.y}px) scale(${view.k})`;
        $('#z-val').textContent = Math.round(view.k * 100) + '%';
      });
      clearTimeout(saveTimer);
      saveTimer = setTimeout(() => store.set('view:' + scope, view), 300);
    }
    function zoomAt(k, cx, cy) {
      k = Math.min(2.5, Math.max(0.15, k));
      view.x = cx - ((cx - view.x) * k) / view.k;
      view.y = cy - ((cy - view.y) * k) / view.k;
      view.k = k;
      apply();
    }
    function fit(maxK = 1) {
      if (!laid) return;
      const r = canvas.getBoundingClientRect();
      const k = Math.min(maxK, (r.width - 32) / laid.width, (r.height - 32) / laid.height);
      view.k = Math.max(0.15, k);
      view.x = (r.width - laid.width * view.k) / 2;
      view.y = Math.max(16, (r.height - laid.height * view.k) / 2);
      apply();
    }
    // Fits the cards with these ids on screen, as far as the smallest zoom allows, centred.
    function fitTo(ids) {
      const bs = ids.map((id) => boxes.get(id)).filter(Boolean);
      if (!bs.length) { fit(); return; }
      const x0 = Math.min(...bs.map((b) => b.x)), y0 = Math.min(...bs.map((b) => b.y));
      const x1 = Math.max(...bs.map((b) => b.x + b.w)), y1 = Math.max(...bs.map((b) => b.y + b.h));
      const r = canvas.getBoundingClientRect();
      view.k = Math.max(0.15, Math.min(1, (r.width - 64) / (x1 - x0), (r.height - 64) / (y1 - y0)));
      view.x = r.width / 2 - (x0 + x1) / 2 * view.k;
      view.y = r.height / 2 - (y0 + y1) / 2 * view.k;
      apply();
    }
    // First view: the whole map if it is readable that way, else its start at a readable size.
    function firstView() {
      const r = canvas.getBoundingClientRect();
      const k = Math.min(1, (r.width - 32) / laid.width, (r.height - 32) / laid.height);
      if (k >= 0.6) { fit(); return; }
      // Too big to read whole: start where the arrows start (the first person, else the leftmost card), at a
      // readable size, with that card on the left edge and centred vertically.
      view.k = r.width < 600 ? 0.6 : 0.75;
      const entry = tops.find((id) => byId.get(id).kind === 'actor' && boxes.has(id));
      const b = entry ? boxes.get(entry) : [...boxes.values()].reduce((m, x) => (!m || x.x < m.x ? x : m), null);
      if (!b) { view.x = 16; view.y = 16; apply(); return; }
      view.x = 16 - b.x * view.k;
      view.y = r.height / 2 - (b.y + b.h / 2) * view.k;
      apply();
    }
    function screenOf(id) {
      const b = boxes.get(id);
      return b ? { x: view.x + b.x * view.k, y: view.y + b.y * view.k } : null;
    }
    function centerOn(id) {
      const b = boxes.get(id);
      if (!b) return;
      const r = canvas.getBoundingClientRect();
      if (view.k < 0.6) view.k = 0.8;
      view.x = r.width / 2 - (b.x + b.w / 2) * view.k;
      view.y = r.height / 2 - (b.y + Math.min(b.h, 200) / 2) * view.k;
      apply();
    }
    // Panning. Press anywhere (cards included) and drag; a click that ends a drag is swallowed, a plain click
    // still reaches the card or button under it.
    //
    // Mouse and pen use pointer events, captured once a drag starts so it continues outside the canvas. Touch uses
    // touch events and cancels the browser's own handling of each move: browsers and in-app web views that don't
    // honour touch-action would otherwise take the gesture over for scrolling or page zoom after the first move,
    // cancel the pointer, and leave the pan stuck after one small step.
    let dragged = false;
    const DRAG_PX = 5;
    const panBy = (dx, dy) => { view.x += dx; view.y += dy; apply(); };
    const local = (x, y) => { const r = canvas.getBoundingClientRect(); return { x: x - r.left, y: y - r.top }; };

    let mouse = null; // { id, start, last }
    canvas.addEventListener('pointerdown', (ev) => {
      if (ev.pointerType === 'touch') return;
      dragged = false;
      if (ev.button !== 0 || ev.target.closest('input, #zoom')) return;
      mouse = { id: ev.pointerId, start: { x: ev.clientX, y: ev.clientY }, last: { x: ev.clientX, y: ev.clientY } };
    });
    canvas.addEventListener('pointermove', (ev) => {
      if (!mouse || ev.pointerId !== mouse.id) return;
      if (!dragged) {
        if (Math.hypot(ev.clientX - mouse.start.x, ev.clientY - mouse.start.y) < DRAG_PX) return;
        dragged = true;
        canvas.classList.add('drag');
        try { canvas.setPointerCapture(ev.pointerId); } catch { /* pointer already gone */ }
        window.getSelection()?.removeAllRanges();
      }
      panBy(ev.clientX - mouse.last.x, ev.clientY - mouse.last.y);
      mouse.last = { x: ev.clientX, y: ev.clientY };
    });
    const mouseUp = (ev) => {
      if (!mouse || ev.pointerId !== mouse.id) return;
      mouse = null;
      canvas.classList.remove('drag');
      if (canvas.hasPointerCapture?.(ev.pointerId)) canvas.releasePointerCapture(ev.pointerId);
    };
    canvas.addEventListener('pointerup', mouseUp);
    canvas.addEventListener('pointercancel', mouseUp);

    let touch = null; // { start, last, pinch }
    const fingers = (ev) => [...ev.touches].map((t) => ({ x: t.clientX, y: t.clientY }));
    function touchBegin(ev) {
      const f = fingers(ev);
      if (f.length === 1) {
        touch = { start: f[0], last: f[0], pinch: null };
      } else if (f.length >= 2) {
        // Remember which map point sits between the fingers; it stays under them while they move.
        const m = local((f[0].x + f[1].x) / 2, (f[0].y + f[1].y) / 2);
        touch = { start: f[0], last: f[0], pinch: { d: Math.hypot(f[0].x - f[1].x, f[0].y - f[1].y) || 1, k: view.k, wx: (m.x - view.x) / view.k, wy: (m.y - view.y) / view.k } };
        dragged = true;
      } else {
        touch = null;
      }
    }
    canvas.addEventListener('touchstart', (ev) => {
      if (ev.target.closest('input, #zoom')) return;
      if (ev.touches.length === 1) dragged = false;
      touchBegin(ev);
    }, { passive: true });
    canvas.addEventListener('touchmove', (ev) => {
      if (!touch) return;
      ev.preventDefault(); // the map handles this move, not the browser
      const f = fingers(ev);
      if (touch.pinch && f.length >= 2) {
        const m = local((f[0].x + f[1].x) / 2, (f[0].y + f[1].y) / 2);
        view.k = Math.min(2.5, Math.max(0.15, touch.pinch.k * Math.hypot(f[0].x - f[1].x, f[0].y - f[1].y) / touch.pinch.d));
        view.x = m.x - touch.pinch.wx * view.k;
        view.y = m.y - touch.pinch.wy * view.k;
        apply();
        return;
      }
      if (f.length !== 1) return;
      if (!dragged) {
        if (Math.hypot(f[0].x - touch.start.x, f[0].y - touch.start.y) < DRAG_PX) return;
        dragged = true;
      }
      panBy(f[0].x - touch.last.x, f[0].y - touch.last.y);
      touch.last = f[0];
    }, { passive: false });
    // A finger lifting mid-pinch continues as a pan from the one left; the last one lifting ends the gesture.
    const touchEnd = (ev) => { touchBegin(ev); };
    canvas.addEventListener('touchend', touchEnd);
    canvas.addEventListener('touchcancel', touchEnd);
    // iOS Safari's own page pinch.
    canvas.addEventListener('gesturestart', (ev) => ev.preventDefault());

    // Swallow the click that ends a drag, before any card or button sees it.
    canvas.addEventListener('click', (ev) => { if (dragged) { ev.stopImmediatePropagation(); ev.preventDefault(); dragged = false; } }, true);
    canvas.addEventListener('dragstart', (ev) => ev.preventDefault());
    canvas.addEventListener('wheel', (ev) => {
      ev.preventDefault();
      const r = canvas.getBoundingClientRect();
      if (ev.ctrlKey || ev.metaKey) zoomAt(view.k * Math.exp(-ev.deltaY * 0.01), ev.clientX - r.left, ev.clientY - r.top);
      else { view.x -= ev.deltaX; view.y -= ev.deltaY; apply(); }
    }, { passive: false });
    const zoomBy = (f) => { const r = canvas.getBoundingClientRect(); zoomAt(view.k * f, r.width / 2, r.height / 2); };
    $('#z-in').addEventListener('click', () => zoomBy(1.25));
    $('#z-out').addEventListener('click', () => zoomBy(0.8));
    $('#z-fit').addEventListener('click', () => fit(1.2));

    // ---- Panel ---------------------------------------------------------------------------------------------------
    const kindChip = (e) => `<span class="kind" style="--k:var(--c-${esc(e.kind)})">${esc(KIND_NAME[e.kind] || e.kind)}</span>`;
    const elLink = (id) => `<a class="el" data-go="${esc(id)}" href="#${esc(id)}">${esc(name(id))}</a>`;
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
    // The code links behind a relation, as "from → to" lines.
    const linkList = (links, limit = 12) => {
      const ls = links.filter(linkShown);
      if (!ls.length) return '';
      const li = (l) => `<li>${elLink(l.from)} <span class="rk">${esc(verb({ r: l, codeLink: true }))}</span> ${elLink(l.to)}</li>`;
      return `<ul class="ev">${ls.slice(0, limit).map(li).join('')}${ls.length > limit ? `<li class="rk">and ${ls.length - limit} more</li>` : ''}</ul>`;
    };
    const relItem = (r, dir) => `<li><span class="rk">${esc(dir === 'out' ? r.kind : r.kind + ' this, from')}${r.protocol ? ' · ' + esc(r.protocol) : ''}${r.inferred ? ' · inferred' : ''}</span><br>${elLink(dir === 'out' ? r.to : r.from)}${r.summary ? '<br>' + esc(r.summary) : ''}${evList(r.evidence)}${r.links?.length ? '<p class="rk">In the code:</p>' + linkList(r.links.map((i) => D.codeLinks[i])) : ''}</li>`;
    function fileTree(list, limit) {
      const show = list.slice(0, limit);
      let h = '<ul class="files">', cur = null;
      for (const f of show) {
        const i = f.path.lastIndexOf('/');
        const d = i < 0 ? '' : f.path.slice(0, i + 1);
        if (d !== cur) { cur = d; if (d) h += `<li class="dir">${esc(d)}</li>`; }
        const u = fileURL(f.path);
        const nm = esc(f.path.slice(i + 1));
        h += `<li>${u ? `<a href="${esc(u)}" target="_blank" rel="noopener">${nm}</a>` : nm}${f.lang ? ` <span class="lang">${esc(f.lang)}</span>` : ''}</li>`;
      }
      h += '</ul>';
      if (list.length > show.length) h += `<button type="button" class="more" data-more="${list.length}">Show all ${list.length} files</button>`;
      return h;
    }
    const section = (title, body) => body ? `<h2>${esc(title)}</h2>${body}` : '';
    const chips = (xs) => xs && xs.length ? `<div class="chips">${xs.map((x) => `<span class="chip">${esc(x)}</span>`).join('')}</div>` : '';

    function symbolPage(e) {
      const crumbs = ancestors(e.id).reverse().map(elLink).join(' <span>›</span> ');
      const lines = e.end && e.end !== e.line ? `${e.line}-${e.end}` : String(e.line || '');
      let h = `<div class="crumb">${crumbs}</div><h1>${esc(name(e.id))}</h1><p>${kindChip(e)}<span class="chip">${esc(declName(e.decl))}</span>${e.role ? `<span class="chip">${roleIcon(e.role)}${esc(ROLES[e.role][0])}</span>` : ''}</p>`;
      h += `<p>${e.decl?.startsWith('proto-') ? 'Defined in ' : e.decl === 'http-route' ? 'Registered in ' : ''}${fileLink(e.path, lines)}</p>`;
      if (e.text) h += `<p class="desc">${esc(e.text)}</p>`;
      // Where a request to a route or rpc goes.
      if (e.trace) {
        const reach = [...new Set(e.trace.relations.map((i) => name(D.relations[i].to)))];
        const n = e.trace.nodes.length - 1;
        h += `<p>A request here reaches ${n} declaration${n === 1 ? '' : 's'}${reach.length ? ', then ' + esc(reach.join(', ')) : ''}.</p>`;
        h += `<button type="button" class="more" data-follow="${esc(e.id)}">${trace?.id === e.id ? 'Stop following' : 'Follow a request from here'}</button>`;
      }
      // An rpc's request and response messages, with their fields.
      const msg = (m) => `<p><code>${esc(m.type)}</code>${m.stream ? ' <span class="chip">stream</span>' : ''}</p>` + (!m.found ? '<p class="rk">Its definition isn\'t in this repository.</p>' : m.fields.length ? `<ul class="rl">${m.fields.map((f) => `<li><code>${esc(f)}</code></li>`).join('')}</ul>` : '<p class="rk">No fields.</p>');
      if (e.rpc) h += section('Takes', msg(e.rpc.request)) + section('Returns', msg(e.rpc.response));
      const isCall = (l) => l.kind === 'call' || l.kind === 'rpc' || l.kind === 'http';
      const outs = (D.codeLinks || []).filter((l) => isCall(l) && linkShown(l) && l.from === e.id), ins = (D.codeLinks || []).filter((l) => isCall(l) && linkShown(l) && l.to === e.id);
      const how = (l) => (l?.kind === 'rpc' ? ' · over gRPC' : l?.kind === 'http' ? ' · over HTTP' : '') + (l?.via ? ' · through an interface' : '') + (l && isHier(l) ? ' · ' + l.kind : '');
      const item = (id, l, said) => { const x = byId.get(id); return `<li>${roleIcon(x?.role)}${elLink(id)} <span class="rk">${x?.kind === 'file' ? 'file in ' + esc(x.path.slice(0, x.path.lastIndexOf('/') + 1) || '(root)') : esc(declName(x?.decl)) + (x?.path && x.path !== e.path ? ' in ' + esc(x.path.split('/').pop()) : '')}${esc(how(l))}</span>${said && x?.text ? '<br>' + esc(x.text) : ''}</li>`; };
      h += section(`Calls (${outs.length})`, outs.length ? `<ul class="rl">${outs.map((l) => item(l.to, l)).join('')}</ul>` : '');
      h += section(`Called by (${ins.length})`, ins.length ? `<ul class="rl">${ins.map((l) => item(l.from, l)).join('')}</ul>` : '');
      // The tests that call it, even with test code hidden.
      if (e.testedBy) h += section(`Tested by (${e.testedBy.length})`, `<ul class="rl">${e.testedBy.map((id) => item(id)).join('')}</ul>`);
      // An rpc and the methods handling it, both ways.
      const handledBy = (D.codeLinks || []).filter((l) => l.kind === 'handles' && l.from === e.id), handles = (D.codeLinks || []).filter((l) => l.kind === 'handles' && l.to === e.id);
      h += section('Handled by', handledBy.length ? `<ul class="rl">${handledBy.map((l) => item(l.to)).join('')}</ul>` : '');
      h += section('Handles', handles.length ? `<ul class="rl">${handles.map((l) => item(l.from)).join('')}</ul>` : '');
      // How an image is built and where it runs, both ways.
      const linked = (kind, out) => (D.codeLinks || []).filter((l) => l.kind === kind && (out ? l.from : l.to) === e.id).map((l) => (out ? l.to : l.from));
      const list = (ids) => ids.length ? `<ul class="rl">${ids.map((id) => item(id)).join('')}</ul>` : '';
      h += section('Built from', list(linked('build', true))) + section('Image run by', list(linked('image', true))) + section('Runs the image of', list(linked('image', false)));
      // Environment variables a deployment sets and the code reading them, both ways.
      const sets = (D.codeLinks || []).filter((l) => l.kind === 'config' && l.from === e.id), setBy = (D.codeLinks || []).filter((l) => l.kind === 'config' && l.to === e.id);
      const cfg = (l, id) => `<li><code>${esc(l.labels.join(', '))}</code><br>${elLink(id)} <span class="rk">${esc(declName(byId.get(id)?.decl))} in ${esc((byId.get(id)?.path || '').split('/').pop())}</span></li>`;
      h += section('Sets, for the code reading it', sets.length ? `<ul class="rl">${sets.map((l) => cfg(l, l.to)).join('')}</ul>` : '');
      h += section('Configured by', setBy.length ? `<ul class="rl">${setBy.map((l) => cfg(l, l.from)).join('')}</ul>` : '');
      // The class hierarchy: what this type builds on (linked when it is in the repository) and what builds on it.
      const ups = (D.codeLinks || []).filter((l) => isHier(l) && l.from === e.id && linkShown(l));
      const downs = (D.codeLinks || []).filter((l) => isHier(l) && l.to === e.id && linkShown(l));
      if (e.supers?.length) h += section('Extends or implements', `<ul class="rl">${e.supers.map((n) => { const l = ups.find((u) => u.labels.includes(n)); return l ? item(l.to, l) : `<li><code>${esc(n)}</code> <span class="rk">declared outside this repository's own code</span></li>`; }).join('')}</ul>`);
      if (downs.length) h += section(`Subtypes (${downs.length})`, `<ul class="rl">${downs.map((l) => item(l.from, l)).join('')}</ul>`);
      h += section('Uses from outside the repository', chips(e.libs));
      const cs = children(e.id);
      h += section(e.decl === 'proto-service' ? 'RPCs' : 'Methods', cs.length ? `<ul class="rl">${cs.map((c) => item(c, null, true)).join('')}</ul>` : '');
      const file = byId.get('f:' + e.path);
      if (!D.index) h += '<p class="rk">Calls aren\'t shown: this commit hasn\'t been indexed. Run <code>ortel index</code>, then build the site again.</p>';
      else if (file?.noIndex) h += `<p class="rk">Calls in this file aren't known: ${esc(file.noIndex.reason)}.${file.noIndex.docs ? ` <a href="${esc(file.noIndex.docs)}" target="_blank" rel="noopener">How to set it up</a>` : ''}</p>`;
      else if (!outs.length && !ins.length && (e.decl === 'func' || e.decl === 'method')) h += '<p class="rk">The index finds no calls to or from other declarations of this repository. Calls into libraries and generated code aren\'t drawn.</p>';
      return h;
    }
    function codePage(e) {
      if (e.kind === 'symbol') return symbolPage(e);
      const crumbs = ancestors(e.id).reverse().map(elLink).join(' <span>›</span> ');
      let h = `<div class="crumb">${crumbs}</div><h1>${esc(e.name)}</h1><p>${kindChip(e)}${e.lang ? `<span class="chip">${esc(e.lang)}</span> ` : ''}${e.generated ? '<span class="chip">generated</span>' : ''}${e.test ? '<span class="chip">test</span>' : ''}</p>`;
      h += `<p>${e.kind === 'file' ? fileLink(e.path) : `<code>${esc(e.path || '(repository root)')}</code> · ${e.files} files`}</p>`;
      if (e.text) h += `<p class="desc">${esc(e.text)}</p>`;
      const builds = (D.codeLinks || []).filter((l) => l.kind === 'build' && l.to === e.id);
      if (builds.length) h += section('Builds the image of', `<ul class="rl">${builds.map((l) => `<li>${elLink(l.from)} <span class="rk">${esc(declName(byId.get(l.from)?.decl))} in ${esc((byId.get(l.from)?.path || '').split('/').pop())}</span></li>`).join('')}</ul>`);
      if (e.kind === 'file') {
        if (e.noIndex) h += `<p class="rk">Calls in this file aren't known: ${esc(e.noIndex.reason)}.${e.noIndex.docs ? ` <a href="${esc(e.noIndex.docs)}" target="_blank" rel="noopener">How to set it up</a>` : ''}</p>`;
        if (e.symbols?.length) h += section('Declares', `<ul class="files">${e.symbols.map((x) => {
          const node = 's:' + e.path + '#' + x.name;
          const label = byId.has(node) ? `<a class="el" data-go="${esc(node)}" href="#${esc(node)}">${esc(x.name)}</a>` : esc(x.name);
          const line = x.line && fileURL(e.path) ? ` <a class="lang" href="${esc(fileURL(e.path, String(x.line)))}" target="_blank" rel="noopener">L${x.line}</a>` : '';
          const said = byId.get(node)?.text;
          return `<li><span class="lang">${esc(declName(x.kind))}</span> ${roleIcon(x.role)}${label}${line}${said ? `<br><span class="said">${esc(said)}</span>` : ''}</li>`;
        }).join('')}</ul>`);
        const outs = (D.codeLinks || []).filter((l) => linkShown(l) && l.from === e.id), ins = (D.codeLinks || []).filter((l) => linkShown(l) && l.to === e.id);
        h += section('Uses', outs.length ? `<ul class="rl">${outs.map((l) => `<li><span class="rk">${esc(l.kind === 'grpc' ? 'gRPC' : 'imports')}</span> <code>${esc(l.labels.join(', '))}</code><br>${elLink(l.to)}</li>`).join('')}</ul>` : '');
        h += section('Used by', ins.length ? `<ul class="rl">${ins.map((l) => `<li><span class="rk">${esc(l.kind === 'grpc' ? 'gRPC' : 'imported by')}</span><br>${elLink(l.from)}</li>`).join('')}</ul>` : '');
      } else {
        const cs = visKids(e.id);
        h += section('Inside', `<ul class="rl">${cs.map((c) => { const x = byId.get(c); return `<li>${kindChip(x)}${elLink(c)}${x.kind === 'folder' ? ` · ${x.files} files` : x.symbols?.length ? ` · ${x.symbols.length} declarations` : ''}${x.text ? '<br>' + esc(x.text) : ''}</li>`; }).join('')}</ul>`);
        const into = (D.codeLinks || []).filter((l) => linkShown(l) && l.to === e.id);
        h += section('Used by', into.length ? `<ul class="rl">${into.map((l) => `<li><span class="rk">${esc(l.kind === 'grpc' ? 'gRPC' : 'imported by')}</span><br>${elLink(l.from)}</li>`).join('')}</ul>` : '');
      }
      return h;
    }
    function elementPage(id, fileLimit) {
      const e = byId.get(id);
      if (e.code) return codePage(e);
      const crumbs = ancestors(id).reverse().map(elLink).join(' <span>›</span> ');
      let h = `<div class="crumb">${crumbs || '<a data-go="" href="#">Overview</a>'}</div><h1>${esc(e.name)}</h1><p>${kindChip(e)}<code class="id">${esc(e.id)}</code></p>`;
      h += `<p>${esc(e.summary)}</p>`;
      if (e.text) h += `<div class="md desc">${md(e.text)}</div>`;
      if (e.details) h += `<div class="md">${md(e.details)}</div>`;
      h += chips(e.tech);
      const outs = (D.relations || []).filter((r) => r.from === id), ins = (D.relations || []).filter((r) => r.to === id);
      h += section('Uses', outs.length ? `<ul class="rl">${outs.map((r) => relItem(r, 'out')).join('')}</ul>` : '');
      h += section('Used by', ins.length ? `<ul class="rl">${ins.map((r) => relItem(r, 'in')).join('')}</ul>` : '');
      const cs = children(id);
      h += section('Inside', cs.length ? `<ul class="rl">${cs.map((c) => { const x = byId.get(c); const t = x.summary || x.text; return `<li>${kindChip(x)}${elLink(c)}${t ? '<br>' + esc(t) : ''}</li>`; }).join('')}</ul>` : '');
      const facts = [];
      if (e.langs) facts.push(`<p>Languages: ${Object.entries(e.langs).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([l, n]) => `${esc(l)} ${n}`).join(', ')}</p>`);
      if (e.units?.length) facts.push(`<p>Build and deploy units:</p>${chips(e.units.map((u) => `${u.kind} ${u.name}`))}`);
      if (e.serves?.length) facts.push(`<p>Serves gRPC:</p>${chips(e.serves)}`);
      if (e.calls?.length) facts.push(`<p>Calls gRPC:</p>${chips(e.calls)}`);
      if (e.routes?.length) facts.push(`<p>HTTP routes:</p>${chips(e.routes)}`);
      if (e.env?.length) facts.push(`<p>Reads environment variables:</p>${chips(e.env)}`);
      h += section('From the code', facts.join(''));
      h += section('Owns', e.paths?.length ? chips(e.paths) : '');
      const fl = filesOf.get(id) || [];
      h += section(`Files (${fl.length}${e.filesTotal > fl.length ? `, ${e.filesTotal} with what is inside` : ''})`, fl.length ? fileTree(fl, fileLimit) : '');
      h += section('Evidence', evList(e.evidence));
      return h;
    }
    function wirePage(w) {
      let h = `<div class="crumb"><a data-go="" href="#">Overview</a></div><h1>${esc(name(w.a))} → ${esc(name(w.b))}</h1>`;
      h += `<p>${w.items.length === 1 ? 'One arrow' : w.items.length + ' arrows'} between these cards.</p><ul class="rl">`;
      for (const it of w.items) {
        const r = it.r;
        h += `<li>${elLink(r.from)} <span class="rk">${esc(verb(it))}</span> ${elLink(r.to)}`;
        if (r.summary) h += '<br>' + esc(r.summary);
        if (r.labels) h += `<br><code>${esc(r.labels.join(', '))}</code>`;
        h += (it.links ? linkList(it.links, 40) : evList(r.evidence)) + '</li>';
      }
      return h + '</ul>';
    }
    const keyLine = (t, label) => `<li><svg width="40" height="10"><path class="wire ${t}" d="M1,5H31"/><path d="M30,1L39,5L30,9z" style="fill:var(--w-${t})"/></svg>${esc(label)}</li>`;
    function indexStatus() {
      if (!D.index) return '<p>Not found yet: run <code>ortel index</code> to have each language\'s own indexer work out what calls what, then build the site again.</p>';
      const us = D.index.units, ok = us.filter((u) => u.status === 'ok'), bad = us.filter((u) => u.status !== 'ok');
      const where = (u) => esc(u.path ? u.path + '/' : 'the repository root');
      let h = `<p>Found by compiler-based indexers (SCIP) in ${ok.length} of ${us.length} projects: ${[...new Set(ok.map((u) => u.tool))].map(esc).join(', ') || 'none'}.</p>`;
      if (bad.length) h += '<p>Not indexed, so calls in these are missing:</p><ul class="rl">' + bad.map((u) => `<li>${esc(u.lang)} in ${where(u)} <span class="rk">${esc(u.message || u.status)}</span>${u.docs ? ` <a href="${esc(u.docs)}" target="_blank" rel="noopener">How to set it up</a>` : ''}</li>`).join('') + '</ul>';
      return h;
    }
    function overview() {
      const n = (k) => D.elements.filter((e) => e.kind === k).length;
      const unplaced = (D.files || []).filter((f) => !f.owner).length;
      let h = `<div class="crumb"></div><h1>${esc(D.project?.title || D.project?.name || 'Map')}</h1>`;
      h += `<p>The map of ${esc(D.repo?.id || 'the repository')}${short ? ' at ' + esc(short) : ''}. Click a card to read about it; click the + before its name to open it and see what is inside, down to its source files, the functions and classes they declare, and the calls between them. Arrows into a closed card name what they reach inside it.</p>`;
      h += '<div class="stats">' + [['containers', n('container')], ['datastores', n('datastore')], ['interfaces', n('interface')], ['relations', (D.relations || []).length], ['files', (D.files || []).length]].map(([l, v]) => `<div><b>${v}</b>${esc(l)}</div>`).join('') + '</div>';
      h += '<ul class="key">' + keyLine('calls', 'calls, publishes, subscribes') + keyLine('data', 'reads and writes') + keyLine('other', 'uses, exposes, implements') + keyLine('deploys', 'deploys (Deployments)') + keyLine('code', 'calls, imports and gRPC clients found in the code, where the map has no relation for them') + keyLine('rpc', 'calls over gRPC or HTTP: from a declaration to the rpc or route it calls, and from there to the function that handles it') + keyLine('iface', 'may call: a call to an interface method, drawn to each implementation') + keyLine('inherit', 'extends or implements: a class or type and the one it builds on') + '</ul>';
      h += '<ul class="key">' + Object.keys(ROLES).map((r) => `<li>${roleIcon(r)}${esc(ROLES[r][0])}</li>`).join('') + '</ul>';
      if (unplaced) h += `<p>${unplaced} files belong to no element.</p>`;
      h += section('Calls between declarations', indexStatus());
      const a = D.analysis || {};
      h += section('How this map was made', `<p>Written by an agent following brief <code>${esc(a.brief || '?')}</code> in job <code>${esc(a.job || '?')}</code>${a.tool ? `, ortel ${esc(a.tool)}` : ''}. Every element and relation cites the files it comes from; the CLI checked them against the facts.</p>`);
      h += section('Top level', `<ul class="rl">${tops.map((id) => `<li>${kindChip(byId.get(id))}${elLink(id)}<br>${esc(byId.get(id).summary)}</li>`).join('')}</ul>`);
      return h;
    }
    const panel = $('#panel');
    function showPanel(fileLimit = 150) {
      const body = $('#pbody');
      if (edgeSel >= 0 && current[edgeSel]) body.innerHTML = wirePage(current[edgeSel]);
      else if (sel && byId.has(sel)) body.innerHTML = elementPage(sel, fileLimit);
      else body.innerHTML = overview();
      panel.scrollTop = 0;
    }
    function setPanel(openIt) {
      panel.hidden = !openIt;
      $('#p-open').hidden = openIt;
      store.set('panel', openIt);
    }

    // ---- Selection and opening -----------------------------------------------------------------------------------
    async function select(id, reveal) {
      sel = byId.has(id) ? id : '';
      edgeSel = -1;
      if (sel) setPanel(true);
      if (sel && reveal) {
        let changed = false;
        if (!shown(sel)) { tInfra.checked = true; store.set('infra', true); if (byId.get(sel).generated) { tGen.checked = true; store.set('gen', true); } if (byId.get(sel).test) { tTest.checked = true; store.set('test', true); } changed = true; }
        for (const a of ancestors(sel)) if (!open.has(a)) { open.add(a); changed = true; }
        if (changed) await layout();
        centerOn(sel);
      }
      highlight();
      showPanel();
      const want = sel ? '#' + sel : '';
      if (location.hash !== want) history.replaceState(null, '', want || location.pathname + location.search);
    }
    // The +/− before a card's name opens and closes it; cards with nothing inside have none.
    const fold = (e, cs, group) => cs.length ? `<button type="button" class="fold" aria-expanded="${group}" aria-label="${group ? 'Close' : 'Open'} ${esc(e.name || e.id)}" title="${group ? 'Close' : 'Open'}">${group ? '−' : '+'}</button>` : '';
    // Following a request opens the cards holding every declaration on its way and what it reaches, and lights them.
    async function follow(id) {
      const t = id && byId.get(id)?.trace;
      trace = t ? { id, links: new Set(t.links.map((i) => D.codeLinks[i])), rels: new Set(t.relations.map((i) => D.relations[i])), nodes: t.nodes } : null;
      if (trace) {
        const ids = [...t.nodes, ...t.relations.map((i) => D.relations[i].to)];
        for (const n of ids) for (const a of ancestors(n)) open.add(a);
        if (t.relations.some((i) => !shown(D.relations[i].to))) { tInfra.checked = true; store.set('infra', true); }
        await layout();
        highlight();
        fitTo([...document.querySelectorAll('#nodes .node.hot, #nodes .node.sel')].map((n) => n.dataset.id));
      }
      highlight();
      showPanel();
    }
    function toggle(id) {
      if (open.has(id)) { open.delete(id); for (const d of D.elements) if (isAncestor(id, d.id)) open.delete(d.id); }
      else open.add(id);
      layout(id);
    }

    // ---- Events --------------------------------------------------------------------------------------------------
    const nodes = $('#nodes');
    nodes.addEventListener('click', (ev) => {
      const n = ev.target.closest('.node');
      if (!n) return;
      const id = n.dataset.id;
      if (ev.target.closest('.fold')) { toggle(id); return; }
      select(id === sel ? '' : id, false);
    });
    // Pointing at a card while holding Ctrl lights its connections; letting go of Ctrl puts the highlight back.
    let under = '', ctrl = false;
    const setHover = () => { const id = ctrl ? under : ''; if (id !== hover) { hover = id; highlight(); } };
    nodes.addEventListener('pointerover', (ev) => {
      let n = ev.target.closest('.node');
      // An open top-level card spans the whole map: its empty space isn't "over" it, only its header is.
      if (n && n.classList.contains('group') && !byId.get(n.dataset.id).parent && !ev.target.closest('.head')) n = null;
      under = n ? n.dataset.id : '';
      ctrl = ev.ctrlKey;
      setHover();
    });
    nodes.addEventListener('pointerleave', () => { under = ''; setHover(); });
    window.addEventListener('keydown', (ev) => { if (ev.key === 'Control' && !ctrl) { ctrl = true; setHover(); } });
    window.addEventListener('keyup', (ev) => { if (ev.key === 'Control') { ctrl = false; setHover(); } });
    window.addEventListener('blur', () => { ctrl = false; setHover(); });
    $('#wires').addEventListener('click', (ev) => {
      const g = ev.target.closest('[data-w]');
      if (!g) return;
      edgeSel = Number(g.dataset.w);
      sel = '';
      setPanel(true);
      highlight();
      showPanel();
    });
    canvas.addEventListener('click', (ev) => {
      if (ev.target.closest('.node, [data-w], #zoom')) return;
      if (sel || edgeSel >= 0) select('', false);
    });
    $('#pbody').addEventListener('click', (ev) => {
      const a = ev.target.closest('[data-go]');
      if (a) { ev.preventDefault(); select(a.dataset.go, true); return; }
      const f = ev.target.closest('[data-follow]');
      if (f) { follow(trace?.id === f.dataset.follow ? '' : f.dataset.follow); return; }
      const m = ev.target.closest('[data-more]');
      if (m) showPanel(Number(m.dataset.more));
    });
    $('#p-close').addEventListener('click', () => setPanel(false));
    $('#p-open').addEventListener('click', () => { setPanel(true); showPanel(); });
    for (const t of [tDeploy, tInfra, tGen, tTest]) t.addEventListener('change', () => {
      store.set('deploy', tDeploy.checked); store.set('infra', tInfra.checked); store.set('gen', tGen.checked); store.set('test', tTest.checked);
      edgeSel = -1;
      layout();
      showPanel();
    });
    const dirLabel = () => { $('#b-dir').textContent = dir === 'RIGHT' ? 'Left to right' : 'Top to bottom'; };
    $('#b-dir').addEventListener('click', async () => { dir = dir === 'RIGHT' ? 'DOWN' : 'RIGHT'; store.set('dir', dir); dirLabel(); await layout(); fit(); });
    // Open all opens every card with something inside, down to files and the types that hold methods, except the
    // "Other files" sections (build files, docs, assets) and what is in them.
    const inOther = (id) => id.startsWith('o:') || ancestors(id).some((x) => x.startsWith('o:'));
    $('#b-all').addEventListener('click', async () => { open = new Set([...byId.keys()].filter((id) => children(id).length && !inOther(id))); await layout(); fit(); });
    $('#b-none').addEventListener('click', async () => { open = new Set(); await layout(); fit(); });
    document.addEventListener('keydown', (ev) => {
      if (ev.target.closest('input')) return;
      if (ev.key === 'Escape') { if (trace) follow(''); else select('', false); }
      else if (ev.key === '+' || ev.key === '=') zoomBy(1.25);
      else if (ev.key === '-') zoomBy(0.8);
      else if (ev.key === '0') fit(1.2);
    });
    window.addEventListener('hashchange', () => select(decodeURIComponent(location.hash.slice(1)), true));

    // Search: element names, ids, tech and summaries, then files (which go to their owner).
    const q = $('#q'), hits = $('#hits');
    let found = [], cur = 0;
    function search() {
      const s = q.value.trim().toLowerCase();
      if (!s) { hits.hidden = true; return; }
      const head = (e) => (e.name + ' ' + e.id + ' ' + (e.tech || []).join(' ')).toLowerCase();
      const els = D.elements.filter((e) => head(e).includes(s)).concat(D.elements.filter((e) => !head(e).includes(s) && e.summary.toLowerCase().includes(s)));
      const fs = (D.files || []).filter((f) => f.owner && f.path.toLowerCase().includes(s)).slice(0, 20);
      found = els.slice(0, 20).map((e) => ({ id: e.id, h: `${esc(e.name)}<small>${esc(KIND_NAME[e.kind] || e.kind)} · ${esc(e.id)}</small>` }))
        .concat(fs.map((f) => ({ id: f.owner, h: `<code>${esc(f.path)}</code><small>in ${esc(name(f.owner))}</small>` })));
      cur = 0;
      hits.innerHTML = found.length ? found.map((x, i) => `<button type="button" data-i="${i}" class="${i === cur ? 'on' : ''}">${x.h}</button>`).join('') : '<p style="padding:8px 12px;margin:0">Nothing matches.</p>';
      hits.hidden = false;
    }
    q.addEventListener('input', search);
    q.addEventListener('keydown', (ev) => {
      if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
        ev.preventDefault();
        if (!found.length) return;
        cur = (cur + (ev.key === 'ArrowDown' ? 1 : found.length - 1)) % found.length;
        hits.querySelectorAll('button').forEach((b, i) => b.classList.toggle('on', i === cur));
      } else if (ev.key === 'Enter' && found[cur]) { select(found[cur].id, true); hits.hidden = true; }
      else if (ev.key === 'Escape') { q.value = ''; hits.hidden = true; }
    });
    hits.addEventListener('click', (ev) => { const b = ev.target.closest('[data-i]'); if (b) { select(found[Number(b.dataset.i)].id, true); hits.hidden = true; } });
    document.addEventListener('click', (ev) => { if (!ev.target.closest('#find')) hits.hidden = true; });

    // Go.
    dirLabel();
    setPanel(store.get('panel', window.innerWidth > 1000));
    showPanel();
    apply();
    layout().then(() => {
      if (!fitted) { firstView(); fitted = true; }
      const first = decodeURIComponent(location.hash.slice(1));
      if (first && byId.has(first)) select(first, true);
    });
  }
}
