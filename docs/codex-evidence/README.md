# Codex Evidence Pack

DHT Tracker is Aman Verasia’s solo entry for the GeeksforGeeks × OpenAI 1-Month Build Challenge. Workshop date: November 21, 2026. This log started December 7, 2026.

The challenge work includes the new Lookup Lab and its deterministic scenarios, a bounded standalone Go probe, and the workflow that builds and ships both. The full Observatory is a Codex-assisted port of the maintainer’s existing frontend and collector from revision `b2a74dc`, with a separate deployment and an integrated Lab. The Lab reuses the original appearance and ring renderer, and the probe adapts the original bencode and KRPC codecs. [Original Estudely DHT Observatory](https://dht.esdy.cc/) · [Challenge demo](https://dht-tracker.esdy.cc/#ring)

## Understand

- **Task.** Inspect the existing Observatory and determine what could run independently of its Oracle crawler. Identify an interaction that explains a lookup rather than duplicating the production dashboard.
- **Codex.** GPT‑6.2‑Sol, high reasoning effort, in T3 Code. Read the private local checkout for architectural context, checked the existing public endpoint, and extracted deliverables and rubric from the organizer’s screenshots.
- **Decision.** The new lab must work with the production origin offline. The live view must use a fresh collector built from this repository, locally or on another host.
- **Result.** A public repo with commit history and `AGENTS.md`, this evidence pack, and an independently runnable build. The rubric describes eight stages, beginning with Understand and ending with Automate. The middle headings below will record the activities performed. The organizer’s exact stage names have yet to be verified.

## Plan

- Defined three repeatable lab scenarios and two delivery paths: a portable HTML file for judges and an optional Go runtime for real UDP.
- Chose a snapshot API for Pages and EC2. It uses an explicit HTTPS endpoint and CORS for the Pages origin. The collector can also run locally behind NAT.
- Revised the original idea after the maintainer clarified that this release must run independently of the Observatory. The existing site supplied architectural context and source code. No service call to it is required.

## Design

- The lab shows the keyspace, XOR-ordered candidates, and the story for each round together. Selected scenarios isolate successful peer discovery, timeouts, and an exhausted shortlist.
- The lab illustrates `get_peers` with 8-bit IDs. The real probe uses `find_node` and full 160-bit IDs. It intentionally exposes aggregates so the judge can see progress without remote addresses.
- Codex inspected the organizers’ rubric and used the BitTorrent protocol specification to check the XOR and UDP assumptions.

## Build

- Wrote the deterministic JavaScript engine and single-file browser application, plus the new Go probe, HTTP routes, and EC2 feed mode.
- Adapted the bencode and KRPC packages and their tests from Estudely DHT Observatory at revision `b2a74dc`. Rewrote the import path and added read-only flag encoding. The appearance, ring renderer, and full Observatory ports are documented in the later entries.

## Test

- Node tests cover ordering, overlapping peer replies, timeouts, an empty result, duplicate referrals and repeatability.
- The Go integration test uses UDP sockets on loopback to verify referrals, transaction matching, read-only requests and the public-address filter.

## Review and improve

- Traced a healthy run that showed an unintended timeout. Added the missing reply in the scenario and verified the timeout remains isolated to its dedicated scenario.
- Bounded the network and candidate budget, filtered non-public candidates, and kept the local on-demand endpoint out of feed mode.

## Ship

- The browser build creates one portable HTML file. The Go binary and the same file can be packaged together for local use.

## Automate

- GitHub Actions checks the Go and JavaScript code, builds the static application, and deploys main to Pages.
- The initial standalone build used GPT‑6.2‑Sol at high reasoning effort to work through source reuse, network semantics, and the boundary between the offline Lab and live probe. The unit tests, packet tests, build and deployment provide independent checks.

### Verification run · December 7, 2026

- `npm test`, `go test ./...`, `go vet ./...`, and `npm run build` passed locally. The HTTP tests cover the exact feed origin and local-only triggering.
- Headless Chromium exercised step, reset, autoplay, scenario switching, a 390 px layout, and the standalone file with networking disabled. The lab made zero HTTP requests. An intercepted HTTPS response exercised the Pages feed UI.
- A real run of `go run ./cmd/dht-tracker -once` reached Mainline DHT: 16 queries, 8 replies and 53 new referrals, with a best shared prefix of 19 bits. Results vary with the network and the random target.
- `go test -race ./...` also passed. Chromium clicked **Run live lookup** against the local Go server and rendered 11 real replies from 16 queries.
- The public Pages URL returned HTTP 200 and served a byte-for-byte match of the local build. The release includes standalone HTML and collector archives for macOS (Arm and Intel), Linux (Arm and x86-64), and Windows (x86-64). The actual UDP and browser tests ran on macOS Arm. The remaining binaries were cross-compiled.
- The feed contract is covered by Go HTTP tests and a browser test with a controlled HTTPS response. A judge-facing EC2 feed has not been provisioned.

[Build commit](https://github.com/amanverasia/dht-tracker/commit/fd0cffa4d012bce694dea2c8b2455abb917ee2e0) · [GitHub Actions](https://github.com/amanverasia/dht-tracker/actions/workflows/pages.yml) · [Pages demo](https://amanverasia.github.io/dht-tracker/) · [Runnable release](https://github.com/amanverasia/dht-tracker/releases/tag/v1.0.0)

## Appearance revision · December 7, 2026

- The maintainer asked for the public entry to feel like the existing Observatory. Codex opened the production Stats, Ring and Settings views in a browser, then confirmed the locally available design source against the rendered palettes and loaded fonts.
- Reused the Observatory’s palette tokens. Bundled Source Serif 4 and IBM Plex Mono under their included OFL licenses. Rebuilt the lookup screen around an ink ring, curved referral chords, and compact panels. The ring and panels read both the chosen palette and the current simulated round.
- Chromium verified the background token for each of the seven palettes, the configured system-mode pair, saved preferences, both heading treatments, loaded font faces, and no HTTP requests in the offline lab. It also checked a 390 px viewport, round navigation, the timeout scenario, and an intercepted HTTPS feed response.
- This appearance pass used GPT‑6.2‑Sol at high reasoning effort. The browser inspection, palette checks and screenshots were used to verify the result against the source rather than infer the visual style from repository documentation.

## Original ring port · December 7, 2026

- The maintainer asked to reuse the private repository’s ring implementation directly. Codex replaced the initial custom drawing routine with the Observatory’s 360-slice geometry, interpolated and animated wave, curved chords, tick marks, and numbered lookup replay. The source was taken from `web/src/lenses/ring.ts` and `ring-math.ts` at `b2a74dc` and adapted to the standalone layout.
- The adapter maps simulated query IDs onto the original renderer’s slices, reports successful and timed-out hops in order, and supplies a seeded background crawl so the self-contained lab can exercise the wave without an API.
- Node tests verify angle wrap, interpolation, viewport bounds and deterministic replay input. Offline Chromium exercised stage changes, palette redraw, stable reduced motion, keyboard slice inspection, mobile width, and view switching with no HTTP requests. This work used GPT‑6.2‑Sol at high reasoning effort.

## Feed deployment check · December 7, 2026

- Caddy's default sorting put the original 404 response ahead of the reverse proxy. Codex corrected the setup guide to use mutually exclusive path and fallback routes.
- A local Caddy process forwarded the Pages origin to the Go feed. The endpoint returned the correct CORS header and a real Mainline report with 9 replies across 16 queries. The fallback returned 404. This was an HTTP loopback test. The EC2 instance, public TLS certificate, and judge-facing feed still need provisioning and verification.

## Public Mainline feed · December 7, 2026

- Deployed the verified Linux Arm64 release on the maintainer’s Oracle VM. The collector and connector run as two separate services. A dedicated Cloudflare Tunnel publishes only the snapshot path.
- The public HTTPS path returned 200 and the GitHub Pages CORS header. An automated Chromium visit from the deployed Pages origin rendered 10 real replies across 16 queries. The tunnel returned 404 on the hostname root and the original Observatory returned 200 independently.
- [Open the verified live view](https://amanverasia.github.io/dht-tracker/?feed=https%3A%2F%2Fdht-feed.esdy.cc%2Fapi%2Flatest) · [Public aggregate feed](https://dht-feed.esdy.cc/api/latest)

## Live Observatory ring

- The maintainer pointed out that the original live view only presented query rows. Codex connected real collector observations to the ported Observatory canvas. The server publishes coarse 360-slice counts and referral chords. The browser draws the observation window and replays the latest lookup, with the event details in a side panel. Queries with no known slice remain in the event panel.
- The Oracle boot entry waits for the project volume. A test stopped the collector and its dedicated tunnel, then ran the registered command in a clean environment. Both project processes restarted and the original Observatory's process IDs stayed the same.
- Verified the deployed Pages build in Chromium against the public Oracle feed. The canvas rendered data for 11 replies, 45 referral chords, and 19 active keyspace slices in the checked snapshot. The 390 px layout and offline scenario still ran.

## Full Observatory port · December 7, 2026

- The maintainer asked for the original Graph, Stats, and torrent feed. Codex ported the maintainer’s Go collector and Vite frontend from Observatory revision `b2a74dc`. The dashboard uses the original view implementations, styles, and WebSocket protocol. GitHub Pages still hosts the standalone lab and now links to the full dashboard.
- Deployed a separate service and SQLite database on the Oracle VM. The 48-hour index, time-series samples, and daily rollups are populated by the new collector. The database started empty. The new service uses its own DHT identity and public hostname. It applies the upstream public metadata filters and disables the raw visitor-address log.
- The lab’s 12 JavaScript tests, both Go test suites and vet runs, the Vite build, all 450 Observatory frontend tests, and the bundle limits passed. Four local Chromium tests covered the Ring and its live socket, Graph, Stats, and both feed formats.
- GitHub’s shared runner measured a 60 ms best scan at one million synthetic nodes against the upstream 50 ms limit. The full suite passed on the local machine. CI excludes that fixed-time assertion and still runs the functional suite.
- Public Chromium rendered the Ring, Graph, Stats charts, and the torrent panel. The live WebSocket delivered a frame with 456 graph nodes and 452 edges. The public JSON Feed returned nine newly indexed entries, and RSS returned HTTP 200. The boot script restarted the new service in a clean environment. All nine torrent records and the historical samples persisted across that restart.
- Codex ran this integration and verification pass with GPT‑6.2‑Sol at medium reasoning effort.

[Live Observatory](https://dht-tracker.esdy.cc/#ring) · [Graph](https://dht-tracker.esdy.cc/#graph) · [Stats](https://dht-tracker.esdy.cc/#stats) · [Torrent feed](https://dht-tracker.esdy.cc/#stats/torrents)

## One judge-facing site · December 7, 2026

- Added the interactive Lookup Lab to the Observatory at `/lab`, with bidirectional navigation between the lab and the live Ring, Graph, and Stats. The hosted pages share the same appearance preferences. The standalone Pages build and downloadable HTML are available for offline use.
- The Go executable embeds both pages. The hosted lab uses same-origin scripts and fonts under the Observatory's existing Content Security Policy.
- Local and public Chromium checks traversed Ring → Lookup Lab → Graph, stepped a simulation, and verified that a palette change persisted back to the live view. The public check used a 390 px viewport and verified there was no horizontal overflow. Cloudflare's inline challenge script was blocked by the site's policy. Navigation and live data continued to work.
- The lab and Observatory test suites, Vite build, bundle checks, and Go vet passed. This pass used GPT‑6.2‑Sol at medium reasoning effort.

[Judge entry point](https://dht-tracker.esdy.cc/#ring) · [Hosted Lookup Lab](https://dht-tracker.esdy.cc/lab)

## Lookup Lab ring alignment · December 7, 2026

- Compared both public views in the browser. The Lab ring sat left of the viewport center and its synthetic activity made a thick band around the full circle. The live Ring was centered and showed sparse peaks, referral curves, and discovery ticks.
- Centered the hosted Lab ring, sized it to the desktop Observatory proportions, and aligned its navigation and toolbar placement. The seeded background now has quiet slices, activity peaks, faint referral curves, and ticks from the opening round. The numbered lookup replay still follows the selected scenario.
- Chromium verified the ring center and round controls at 320, 390, 768, 1025, and 1280 px. At 1280 × 800, the rendered Lab center was (640, 425) with a radius of 190 px. The standalone lab advanced offline with zero network requests. The hosted navigation and shared appearance smoke test passed.
- The 12 lab tests, 450 Observatory frontend tests, both Go suites and vet runs, both frontend builds, and the Observatory bundle limits passed. The public host served matching CSS and JavaScript and the updated Lab markup after the deployment. The Observatory health check passed. Codex used GPT‑6.2‑Sol at medium reasoning effort.

## Shared Observatory header · December 7, 2026

- The hosted Lab now uses the Observatory shell and the same header component as Ring, Graph, and Stats. Search, command palette, terminal, Settings, About, and the first-visit hint come from that shared header. The active view and simulation indicator identify the Lab.
- Desktop Chromium verified identical header controls and search-field bounds, then stepped the simulation and switched themes before returning to Graph. At 390 px, the Lab stayed below the wrapped header and Step sent two simulated queries. The standalone file opened Settings and stepped the simulation with zero HTTP requests.
- Both JavaScript and Go suites, Go vet, the builds, and the Observatory bundle limits passed. After deployment, both public URLs referenced the verified shared assets and the health check passed. Codex used GPT‑6.2‑Sol at medium reasoning effort.

## Submission review · December 8, 2026

- Codex used GPT‑6.2‑Sol at high reasoning effort in T3 Code. Three parallel subagents independently reviewed the submission materials, the standalone Lab and probe, and the Observatory integration. The main agent verified the findings and made the changes.
- Clarified how to try the Lab and which parts came from the original Observatory. Corrected the privacy copy to match aggregate traffic counting. Fixed the Guided Tours handoff from the Lab and preserved live query numbers when a hop has no known ring position. Made the simulated background’s meaning visible beside the legend and made the standalone test command portable across shells.
- Reproduced an existing Ring Tools smoke-test failure on the unmodified submission commit. The connection status can move the entire panel when the header reflows. The test now checks the controls against their panel so it measures the halo and sound toggles directly.
- Locally, all 462 frontend unit tests and all 48 Observatory browser tests passed, along with both Go test and vet runs, both builds, and the Observatory lint and bundle checks. Chromium opened the standalone HTML at 390 px with networking disabled. Step sent two simulated queries, the legend caption was visible, and the page made zero HTTP requests.
