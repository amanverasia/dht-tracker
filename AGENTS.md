# DHT Tracker

DHT Tracker is a static lookup lab paired with a standalone Go probe for the BitTorrent Mainline DHT.

- `src/engine.js` computes deterministic rounds. `src/scenarios.js` owns synthetic inputs.
- `src/app.js`, `src/index.html` and `src/styles.css` own the interface. The Observatory palettes and settings live in `src/themes.css` and `src/appearance.js`. Keep the licensed fonts embedded in the offline build. The production Observatory renderer was ported into `src/observatory-ring.js` and `src/ring-math.js`. Keep simulated data adaptation in `src/ring-frame.js`.
- `internal/probe` runs bounded read-only UDP lookups using the shared codecs under `internal/bencode` and `internal/krpc`.
- Run `npm test`, `go test ./...`, `go vet ./...` and `npm run build`. The build writes `dist/index.html` for offline use and static hosting.
- Keep the lab offline by default. Label simulation and live data clearly. Avoid adding a production Observatory dependency.
- Keep node endpoints out of output and fixtures. Preserve public IPv4 filtering, transaction validation and lookup budgets.
- Update `docs/codex-evidence/README.md` alongside material changes. Record observed results and actual Codex settings. Exclude private account and production data.
