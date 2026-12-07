'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { settingsFrom, activePalette } = require('../src/appearance.js');

test('invalid persisted appearance falls back to the Observatory defaults', () => {
  const settings = settingsFrom({ theme: 'unknown', font: 'sans', systemLight: 'vt320', systemDark: 'paper' });
  assert.deepEqual(settings, { theme: 'system', font: 'editorial', systemLight: 'paper', systemDark: 'midnight' });
  assert.equal(activePalette(settings, false), 'paper');
  assert.equal(activePalette(settings, true), 'midnight');
});

test('system mode honors the selected light/dark pair and manual choice overrides it', () => {
  const settings = settingsFrom({ theme: 'system', font: 'mono', systemLight: 'lcd', systemDark: 'vt320' });
  assert.equal(activePalette(settings, false), 'lcd');
  assert.equal(activePalette(settings, true), 'vt320');
  assert.equal(settings.font, 'mono');
  assert.equal(activePalette({ ...settings, theme: 'blueprint' }, false), 'blueprint');
});
