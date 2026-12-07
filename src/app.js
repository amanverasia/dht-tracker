'use strict';

(() => {
  const byId = id => document.getElementById(id);
  const hex = byte => byte.toString(16).padStart(2, '0').toUpperCase();
  const statuses = { queued: 'Queued', referrals: 'Replied', peers: 'Peers', timeout: 'Timed out', reply: 'Replied', query_error: 'Query error' };
  const colors = { queued: '#a1b3c3', referrals: '#7eaeea', peers: '#60e4c1', timeout: '#ffc17d' };
  const select = byId('scenario');
  const canvas = byId('ring');
  const context = canvas.getContext('2d');
  let scenario;
  let history;
  let position = 0;
  let timer;

  dhtScenarios.forEach((item, index) => select.add(new Option(item.name, index)));

  function tag(name, value = '') {
    const element = document.createElement(name);
    element.textContent = value;
    return element;
  }

  function table(headings, rows) {
    const result = tag('table');
    const headingRow = result.createTHead().insertRow();
    for (const name of headings) {
      const heading = tag('th', name);
      heading.scope = 'col';
      headingRow.append(heading);
    }
    const body = result.createTBody();
    for (const row of rows) {
      const line = body.insertRow();
      for (const [index, item] of row.entries()) {
        const cell = line.insertCell();
        cell.textContent = item;
        if (index === row.length - 1) {
          cell.className = 'status-' + Object.keys(statuses).find(key => statuses[key] === item);
        }
      }
    }
    return result;
  }

  function draw() {
    const { width, height } = canvas.getBoundingClientRect();
    if (!context || !width || !height || !history) return;
    const scale = window.devicePixelRatio || 1;
    canvas.width = width * scale;
    canvas.height = height * scale;
    const ctx = context;
    ctx.scale(scale, scale);
    ctx.translate(width / 2, height / 2);
    const radius = Math.min(width, height) * .36;
    const coordinates = (id, r = radius) => {
      const angle = id / 256 * Math.PI * 2 - Math.PI / 2;
      return [Math.cos(angle) * r, Math.sin(angle) * r];
    };
    function line(from, to, color) {
      ctx.strokeStyle = color;
      ctx.beginPath();
      ctx.moveTo(...from);
      ctx.lineTo(...to);
      ctx.stroke();
    }
    function circle(x, y, size, color) {
      ctx.fillStyle = color;
      ctx.beginPath();
      ctx.arc(x, y, size, 0, Math.PI * 2);
      ctx.fill();
    }
    function label(text, x, y, color, size = 12) {
      ctx.fillStyle = color;
      ctx.font = size + 'px ui-monospace, monospace';
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(text, x, y);
    }

    for (const fraction of [.34, .66, 1]) {
      ctx.strokeStyle = '#2b4554';
      ctx.beginPath();
      ctx.arc(0, 0, radius * fraction, 0, Math.PI * 2);
      ctx.stroke();
    }
    for (let tick = 0; tick < 256; tick += 4) {
      const major = tick % 64 === 0;
      line(coordinates(tick, radius + 4), coordinates(tick, radius + (major ? 13 : 8)), major ? '#7793a5' : '#3d5669');
      if (major) {
        line([0, 0], coordinates(tick), '#233b49');
        label(hex(tick), ...coordinates(tick, radius + 23), '#a1b3c3');
      }
    }

    const round = history[position];
    const clusters = new Map();
    const radii = new Map();
    const ordered = [...round.candidates].sort((a, b) => a.id - b.id);
    for (const node of ordered) {
      const close = Math.floor(node.id / 16);
      const stack = clusters.get(close) ?? 0;
      clusters.set(close, stack + 1);
      radii.set(node.id, radius - stack * 19);
    }
    for (const event of round.events) {
      for (const referral of event.nodes ?? []) {
        line(coordinates(event.id, radii.get(event.id)), coordinates(referral, radii.get(referral)), '#507b92');
      }
    }
    for (const node of ordered) {
      const distance = radii.get(node.id);
      const [x, y] = coordinates(node.id, distance);
      circle(x, y, 4, colors[node.status]);
      label(hex(node.id), ...coordinates(node.id, distance - 10), colors[node.status], 10);
    }

    const [x, y] = coordinates(scenario.target, radius + 5);
    circle(x, y, 8, '#112f2e');
    circle(x, y, 4, '#60e4c1');
    label(hex(scenario.target), 0, -5, '#e7fff7', width > 480 ? 39 : 34);
    label('TARGET', 0, 26, '#60e4c1', 11);
  }

  function explain(event) {
    const id = '0x' + hex(event.id);
    if (event.type === 'timeout') return id + ' timed out. The next round will skip it.';
    if (event.type === 'peers') return id + ' returned ' + event.peers.join(', ') + '.';
    if (!event.nodes.length) return id + ' returned no new referrals.';
    return id + ' introduced ' + event.nodes.map(node => '0x' + hex(node)).join(', ') + '.';
  }

  function render() {
    const round = history[position];
    const last = history.length - 1;
    byId('round').textContent = 'ROUND ' + position + ' / ' + last;
    byId('target').textContent = '0x' + hex(scenario.target);
    byId('query-count').textContent = round.queryCount + ' ' + (round.queryCount === 1 ? 'query' : 'queries') + ' sent';
    byId('peer-count').textContent = round.peers.length + (round.peers.length === 1 ? ' peer' : ' peers');
    byId('nodes').replaceChildren(table(['Node', 'XOR distance', 'Status'], round.candidates.map(node => [
      '0x' + hex(node.id), '0x' + hex(node.distance), statuses[node.status],
    ])));
    const events = byId('events');
    events.replaceChildren();
    if (position === 0) {
      events.append(tag('p', 'The two seed nodes are queued. Step to send the first queries.'));
    } else {
      const list = tag('ul');
      for (const event of round.events) list.append(tag('li', explain(event)));
      events.append(list);
      if (position === last) {
        const summary = round.peers.length
          ? 'Lookup complete. Unique peers: ' + round.peers.join(', ') + '.'
          : 'Lookup complete. The closest candidates returned no peers.';
        events.append(tag('p', summary));
      }
    }
    byId('back').disabled = position === 0;
    byId('next').disabled = position === last;
    byId('play').disabled = last === 0;
    byId('play').textContent = timer ? 'Pause' : position === last ? 'Replay' : 'Play';
    draw();
  }

  function halt() {
    clearInterval(timer);
    timer = undefined;
  }

  function seek(to) {
    halt();
    position = Math.max(0, Math.min(to, history.length - 1));
    render();
  }

  function updateScenario() {
    scenario = dhtScenarios[Number(select.value)];
    history = dhtEngine.simulate(scenario);
    byId('scenario-description').textContent = scenario.description;
    seek(0);
  }

  select.addEventListener('change', updateScenario);
  byId('reset').addEventListener('click', () => seek(0));
  byId('back').addEventListener('click', () => seek(position - 1));
  byId('next').addEventListener('click', () => seek(position + 1));
  byId('play').addEventListener('click', () => {
    if (timer) {
      halt();
    } else {
      if (position === history.length - 1) position = 0;
      timer = setInterval(() => {
        position++;
        if (position === history.length - 1) halt();
        render();
      }, 950);
    }
    render();
  });

  function mode(name) {
    halt();
    for (const button of document.querySelectorAll('[data-mode]')) {
      const current = button.dataset.mode === name;
      button.setAttribute('aria-pressed', current);
      byId(button.dataset.mode).hidden = !current;
    }
    if (name === 'lab' && history) render();
  }

  for (const button of document.querySelectorAll('[data-mode]')) {
    button.addEventListener('click', () => mode(button.dataset.mode));
  }
  new ResizeObserver(draw).observe(canvas);

  const local = document.body.dataset.local === 'true';
  const liveStatus = byId('live-status');
  const liveResult = byId('live-result');
  const probe = byId('probe');
  const form = byId('feed-form');
  const field = byId('feed');
  probe.hidden = !local;
  byId('remote-options').hidden = local;
  if (!local) liveStatus.textContent = 'Enter a feed URL to load the latest real lookup.';

  function showReport(report) {
    if (typeof report.target !== 'string' || !/^[0-9a-f]{40}$/i.test(report.target) ||
        !Array.isArray(report.events) || report.events.length > 16) {
      throw new Error('The endpoint did not return a DHT Tracker report.');
    }
    const replyLabel = report.replies === 1 ? ' real reply' : ' real replies';
    const heading = tag('h2', report.replies ? report.replies + replyLabel : 'No replies received');
    const summary = tag('p', report.events.length + ' queries · ' + report.discovered + ' new referrals · best shared prefix ' + report.closestBits + ' bits');
    const target = tag('p', 'Target ' + report.target);
    target.style.overflowWrap = 'anywhere';
    const timeline = tag('div');
    timeline.className = 'live-table';
    timeline.append(table(['Query', 'Prefix bits', 'New referrals', 'RTT', 'Status'], report.events.map((event, index) => [
      index + 1, event.status === 'reply' ? event.sharedPrefixBits : '—',
      event.status === 'reply' ? event.newReferrals : '—',
      event.status === 'reply' ? event.rttMs + ' ms' : '—', statuses[event.status] ?? 'Unknown',
    ])));
    liveResult.replaceChildren(heading, summary, target, timeline);
  }

  async function loadReport(url, options, button) {
    button.disabled = true;
    liveStatus.textContent = options.method ? 'Querying public DHT nodes…' : 'Loading the latest lookup…';
    try {
      const response = await fetch(url, { ...options, credentials: 'omit', cache: 'no-store', signal: AbortSignal.timeout(22000) });
      if (!response.ok) throw new Error('The collector returned HTTP ' + response.status + '.');
      showReport(await response.json());
      liveStatus.textContent = 'Real DHT data';
    } catch (error) {
      liveResult.replaceChildren();
      liveStatus.textContent = (error instanceof TypeError ? 'The feed is unavailable. Check its HTTPS URL and allowed browser origin.' : error.message) +
        ' The lookup lab remains available.';
    } finally {
      button.disabled = false;
    }
  }

  form.addEventListener('submit', event => {
    event.preventDefault();
    const url = new URL(field.value);
    if (url.protocol !== 'https:' || url.username || url.password) {
      liveStatus.textContent = 'Enter an HTTPS feed URL without credentials.';
      return;
    }
    loadReport(url, {}, form.querySelector('button'));
  });

  probe.addEventListener('click', () => loadReport('/api/probe', {
    method: 'POST', headers: { 'X-DHT-Tracker': 'probe' },
  }, probe));

  const configuredFeed = new URLSearchParams(location.search).get('feed');
  if (!local && configuredFeed) {
    field.value = configuredFeed;
    mode('live');
    form.requestSubmit();
  }
  updateScenario();
})();
