# DHT Tracker

The app is a static browser lab for exploring a simplified BitTorrent DHT lookup.
The live view embeds the existing Estudely DHT Observatory on demand.

- `src/engine.js` computes deterministic lookup rounds. `src/scenarios.js` owns the synthetic inputs.
- `src/app.js`, `src/index.html` and `src/styles.css` own the browser UI.
- `npm test` runs the lookup tests. `npm run build` creates the self-contained `dist/index.html`.
- Keep the lab functional offline and label simulated data. The live view may contact the Observatory after the visitor opens it.
- Keep synthetic fixtures free of real addresses and torrent metadata. Run tests and build before delivery.
- Update `docs/codex-evidence/README.md` alongside material changes. Record observed results and actual Codex settings. Exclude private repository contents and account information.
