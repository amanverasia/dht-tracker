package wire

// Public types for the aggregate and "insight" endpoints. Like everything in
// this package they hold counts, slice indexes and labels only: no addresses,
// no node IDs and no infohashes of reported torrents.

// SnapshotTimes lists the stored snapshot times, oldest first, so the Stats
// timelapse can ask for each one by its exact time.
type SnapshotTimes struct {
	Times []int64 `json:"times"`
}

// HistoryPoint is one sampled snapshot: the top countries and clients of
// alive nodes at that moment.
type HistoryPoint struct {
	At        int64    `json:"at"`
	Countries []Bucket `json:"countries"`
	Clients   []Bucket `json:"clients"`
}

// History is the snapshot series behind "client share over time" and the
// day/night heatmap, sampled about every half hour.
type History struct {
	Points []HistoryPoint `json:"points"`
}

// ASInfo describes one network (autonomous system) from aggregate counts of
// alive nodes. Breakdown rows below a small floor are left out.
type ASInfo struct {
	Key       string   `json:"key"` // "AS1136"
	Org       string   `json:"org"`
	Count     int64    `json:"count"`
	Hosting   bool     `json:"hosting"`
	Countries []Bucket `json:"countries"`
	Clients   []Bucket `json:"clients"`
}

// ASNs is the network-owner explorer's data: the busiest networks.
type ASNs struct {
	At    int64    `json:"at"`
	Total int64    `json:"total"` // alive nodes with a known network
	ASNs  []ASInfo `json:"asns"`
}

// SliceAnomaly describes an unusually dense keyspace slice and its hosting/BEP 42 mix.
type SliceAnomaly struct {
	Slice      int     `json:"slice"`
	Nodes      int     `json:"nodes"`
	ZScore     float64 `json:"zScore"`
	HostingPct float64 `json:"hostingPct"`
	BEP42Pct   float64 `json:"bep42Pct"`
}

// Keyspace holds alive-node counts for each of the ring's 360 slices plus
// uniformity metrics and anomaly summaries.
type Keyspace struct {
	At        int64          `json:"at"`
	Nodes     []int          `json:"nodes"`
	Total     int            `json:"total"`
	Mean      float64        `json:"mean"`
	CV        float64        `json:"cv"`
	SkewScore int            `json:"skewScore"`
	HotSlices []int          `json:"hotSlices"`
	Anomalies []SliceAnomaly `json:"anomalies,omitempty"`
	Weather   string         `json:"weather,omitempty"`
}

// WireFrame is one anonymised KRPC message for the live wire teletype.
// It carries slices, a top-byte prefix and synthetic bencode only: zero
// addresses, zero ports and zero full node IDs.
type WireFrame struct {
	Seq     uint64 `json:"seq"`
	At      int64  `json:"at"`
	Dir     string `json:"dir"`
	Method  string `json:"method"`
	Country string `json:"country,omitempty"`
	Client  string `json:"client,omitempty"`
	BEP42   bool   `json:"bep42"`
	BEP51   bool   `json:"bep51,omitempty"`
	Slice   int    `json:"slice"`
	Target  int    `json:"target"`
	Prefix  string `json:"prefix"`
	RTTMs   int    `json:"rttMs,omitempty"`
	Bencode string `json:"bencode"`
	Summary string `json:"summary"`
}

// WireLog holds recent anonymised KRPC frames returned by /api/wire.
type WireLog struct {
	Frames []WireFrame `json:"frames"`
}

// LookupHop is one get_peers query of a lookup, by the ring slice of the
// queried node's ID and whether it answered. The order is the order queried.
type LookupHop struct {
	Slice int  `json:"slice"`
	OK    bool `json:"ok"`
}

// LookupTrace is a finished lookup, anonymised to ring slices: where it was
// heading (the target's slice) and the slices of the nodes it asked.
type LookupTrace struct {
	At     int64       `json:"at"`
	Target int         `json:"target"`
	Hops   []LookupHop `json:"hops"`
}

// Lookups is the replay endpoint's body, newest lookup first.
type Lookups struct {
	Lookups []LookupTrace `json:"lookups"`
}

// CategoryHour counts torrents first seen in one hour, by category.
type CategoryHour struct {
	T      int64            `json:"t"` // start of the hour, unix seconds
	Counts map[string]int64 `json:"counts"`
}

// Lifetime is how long torrents of one category stayed active (last seen
// minus first seen), as counts in the order of Insights.LifetimeBuckets.
type Lifetime struct {
	Category string  `json:"category"`
	Counts   []int64 `json:"counts"`
	Total    int64   `json:"total"`
}

// ExtBytes is one file type's share of a category.
type ExtBytes struct {
	Ext   string `json:"ext"`
	Bytes int64  `json:"bytes"`
	Count int64  `json:"count"`
}

// TreemapTile is one category: its total bytes and torrents, and its biggest
// file types. The adult category is a single tile with no detail.
type TreemapTile struct {
	Category string     `json:"category"`
	Bytes    int64      `json:"bytes"`
	Count    int64      `json:"count"`
	Exts     []ExtBytes `json:"exts,omitempty"`
}

// SwarmHealth summarizes scraped vs unscraped and seeder/leecher balance per category.
type SwarmHealth struct {
	Category   string `json:"category"`
	Unscraped  int64  `json:"unscraped"`
	Dead       int64  `json:"dead"`
	LeechHeavy int64  `json:"leechHeavy"`
	Balanced   int64  `json:"balanced"`
	Healthy    int64  `json:"healthy"`
}

// SwarmPoint is an anonymised point for log-log torrent size vs swarm size plots.
type SwarmPoint struct {
	Category string `json:"category"`
	Size     int64  `json:"size"`
	Seeders  int    `json:"seeders"`
	Leechers int    `json:"leechers"`
}

// SourceStat compares discovery sources across volume, sizes and swarms.
type SourceStat struct {
	Source      string   `json:"source"`
	Count       int64    `json:"count"`
	Bytes       int64    `json:"bytes"`
	AvgSize     float64  `json:"avgSize"`
	AvgSeeders  float64  `json:"avgSeeders"`
	AvgLeechers float64  `json:"avgLeechers"`
	Categories  []Bucket `json:"categories"`
}

// Insights bundles the torrent aggregates behind the Trends and Torrents tabs.
type Insights struct {
	At              int64          `json:"at"`
	Hours           []CategoryHour `json:"hours"`
	LifetimeBuckets []string       `json:"lifetimeBuckets"`
	Lifetimes       []Lifetime     `json:"lifetimes"`
	Treemap         []TreemapTile  `json:"treemap"`
	SwarmHealth     []SwarmHealth  `json:"swarmHealth,omitempty"`
	SwarmPoints     []SwarmPoint   `json:"swarmPoints,omitempty"`
	Sources         []SourceStat   `json:"sources,omitempty"`
}

// Complaint is a leaderboard row for a torrent that visitors flagged: counts
// and a category only: no title, infohash or size, so nothing here can be
// traced back to the torrent. A report is an allegation.
type Complaint struct {
	Category string   `json:"category"`
	Count    int64    `json:"count"`
	Reasons  []string `json:"reasons"`
}

// Leaderboards holds the three boards for one time window. Torrent rows are
// built with FromTorrent, so adult and denylisted titles stay masked.
type Leaderboards struct {
	Window     string      `json:"window"`
	Swarms     []Torrent   `json:"swarms"`     // biggest scraped swarms
	Large      []Torrent   `json:"large"`      // biggest newly seen torrents
	Complaints []Complaint `json:"complaints"` // most flagged, counts only
}

// BucketFill is one k-bucket of the routing table: how many nodes it holds.
type BucketFill struct {
	Prefix int `json:"prefix"` // shared-prefix length with our own ID
	Count  int `json:"count"`
}

// NodeStatus is the "how polite are we" page: configured caps next to what
// the node actually did recently. It carries no ID, address or port.
type NodeStatus struct {
	At      int64       `json:"at"`
	Version string      `json:"version"`
	UptimeS float64     `json:"uptimeSeconds"`
	Config  NodeConfig  `json:"config"`
	Table   TableStatus `json:"table"`
	Rates   NodeRates   `json:"rates"`
	Dropped NodeDrops   `json:"dropped"`
	Queues  NodeQueues  `json:"queues"`
}

// NodeConfig is the configured politeness: the caps the operator set.
type NodeConfig struct {
	PacketsPerSecond       int `json:"packetsPerSecond"`
	InboundPerSecond       int `json:"inboundPerSecond"`
	InboundPerSourcePerSec int `json:"inboundPerSourcePerSecond"`
	QueriesPerSourcePerMin int `json:"queriesPerSourcePerMinute"`
	FetchConcurrency       int `json:"fetchConcurrency"`
	CrawlWorkers           int `json:"crawlWorkers"`
}

// TableStatus is the routing table's fill, bucket by bucket.
type TableStatus struct {
	Size     int          `json:"size"`
	Capacity int          `json:"bucketCapacity"`
	Buckets  []BucketFill `json:"buckets"`
}

// NodeRates is recent traffic against the configured cap.
type NodeRates struct {
	PacketsOutPerSec float64 `json:"packetsOutPerSecond"`
	PacketsInPerSec  float64 `json:"packetsInPerSecond"`
	QueriesPerSec    float64 `json:"queriesPerSecond"`
	ResponseRate     float64 `json:"responseRate"`
}

// NodeDrops counts, over the last 10 minutes, what the node refused or lost.
type NodeDrops struct {
	WindowMinutes           int     `json:"windowMinutes"`
	InboundLimited          float64 `json:"inboundLimited"`
	InboundLimitedPerSource float64 `json:"inboundLimitedPerSource"`
	InboundLimitedAll       float64 `json:"inboundLimitedGlobal"`
	MalformedReplies        float64 `json:"malformedReplies"`
	DialsRefused            float64 `json:"metadataDialsRefused"`
}

// NodeQueues is the latest queue and table sizes.
type NodeQueues struct {
	Frontier   float64 `json:"frontier"`
	Fetch      float64 `json:"fetchQueue"`
	FetchWait  float64 `json:"fetchWaitP50Seconds"`
	Gated      float64 `json:"gated"`
	Sightings  float64 `json:"sightings"`
	Goroutines float64 `json:"goroutines"`
}

// CountryInfo describes one country from aggregate counts of alive nodes.
type CountryInfo struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Count       int64    `json:"count"`
	Hosting     int64    `json:"hosting"`
	Residential int64    `json:"residential"`
	BEP51Pct    float64  `json:"bep51Pct"`
	BEP42Pct    float64  `json:"bep42Pct"`
	ASNs        []Bucket `json:"asns"`
	Clients     []Bucket `json:"clients"`
	Cities      []Bucket `json:"cities"`
}

// Countries is the country explorer's data: the busiest countries (>=5 floor).
type Countries struct {
	At        int64         `json:"at"`
	Total     int64         `json:"total"`
	Countries []CountryInfo `json:"countries"`
}

// ClientEco describes one DHT implementation's ecosystem properties.
type ClientEco struct {
	Key        string   `json:"key"`
	Count      int64    `json:"count"`
	SharePct   float64  `json:"sharePct"`
	BEP51Pct   float64  `json:"bep51Pct"`
	BEP42Pct   float64  `json:"bep42Pct"`
	HostingPct float64  `json:"hostingPct"`
	Lifetimes  []int64  `json:"lifetimes"`
	Countries  []Bucket `json:"countries"`
}

// CountryCompliance summarizes BEP 42 / BEP 51 rates and RTT by country.
type CountryCompliance struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Count    int64   `json:"count"`
	BEP42Pct float64 `json:"bep42Pct"`
	BEP51Pct float64 `json:"bep51Pct"`
	AvgRTTMs float64 `json:"avgRttMs,omitempty"`
}

// PrefixLatency summarizes query RTT by shared XOR-prefix depth with our ID.
type PrefixLatency struct {
	Bits  int     `json:"bits"`
	Count int     `json:"count"`
	P50Ms float64 `json:"p50Ms"`
	P90Ms float64 `json:"p90Ms"`
}

// HostingLifetimes splits alive node lifetimes across hosting classes.
type HostingLifetimes struct {
	Hosting     []int64 `json:"hosting"`
	Residential []int64 `json:"residential"`
	Unknown     []int64 `json:"unknown"`
}

// Ecosystem bundles protocol, client-capability, churn and latency aggregates.
type Ecosystem struct {
	At               int64               `json:"at"`
	Total            int64               `json:"total"`
	BEP42Pct         float64             `json:"bep42Pct"`
	BEP51Pct         float64             `json:"bep51Pct"`
	Clients          []ClientEco         `json:"clients"`
	ExoticClients    []Bucket            `json:"exoticClients"`
	Compliance       []CountryCompliance `json:"compliance"`
	HostingLifetimes HostingLifetimes    `json:"hostingLifetimes"`
	PrefixLatency    []PrefixLatency     `json:"prefixLatency"`
}

// CountryCoord gives a weighted centroid coordinate for a country on maps.
type CountryCoord struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Count int64   `json:"count"`
}

// CountryFlow counts referrals from one country to another.
type CountryFlow struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int64  `json:"count"`
}

// HostingFlow counts referrals between hosting classes.
type HostingFlow struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int64  `json:"count"`
}

// Referrals summarizes cross-border and hosting-to-residential node referrals.
type Referrals struct {
	At      int64          `json:"at"`
	WindowS int            `json:"windowSeconds"`
	Total   int64          `json:"total"`
	Nodes   []CountryCoord `json:"nodes"`
	Flows   []CountryFlow  `json:"flows"`
	Hosting []HostingFlow  `json:"hosting"`
}

// DailyRollup is one UTC day's macro summary persisted beyond 48 hours.
type DailyRollup struct {
	Day             string   `json:"day"`
	NodesAlivePeak  int64    `json:"nodesAlivePeak"`
	NodesAliveAvg   int64    `json:"nodesAliveAvg"`
	NodesSeenAvg    int64    `json:"nodesSeenAvg"`
	TorrentsIndexed int64    `json:"torrentsIndexed"`
	BytesIndexed    int64    `json:"bytesIndexed"`
	QueriesPerSec   float64  `json:"queriesPerSecAvg"`
	ResponseRate    float64  `json:"responseRateAvg"`
	BEP51Pct        float64  `json:"bep51Pct"`
	BEP42Pct        float64  `json:"bep42Pct"`
	TopCountries    []Bucket `json:"topCountries"`
	TopClients      []Bucket `json:"topClients"`
	TopCategories   []Bucket `json:"topCategories"`
}

// Archive is the long-term daily archive response.
type Archive struct {
	Days    int           `json:"days"`
	Rollups []DailyRollup `json:"rollups"`
}
