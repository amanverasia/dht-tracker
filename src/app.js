'use strict';

(() => {
  const byId = id => document.getElementById(id);
  const hex = byte => byte.toString(16).padStart(2, '0').toUpperCase();
  const statuses = { queued: 'Queued', referrals: 'Replied', peers: 'Peers', timeout: 'Timed out', reply: 'Replied', query_error: 'Query error' };
  const select = byId('scenario');
  const ring = observatoryRing.mount(byId('ring'), byId('ring-tip'), byId('ring-announcement'));
  const liveRing = observatoryRing.mount(byId('live-ring'), byId('live-ring-tip'), byId('live-ring-announcement'));
  let liveFeed;
  let refreshTimer;
  let requesting = false;
  let lastTarget;
  let scenario;
  let history;
  let ringFrames;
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
    byId('round').textContent = position + ' / ' + last;
    byId('target').textContent = '0x' + hex(scenario.target);
    byId('query-count').textContent = round.queryCount;
    byId('peer-count').textContent = round.peers.length;
    for (const step of byId('rounds').querySelectorAll('button')) {
      if (Number(step.value) === position) step.setAttribute('aria-current', 'step');
      else step.removeAttribute('aria-current');
    }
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
    byId('play').textContent = timer ? '❚❚ Pause' : position === last ? '↻ Replay' : '▶ Play';
    ring.setFrame(ringFrames[position]);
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
    ringFrames = labRingFrame.fromRounds(history, scenario.target);
    byId('scenario-description').textContent = scenario.description;
    const steps = history.map((round, index) => {
      const button = tag('button');
      button.type = 'button';
      button.value = index;
      const queries = round.events.length;
      button.setAttribute('aria-label', 'Round ' + index + ', ' + queries + (queries === 1 ? ' query' : ' queries'));
      const bar = tag('span');
      bar.className = 'round-bar';
      bar.setAttribute('aria-hidden', 'true');
      const fill = tag('i');
      fill.style.height = queries * 5 + 'px';
      bar.append(fill);
      button.append(bar, String(index));
      button.addEventListener('click', () => seek(index));
      return button;
    });
    byId('rounds').replaceChildren(...steps);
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
    const liveView = name === 'live';
    byId('source-state').textContent = liveView ? 'live feed' : 'simulation';
    byId('source-state').dataset.live = liveView;
    byId('footer-context').textContent = liveView ? 'Mainline DHT probe' : '8-bit lookup · simulated crawl';
    clearTimeout(refreshTimer);
    if (liveView && liveFeed) loadReport(liveFeed);
    if (!liveView && history) render();
    refreshRings();
  }

  for (const button of document.querySelectorAll('[data-mode]')) {
    button.addEventListener('click', () => mode(button.dataset.mode));
  }

  const local = document.body.dataset.local === 'true';
  const liveStatus = byId('live-status');
  const liveResult = byId('live-result');
  const probe = byId('probe');
  const form = byId('feed-form');
  const field = byId('feed');
  probe.hidden = !local;
  form.hidden = local;
  liveStatus.textContent = local ? 'Run a lookup to start.' : 'Connect an HTTPS collector feed.';

  function refreshRings() {
    ring.refresh();
    liveRing.refresh();
  }

  function showReport(report) {
    if (!report || typeof report.target !== 'string' || !/^[0-9a-f]{40}$/i.test(report.target) ||
        !Array.isArray(report.events) || report.events.length > 16) {
      throw new Error('The endpoint did not return a DHT Tracker report.');
    }
    const changed = report.target !== lastTarget;
    if (!changed) {
      if (report.collectedAt) liveStatus.textContent = 'Updated ' + new Date(report.collectedAt).toLocaleTimeString();
      return;
    }
    const frame = labRingFrame.fromReport(report);
    lastTarget = report.target;
    liveRing.setFrame(frame);
    byId('live-ring-caption').textContent = 'Wave · DHT activity across ' + report.ring.samples + (report.ring.samples === 1 ? ' lookup' : ' lookups') + ' · chords · latest referrals';
    byId('live-replies').textContent = report.replies;
    byId('live-queries').textContent = report.events.length;
    byId('live-referrals').textContent = report.discovered;
    byId('live-prefix').textContent = report.closestBits + ' bits';
    byId('live-target').textContent = 'Target ' + report.target;
    const timeline = tag('div');
    timeline.className = 'live-table';
    timeline.append(table(['#', 'Slice', 'RTT', 'Status'], report.events.map((event, index) => [
      index + 1, event.slice ?? '—', event.status === 'reply' ? event.rttMs + ' ms' : '—',
      statuses[event.status] ?? 'Unknown',
    ])));
    liveResult.replaceChildren(timeline);
    const time = new Date(report.collectedAt);
    liveStatus.textContent = Number.isFinite(time.valueOf()) ? 'Updated ' + time.toLocaleTimeString() : 'Real DHT data';
  }

  async function loadReport(url, options) {
    if (requesting) return;
    requesting = true;
    const button = options ? probe : form.querySelector('button');
    button.disabled = true;
    if (!lastTarget) liveStatus.textContent = options ? 'Querying public DHT nodes…' : 'Loading the latest lookup…';
    try {
      const response = await fetch(url, { ...options, credentials: 'omit', cache: 'no-store',
        signal: AbortSignal.timeout(22000),
      });
      if (!response.ok) throw new Error('Feed returned HTTP ' + response.status + '.');
      showReport(await response.json());
    } catch (error) {
      liveStatus.textContent = error instanceof TypeError ? 'Feed unavailable.' : error.message;
    } finally {
      requesting = false;
      button.disabled = false;
      if (liveFeed && !byId('live').hidden) {
        clearTimeout(refreshTimer);
        refreshTimer = setTimeout(() => loadReport(liveFeed), 12000);
      }
    }
  }

  form.addEventListener('submit', event => {
    event.preventDefault();
    const url = new URL(field.value);
    if (url.protocol !== 'https:' || url.username || url.password) {
      liveStatus.textContent = 'Enter an HTTPS feed URL without credentials.';
      return;
    }
    clearTimeout(refreshTimer);
    liveFeed = url;
    loadReport(liveFeed);
  });

  probe.addEventListener('click', () => loadReport('/api/probe', {
    method: 'POST', headers: { 'X-DHT-Tracker': 'probe' },
  }));

  const configuredFeed = new URLSearchParams(location.search).get('feed');
  if (!local && !document.body.hasAttribute('data-hosted-lab') && configuredFeed) {
    field.value = configuredFeed;
    mode('live');
    form.requestSubmit();
  }
  if (document.body.hasAttribute('data-hosted-lab')) {
    window.addEventListener('settingschange', refreshRings);
  } else {
    appearance.mount(refreshRings);
  }
  updateScenario();
})();
