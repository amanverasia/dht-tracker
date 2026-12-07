'use strict';

const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const read = file => fs.readFileSync(path.join(root, 'src', file), 'utf8');
const sources = ['engine.js', 'scenarios.js', 'app.js'].map(read).join('\n');
const html = read('index.html')
  .replace('<!-- STYLES -->', () => '<style>\n' + read('styles.css') + '\n</style>')
  .replace('<!-- SCRIPTS -->', () => '<script>\n' + sources.replace(/<\/script/gi, '<\\/script') + '\n</script>');
const dist = path.join(root, 'dist');
fs.mkdirSync(dist, { recursive: true });
fs.writeFileSync(path.join(dist, 'index.html'), html);
