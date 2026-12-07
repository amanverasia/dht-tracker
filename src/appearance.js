'use strict';

const appearance = (() => {
  const paletteNames = new Map([
    ['system', '◐ System'], ['paper', '☼ Paper (Light)'], ['midnight', '☾ Midnight (Dark)'],
    ['lcd', '▦ LCD Pocket'], ['vt320', '▤ VT320 Amber'], ['phosphor', '▸ Phosphor CRT'],
    ['blueprint', '⌗ Blueprint'], ['mono', '◼ Mono Ink'],
  ]);
  const lightPalettes = ['paper', 'lcd', 'mono'];
  const darkPalettes = ['midnight', 'vt320', 'phosphor', 'blueprint'];
  const fontNames = new Map([['editorial', 'Aa Editorial Serif'], ['mono', '0x Terminal Mono']]);
  function settingsFrom(object) {
    const value = object ?? {};
    return {
      theme: paletteNames.has(value.theme) ? value.theme : 'system',
      systemLight: lightPalettes.includes(value.systemLight) ? value.systemLight : 'paper',
      systemDark: darkPalettes.includes(value.systemDark) ? value.systemDark : 'midnight',
      font: fontNames.has(value.font) ? value.font : 'editorial',
    };
  }

  function activePalette(settings, systemDark) {
    if (settings.theme !== 'system') return settings.theme;
    return systemDark ? settings.systemDark : settings.systemLight;
  }

  function mount(draw) {
    const byId = id => document.getElementById(id);
    const storageKey = document.body.hasAttribute('data-hosted-lab') ? 'dhtviz.settings.v1' : 'dht-tracker.appearance.v1';
    let saved;
    try { saved = JSON.parse(localStorage.getItem(storageKey)); } catch { /* Storage is optional offline. */ }
    const settings = settingsFrom(saved);
    const system = matchMedia('(prefers-color-scheme: dark)');
    const root = document.documentElement;
    const dialog = byId('appearance');
    const groups = [];

    function apply() {
      const palette = activePalette(settings, system.matches);
      root.dataset.palette = palette;
      root.dataset.theme = darkPalettes.includes(palette) ? 'dark' : 'light';
      root.dataset.font = settings.font;
      for (const { button, key, value } of groups) {
        button.setAttribute('aria-pressed', settings[key] === value);
      }
      byId('appearance-active').textContent = paletteNames.get(palette).slice(2);
      draw();
    }

    function buttonGroup(id, key, values, labels) {
      const group = byId(id);
      for (const value of values) {
        const button = document.createElement('button');
        button.type = 'button';
        button.textContent = labels.get(value);
        button.addEventListener('click', () => {
          settings[key] = value;
          try {
            const stored = JSON.parse(localStorage.getItem(storageKey));
            localStorage.setItem(storageKey, JSON.stringify({ ...stored, ...settings }));
          } catch { /* Storage is optional offline. */ }
          apply();
        });
        group.append(button);
        groups.push({ button, key, value });
      }
    }

    buttonGroup('theme-choices', 'theme', paletteNames.keys(), paletteNames);
    buttonGroup('light-choices', 'systemLight', lightPalettes, paletteNames);
    buttonGroup('dark-choices', 'systemDark', darkPalettes, paletteNames);
    buttonGroup('font-choices', 'font', fontNames.keys(), fontNames);
    system.addEventListener('change', apply);
    byId('open-settings').addEventListener('click', () => dialog.showModal());
    apply();
  }

  return { mount, settingsFrom, activePalette };
})();

if (typeof module !== 'undefined') module.exports = appearance;
