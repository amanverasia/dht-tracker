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
const hosted = process.argv[2] === '--hosted';
const dist = path.join(root, hosted ? 'observatory/web/dist' : 'dist');
fs.mkdirSync(dist, { recursive: true });
const fonts = faces.map(([name, weight, file]) => {
  const source = path.join(fontDir, file);
  if (hosted) {
    fs.mkdirSync(path.join(dist, 'lab-fonts'), { recursive: true });
    fs.copyFileSync(source, path.join(dist, 'lab-fonts', file));
  }
  const url = hosted ? `/lab-fonts/${file}` : 'data:font/woff2;base64,' + fs.readFileSync(source).toString('base64');
  return `@font-face{font-family:"${name}";font-style:normal;font-weight:${weight};font-display:swap;src:url(${url}) format("woff2");}`;
});
const license = ['IBM-Plex-Mono-OFL.txt', 'Source-Serif-4-OFL.txt'].map(file =>
  fs.readFileSync(path.join(fontDir, file), 'utf8')).join('\n');
const styles = [...fonts, read('themes.css'), read('styles.css')].join('\n');
const sources = ['engine.js', 'scenarios.js', 'ring-math.js', 'ring-frame.js', 'observatory-ring.js', 'appearance.js', 'app.js'].map(read).join('\n');
if (hosted) {
  const nav = '<nav aria-label="Views"><a href="/#ring">◯ Ring</a><a href="/#graph">✳ Graph</a><a href="/#stats">▤ Stats</a><a href="/lab" aria-current="page">Lookup Lab</a></nav>';
  const html = read('index.html')
    .replace('<!-- STYLES -->', '<!--\n' + license + '\n-->\n<link rel="stylesheet" href="/lab.css">')
    .replace('<!-- SCRIPTS -->', '<script src="/lab.js" defer></script>')
    .replace('data-local="false"', 'data-local="false" data-hosted-lab')
    .replace('<span>Mainline</span>', '<span>Estudely</span>')
    .replace('<nav aria-label="Workspace">', nav + '<nav aria-label="Workspace" hidden>')
    .replace(/    <a class="observatory-link"[^\n]*\n/, '')
    .replace('<title>DHT Tracker</title>', '<title>Lookup Lab · DHT Tracker</title>');
  fs.writeFileSync(path.join(dist, 'lab.html'), html);
  fs.writeFileSync(path.join(dist, 'lab.css'), styles);
  fs.writeFileSync(path.join(dist, 'lab.js'), sources);
} else {
  const html = read('index.html')
  .replace('<!-- STYLES -->', () => '<!--\n' + license + '\n-->\n<style>\n' + styles + '\n</style>')
  .replace('<!-- SCRIPTS -->', () => '<script>\n' + sources.replace(/<\/script/gi, '<\\/script') + '\n</script>');
  fs.writeFileSync(path.join(dist, 'index.html'), html);
}
