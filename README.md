# DHT Tracker

DHT Tracker visualizes BitTorrent’s distributed hash table (DHT). In the Lookup Lab, press **Step** to see how each round chooses nodes and follows referrals, then try the timeout or empty-result scenario. The live Observatory shows traffic on the 160-bit Ring, a peer Graph, historical Stats, and a rolling torrent feed.

- [Open the full live Observatory](https://dht-tracker.esdy.cc/#ring)
- [Graph](https://dht-tracker.esdy.cc/#graph) · [Stats](https://dht-tracker.esdy.cc/#stats) · [Torrent feed](https://dht-tracker.esdy.cc/#stats/torrents) · [Lookup Lab](https://dht-tracker.esdy.cc/lab)
- [Open the standalone lab on GitHub Pages](https://amanverasia.github.io/dht-tracker/)
- [Download the standalone Lab or Go probe](https://github.com/amanverasia/dht-tracker/releases/latest)
- [Read the Codex Evidence Pack](docs/codex-evidence/README.md)

## Run it

**Offline lab.** Download `dht-tracker.html` and open it in a browser. Pick a healthy lookup, a timed-out node, or an empty result. The app runs locally, including the visualization, playback and typography. **Settings** carries all seven Observatory palettes, a configurable system pair, and editorial or terminal headings.

**Real UDP lookup.** Unpack the collector archive for your platform, keep the executable and `index.html` together, and run the executable. Open `http://127.0.0.1:8090`, choose **Live network**, and select **Run live lookup**. Use `./dht-tracker -once` for a JSON report in the terminal. The collector sends at most 16 read-only `find_node` queries per run. The live ring shows observed activity in 360 keyspace slices, referral chords, and numbered query hops. The side panels show latency, shared prefix length, and referral counts. It discards node addresses and does not persist reports to disk.

The lab models `get_peers` with synthetic contacts. The live probe uses `find_node` on a random target to show real routing behavior. See [BEP 5](https://www.bittorrent.org/beps/bep_0005.html) for the protocol.

## Self-host the full Observatory

The Observatory uses Node 24.15+ (major version 24) or Node 22.22.2+ (major version 22), and Go 1.27.4+. The Go executable embeds the original Vite frontend and serves it, the WebSocket, and the feeds on the same origin.

```sh
cd observatory
npm --prefix web ci
npm --prefix web run build
go build -o bin/dhtviz ./cmd/dhtviz
./bin/dhtviz -config config/self-host.toml
```

Open `http://127.0.0.1:8092`. Use your own HTTPS reverse proxy or tunnel for public access, and set `public_url` in the TOML to match. The collector needs outbound DNS, UDP for DHT queries, and TCP to retrieve torrent metadata. Listening on a reachable UDP port improves inbound observations. The dashboard can publish through an outbound tunnel from behind NAT.

Use the built Go server to preview the hosted Lookup Lab at `/lab`. The build generates this route’s HTML and assets after Vite compiles the dashboard.

**What is stored.** The full Observatory writes torrent metadata, time-series samples, and daily aggregate history to SQLite in `observatory/data`. The recent feed and searchable index cover 48 hours. The daily archive API offers up to 365 days of aggregates. Downloads of torrent contents are outside the metadata pipeline, and public responses omit peer addresses. Each deployment accumulates its own history from startup. The standalone probe keeps up to 12 recent samples in memory.

## Build the standalone Lab and probe

The standalone build uses Node 20+ and Go 1.23+ and has no package dependencies.

```sh
npm test
go test ./...
go vet ./...
npm run build
go build -o dist/dht-tracker ./cmd/dht-tracker
```

The browser build is `dist/index.html`. Start `./dist/dht-tracker` for live lookups.

## Point GitHub Pages at EC2

The GitHub Pages deployment serves static HTML. A separately hosted collector can run periodically on an EC2 instance or another machine with outbound IPv4 UDP and DNS.

1. Copy the Linux archive matching the instance architecture, then extract it and start the binary:

   ```sh
   ./dht-tracker -feed-origin https://amanverasia.github.io -interval 2m
   ```

   Keep the collector running with a process supervisor. It binds to localhost and exposes the latest completed report at `/api/latest`. The report includes the latest lookup trace and an activity total over the last 12 successful collections. The live browser view checks for new reports every 12 seconds while open. An outbound-only probe works behind NAT if outbound UDP and its replies are permitted. The collector needs no inbound UDP rule.

2. Serve `GET /api/latest` through an HTTPS reverse proxy. For example, point a DNS name at the VM and use this Caddy configuration, replacing the hostname:

   ```caddyfile
   dht-feed.example.com {
       handle /api/latest {
           reverse_proxy 127.0.0.1:8090
       }
       handle {
           respond 404
       }
   }
   ```

   Allow inbound TCP 443 and the certificate validation traffic required by your TLS setup. Use the Pages **origin** in `-feed-origin`, including the scheme and leaving off the project path. The endpoint serves an aggregate report and returns 503 until the first report is ready.

3. Verify the feed returns HTTP 200 and `Access-Control-Allow-Origin: https://amanverasia.github.io`:

   ```sh
   curl -fsSi -H 'Origin: https://amanverasia.github.io' https://dht-feed.example.com/api/latest
   ```

4. In the deployed lab, open **Live network** and enter the HTTPS endpoint. A judge link can include it directly, for example `?feed=https%3A%2F%2Fdht-feed.example.com%2Fapi%2Flatest` after the Pages URL.

The maintainer’s Estudely DHT Observatory preceded this project. The full frontend and collector were ported from upstream revision `b2a74dc` into `observatory/`. The lab also reuses the appearance system, Canvas ring paths, and protocol codecs. Its 360-slice wave uses synthetic crawl activity and the numbered replay follows the scenario’s simulated queries. Source Serif 4 and IBM Plex Mono are distributed under the SIL Open Font License. See the evidence pack for provenance.
