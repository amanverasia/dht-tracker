'use strict';

const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const read = file => fs.readFileSync(path.join(root, 'src', file), 'utf8');
const fontDir = path.join(root, 'assets', 'fonts');

const faces = [
  ['IBM Plex Mono', '400', 'ibm-plex-mono-latin-400-normal.woff2'],
  ['IBM Plex Mono', '500', 'ibm-plex-mono-latin-500-normal.woff2'],
  ['Source Serif 4 Variable', '200 900', 'source-serif-4-latin-opsz-normal.woff2'],
];
const fonts = faces.map(([name, weight, file]) => {
  const encoded = fs.readFileSync(path.join(fontDir, file)).toString('base64');
  return `@font-face{font-family:"${name}";font-style:normal;font-weight:${weight};font-display:swap;src:url(data:font/woff2;base64,${encoded}) format("woff2");}`;
});
const license = ['IBM-Plex-Mono-OFL.txt', 'Source-Serif-4-OFL.txt'].map(file =>
  fs.readFileSync(path.join(fontDir, file), 'utf8')).join('\n');
const styles = [...fonts, read('themes.css'), read('styles.css')].join('\n');
const sources = ['engine.js', 'scenarios.js', 'ring-math.js', 'ring-frame.js', 'observatory-ring.js', 'appearance.js', 'app.js'].map(read).join('\n');
const html = read('index.html')
  .replace('<!-- STYLES -->', () => '<!--\n' + license + '\n-->\n<style>\n' + styles + '\n</style>')
  .replace('<!-- SCRIPTS -->', () => '<script>\n' + sources.replace(/<\/script/gi, '<\\/script') + '\n</script>');
const dist = path.join(root, 'dist');
fs.mkdirSync(dist, { recursive: true });
fs.writeFileSync(path.join(dist, 'index.html'), html);
