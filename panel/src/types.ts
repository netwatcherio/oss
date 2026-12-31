// Basic JSON type used for labels/metadata
export type JSONValue =
    | string
    | number
    | boolean
    | null
    | JSONValue[]
    | { [key: string]: JSONValue };

/** Generic JSON blob equivalent to GORM datatypes.JSON */
export type JsonObject = Record<string, unknown>;

/** Probe type placeholder (tighten to string literals when you finalize the set) */
export type ProbeType = string;

/** ===== Agents ===== */

export interface AgentCreateInput {
    workspaceId: number;
    name: string;
    description: string;
    /** default 9 */
    pinLength: number;
    location: string;
    publicIPOverride: string;
    version: string;
    labels: JsonObject;
    metadata: JsonObject;
    /** optional bootstrap PIN TTL (milliseconds recommended) */
    pinTtlMs?: number;
}

export interface Agent {
    id: number;
    created_at: string;   // ISO 8601
    updated_at: string;   // ISO 8601

    // Ownership / scoping
    workspace_id: number;

    // Identity
    name: string;
    description: string;

    // Network
    location: string;
    public_ip_override: string;

    // Runtime / versioning
    version: string;

    // Health
    last_seen_at: string;  // ISO 8601

    // Tags / labels
    labels: JsonObject;
    metadata: JsonObject;

    // Authentication: PSKHash is omitted (json:"-")
    initialized: boolean;

    // TrafficSim server configuration
    trafficsim_enabled: boolean;
    trafficsim_host: string;
    trafficsim_port: number;

    // Global agent configuration
    is_global: boolean;
    bidirectional_default: boolean;
}

/** ===== Probes ===== */

export interface Probe {
    id: number;
    created_at: string;     // ISO 8601
    updated_at: string;     // ISO 8601

    workspace_id: number;
    agent_id: number;
    type: ProbeType;
    enabled: boolean;
    interval_sec: number;
    timeout_sec: number;
    count: number;
    duration_sec: number;
    server: boolean;
    bind_interface?: string;  // Interface name to bind to (empty = OS default)
    labels: JsonObject;
    metadata: JsonObject;

    targets: Target[];
}

export interface Target {
    id: number;
    created_at: string;   // ISO 8601
    updated_at: string;   // ISO 8601

    probe_id: number;

    /** ip/host[:port] (leave empty when agentId is set) */
    target: string;

    /** target agent (nullable in DB; may be null or omitted) */
    agent_id?: number | null;

    /** optional grouping/batching (nullable) */
    group_id?: number | null;
}

export interface ProbeCreateInput {
    workspace_id: number;
    agent_id: number;
    type: ProbeType;
    enabled?: boolean;
    interval_sec: number;
    timeout_sec: number;
    count: number
    duration_sec: number
    labels: JsonObject;
    metadata: JsonObject;
    server?: boolean
    bind_interface?: string;  // Interface name to bind to

    /** One of:
     *  - targets: literal endpoints
     *  - agentTargets: agent IDs (controller resolves runtime address)
     */
    targets?: string[];
    agent_targets?: number[];
}

export interface ProbeUpdateInput {
    id: number;
    enabled?: boolean;
    interval_sec?: number;
    timeout_sec?: number;
    count?: number;
    duration_sec?: number;
    bind_interface?: string;  // Update interface binding
    labels?: JsonObject;
    metadata?: JsonObject;

    /** Optional full replacement of targets in one shot */
    replaceTargets?: string[];
    replaceAgentTargets?: number[];
}

/**
 * ReverseProbeView — AGENT-type probe owned by another agent that targets
 * this agent. Surfaced read-only on the targeted agent's probe list; editing
 * and deletion happen on the owner side.
 */
export interface ReverseProbeView {
    probe: Probe;
    owner_agent_id: number;
    owner_agent_name: string;
    owner_workspace_id: number;
    /** Pre-computed `metadata.bidirectional` flag from the owner probe. */
    bidirectional: boolean;
}

/** ===== Users ===== */

export interface User {
    id: number;
    email: string;
    // passwordHash omitted (json:"-")
    name: string;
    role: string;            // "USER" by default on backend
    verified: boolean;
    labels: JsonObject;
    metadata: JsonObject;
    lastLoginAt?: string | null; // ISO 8601 or null
    createdAt: string;           // ISO 8601
    updatedAt: string;           // ISO 8601
}

/** ===== Workspaces & Members ===== */

export interface Workspace {
    id: number;
    name: string;
    ownerId: number;
    settings: JsonObject;
    createdAt: string;   // ISO 8601
    updatedAt: string;   // ISO 8601
    // DeletedAt omitted (json:"-")

    /** denormalized convenience */
    description: string;
}

/** Workspace with aggregate stats from list endpoint */
export interface WorkspaceWithStats extends Workspace {
    agent_count: number;
    online_agents: number;
    member_count: number;
    alert_count: number;
}

/** Standardized list response wrapper from controller */
export interface ListResponse<T> {
    data: T[];
    total?: number;
    limit?: number;
    offset?: number;
}

// VIEWER and USER are what the controller sends; READ_ONLY and READ_WRITE
// are the older names for the same two roles.
export type Role = 'VIEWER' | 'USER' | 'READ_ONLY' | 'READ_WRITE' | 'ADMIN' | 'OWNER';

export interface Member {
    id: number;
    workspace_id: number;
    /** 0 means invited by email only */
    user_id: number;
    email: string;
    role: Role;
    meta: JsonObject;

    created_at: string;   // ISO 8601
    updated_at: string;   // ISO 8601
    // DeletedAt omitted (json:"-")

    invited_at?: string | null;   // ISO 8601 or null
    accepted_at?: string | null;  // ISO 8601 or null
    revoked_at?: string | null;   // ISO 8601 or null
    /** Pending invites only: false when the invite email could not be queued. */
    invite_email_sent?: boolean;
}



export interface SelectOption {
    value: string;
    text: string;
    disabled?: boolean;
    agentAvailable?: boolean;
    icon?: string;
    recommended?: boolean;
}

export interface ProbeData {
    id: number;
    probe_id: number;
    probe_agent_id: number; // probe ID owner - used for reverse probes
    agent_id: number;
    triggered: boolean;
    triggered_reason: string;
    created_at: string;   // ISO 8601 timestamp (agent-provided)
    received_at: string;  // ISO 8601 timestamp (backend-provided)
    type: string;         // maps to probe.Type enum on backend
    payload: any;         // raw JSON payload, may vary by probe type
    target?: string;      // optional
    targetAgent?: number; // optional
}

// ProbeData (runtime telemetry payloads)

export interface ProbeTargetDTO {
    target: string;
    agent?: number | null;
    group?: number | null;
}

export interface ProbeConfig {
    target: ProbeTargetDTO[];
    duration: number;
    count: number;
    interval: number;
    server: boolean;
}

// Speedtest / MTR / Ping results (unchanged)

export interface SpeedTestResult {
    test_data: SpeedTestServer[];
    timestamp: Date;
}

export interface SpeedTestServer {
    url?: string;
    lat?: string;
    lon?: string;
    name?: string;
    country?: string;
    sponsor?: string;
    id?: string;
    host?: string;
    distance?: number;
    latency?: number;
    max_latency?: number;
    min_latency?: number;
    jitter?: number;
    dl_speed?: SpeedTestByteRate;
    ul_speed?: SpeedTestByteRate;
    test_duration?: SpeedTestTestDuration;
    packet_loss?: SpeedTestPLoss;
}

export type SpeedTestByteRate = number;

export interface SpeedTestTestDuration {
    ping?: number;
    download?: number;
    upload?: number;
    total?: number;
}

export interface SpeedTestPLoss {
    sent: number;
    dup: number;
    max: number;
}

export interface MtrResult {
    start_timestamp: Date;
    stop_timestamp: Date;
    report: {
        info: {
            target: {
                ip: string;
                hostname: string;
            };
        };
        hops: MtrHop[];
    };
}

export interface MtrHop {
    ttl: number;
    hosts: {
        ip: string;
        hostname: string;
    }[];
    extensions: string[];
    loss_pct: string;
    sent: number;
    last: string;
    recv: number;
    avg: string;
    best: string;
    worst: string;
    stddev: string;
}

export interface PingResult {
    start_timestamp: Date;
    stop_timestamp: Date;
    packets_recv: number;
    packets_sent: number;
    packets_recv_duplicates: number;
    packet_loss: number;
    addr: string;
    min_rtt: number;
    max_rtt: number;
    avg_rtt: number;
    std_dev_rtt: number;
}

export interface TrafficSimResult {
    averageRTT: number;
    medianRTT?: number;
    p95RTT?: number;
    p99RTT?: number;
    minRTT: number;
    maxRTT: number;
    lostPackets: number;
    totalPackets: number;
    outOfSequence: number;
    outOfOrderPercent?: number;
    duplicates: number;
    duplicatePercent?: number;
    jitterAvg?: number;
    jitterMedian?: number;
    jitterP95?: number;
    rfc3550Jitter?: number;

    // Network quality metrics
    networkEfficiency?: number;
    latencyQuality?: string;
    latencyQualityScore?: number;
    jitterQualityScore?: number;
    lossQualityScore?: number;
    networkHealthScore?: number;

    // Timing metrics
    cycleDurationMs?: number;
    packetsPerSecond?: number;

    // VoIP-specific metrics (when voip_mode enabled)
    mos?: number;
    rFactor?: number;
    mosQuality?: string;
    oneWayLatency?: number;
    delayImp?: number;
    lossImp?: number;
    codecImp?: number;
    playoutBufferMin?: number;
    playoutBufferMax?: number;
    maxConsecutiveLoss?: number;
    totalBursts?: number;
    dscpValue?: number;
    payloadSize?: number;
    intervalMs?: number;
    estimatedBandwidthKbps?: number;

    // Legacy alias for backward compatibility
    mosScore?: number;

    reportTime: string;  // ISO 8601 timestamp
}

// Network Map types for workspace topology visualization
export interface NetworkMapNode {
    id: string;
    type: 'agent' | 'hop' | 'destination';
    label: string;
    agent_id?: number;
    ip?: string;
    hostname?: string;
    hop_number?: number;
    avg_latency: number;
    packet_loss: number;
    path_count: number;
    is_online?: boolean;
    // Visualization fields
    layer?: number;
    status?: 'healthy' | 'degraded' | 'critical' | 'unknown';
    // Shared hop tracking
    shared_agents?: number[];
    path_ids?: string[];
}

export interface NetworkMapEdge {
    id: string;
    source: string;
    target: string;
    avg_latency: number;
    packet_loss: number;
    path_count: number;
    path_ids?: string[]; // All paths that use this edge
}

// EndpointInfo contains IP with associated agent context for network map
// Used for displaying which agent owns/runs a probe targeting this endpoint
export interface EndpointInfo {
    ip: string;                         // The IP used (PublicIPOverride if set, else resolved)
    resolved_ip?: string;               // Original resolved IP (if different from ip)
    agent_id?: number;                  // Probe owner (ProbeAgentID)
    agent_name?: string;                // Probe owner name
    target_agent_id?: number;           // Target agent (if agent-to-agent)
    target_agent_name?: string;         // Target agent name
}

export interface ProbeEndpointDetail {
    agent_id: number;
    agent_name: string;
    target_agent_id?: number;
    target_agent_name?: string;
    ip?: string;
    target: string;
    resolved_ip?: string;
    probe_types: string[];
    has_mtr: boolean;
    has_ping: boolean;
    has_trafficsim: boolean;
    avg_latency: number;
    packet_loss: number;
    is_bidirectional: boolean;
    hop_count: number;
    probe_id?: number;
}

export interface DestinationSummary {
    target: string;
    hostname?: string;
    hop_count: number;
    avg_latency: number;
    packet_loss: number;
    status: 'healthy' | 'degraded' | 'critical';
    agent_count: number;
    probe_types: string[];
    endpoints?: EndpointInfo[];  // Endpoints with agent context
    // Deprecated: endpoint_ips is kept for backwards compatibility
    endpoint_ips?: string[];      // Legacy raw IPs
    last_updated?: string;
    has_bidirectional?: boolean;
    expanded_endpoints?: ProbeEndpointDetail[];
}

export interface NetworkMapData {
    nodes: NetworkMapNode[];
    edges: NetworkMapEdge[];
    destinations: DestinationSummary[];
    generated_at: string;
    workspace_id: number;
}

// Connectivity Matrix types for grid-based probe status visualization
export interface ProbeStatusSummary {
    type: 'MTR' | 'PING' | 'TRAFFICSIM';
    status: 'healthy' | 'degraded' | 'critical' | 'blocked' | 'unknown';
    avg_latency: number;
    packet_loss: number;
    jitter?: number;
    last_updated: string;
    /** Set when the status needs explaining, e.g. a traceroute the target ignores */
    note?: string;
}

export interface ConnectivityMatrixEntry {
    source_agent_id: number;
    source_agent_name: string;
    target_id: string;
    target_name: string;
    target_type: 'agent' | 'destination';
    probe_status: ProbeStatusSummary[];
    /**
     * The path's status, from the same score the health summary and the mesh
     * give it. One test reading worse than the path does not decide it.
     */
    worst_status?: 'healthy' | 'degraded' | 'critical' | 'blocked' | 'unknown';
    /** Latency and loss of the test the score is built on */
    best_latency?: number;
    worst_loss?: number;
    /** The path's health, 0 to 100, with its grade and the reason for it */
    score?: number;
    grade?: string;
    summary?: string;
    /** The test the score is built on: TRAFFICSIM, PING or MTR */
    base_source?: string;
    /** Status per time bucket over the lookback window, oldest first (PING + TrafficSim) */
    history?: MatrixHistoryBucket[];
}

/** One time slice of a matrix cell's history; `s` is empty when no samples landed in it */
export interface MatrixHistoryBucket {
    s: '' | 'healthy' | 'degraded' | 'critical' | 'blocked' | 'unknown';
    l: number; // latency ms
    p: number; // packet loss %
}

export interface AgentSummary {
    id: number;
    name: string;
    is_online: boolean;
    /** From the agent's latest NETINFO (GeoIP of its public IP); absent when unknown */
    geo?: AgentGeo;
}

export interface AgentGeo {
    lat: number;
    lon: number;
    city?: string;
    country?: string;
    asn?: number;
    asn_org?: string;
}

export interface TargetLabel {
    id: string;
    name: string;
    type: 'agent' | 'destination';
}

export interface ConnectivityMatrix {
    source_agents: AgentSummary[];
    target_labels: TargetLabel[];
    entries: ConnectivityMatrixEntry[];
    generated_at: string;
    workspace_id: number;
    history_start?: string;
    history_bucket_sec?: number;
}

export interface ProbeDataRequest {
    limit: number;
    startTimestamp: Date;
    endTimestamp: Date;
    recent: boolean;
}

// P1.1: Network Interface Info
export interface InterfaceInfo {
    name: string;
    index: number;
    type: string;  // ethernet, wifi, loopback, vpn, tunnel, etc.
    mac?: string;
    mtu: number;
    flags?: string[];
    ipv4?: string[];  // CIDRs like "10.0.0.2/24"
    ipv6?: string[];
    gateway?: string;
    is_default: boolean;
}

// P1.1: Routing Table Entry
export interface RouteEntry {
    destination: string;  // CIDR like "0.0.0.0/0"
    gateway: string;
    interface: string;
    metric: number;
    flags?: string;
}

// P1.1: Geographic and network info
export interface GeoInfo {
    city?: string;
    region?: string;
    country?: string;
    country_code?: string;
    latitude?: number;
    longitude?: number;
    asn?: number;
    asn_org?: string;
    isp?: string;
    reverse_dns?: string;
}

export interface NetInfoPayload {
    // Core network info (always present)
    local_address: string;
    default_gateway: string;
    public_address: string;

    // P1.1: Rich interface and route data
    interfaces?: InterfaceInfo[];
    routes?: RouteEntry[];

    // P1.1: Rich geographic info
    geo?: GeoInfo;

    // Legacy fields (for backward compatibility)
    internet_provider?: string;
    lat?: string;
    long?: string;

    // Metadata
    source?: string;  // "controller" or "speedtest"
    timestamp: string; // ISO 8601 timestamp
}

// OUI lookup result from backend API
export interface OUIEntry {
    mac: string;
    oui: string;
    vendor: string;
    found: boolean;
}

export interface SysInfoPayload {
    hostInfo: HostInfo;
    memoryInfo: HostMemoryInfo;
    CPUTimes: CPUTimes;
    timestamp: Date;
}

export interface CPUTimes {
    user: number;
    system: number;
    idle?: number;
    iowait?: number;
    irq?: number;
    nice?: number;
    softIRQ?: number;
    steal?: number;
}

export interface HostInfo {
    architecture: string;
    boot_time: Date;
    containerized?: boolean | null;
    name: string;
    ip?: string[];
    kernel_version: string;
    mac: string[];
    os: OSInfo;
    timezone: string;
    timezone_offset_sec: number;
    uniqueID?: string;
}

export interface OSInfo {
    type: string;
    family: string;
    platform: string;
    name: string;
    version: string;
    major: number;
    minor: number;
    patch: number;
    build?: string;
    codename?: string;
}

export interface HostMemoryInfo {
    total_bytes: number;
    used_bytes: number;
    available_bytes: number;
    free_Bytes: number;
    virtual_total_bytes: number;
    virtual_used_bytes: number;
    virtual_free_bytes: number;
    raw?: Record<string, number>;
}

/**
 * MOS (Mean Opinion Score) result interface.
 * @see utils/mos.ts for the actual calculation implementation
 * @deprecated Use MosResult from utils/mos.ts instead
 */
export interface MeanOpinionScore {
    mosValue: number;
    jitter: number;
    latency: number;
    packetLoss: number;
}

export interface Preferences {
    dark: boolean;
    token?: string;
}

// ==================== GeoIP & WHOIS Types ====================

export interface GeoIPCity {
    name?: string;
    subdivision?: string;
}

export interface GeoIPCountry {
    code?: string;
    name?: string;
}

export interface GeoIPASN {
    number?: number;
    organization?: string;
}

export interface GeoIPCoordinates {
    latitude: number;
    longitude: number;
    accuracy_radius?: number;
}

export interface GeoIPResult {
    ip: string;
    city?: GeoIPCity;
    country?: GeoIPCountry;
    asn?: GeoIPASN;
    coordinates?: GeoIPCoordinates;
    cached?: boolean;
    cache_time?: string;
}

export interface WhoisParsed {
    netname?: string;
    netrange?: string;
    organization?: string;
    country?: string;
    registrar?: string;
    created?: string;
    updated?: string;
    abuse_email?: string;
    [key: string]: string | undefined;
}

export interface WhoisResult {
    query: string;
    raw_output: string;
    parsed: WhoisParsed;
    lookup_time_ms: number;
    error?: string;
    cached?: boolean;
    cache_time?: string;
}

export interface IPLookupResult {
    ip: string;
    hostname?: string; // Original hostname if resolved
    geoip?: GeoIPResult;
    whois?: WhoisResult;
    cached: boolean;
    cache_time?: string;
    errors?: {
        geoip?: string;
        whois?: string;
    };
}

// ==================== DNS Monitoring Types ====================

export interface DNSAnswer {
    name: string;
    type: string;
    value: string;
    ttl: number;
}

export interface DNSResult {
    dns_server: string;
    record_type: string;
    query_time_ms: number;
    response_code: string;
    answers: DNSAnswer[];
    raw_response: string;
    error?: string;
    protocol: string;
    target: string;
}

export interface DNSGroupEntry {
    created_at: string;
    probe_id: number;
    payload: DNSResult;
    target: string;
}

export interface DNSGroup {
    target: string;
    count: number;
    entries: DNSGroupEntry[];
}

export interface DNSDashboardData {
    agent_id: number;
    total: number;
    groups: DNSGroup[];
    lookback: number;
}

export interface WebCertInfo {
    subject: string;
    issuer: string;
    not_before: string;
    not_after: string;
    days_until_expiry: number;
    sans?: string[];
}

export interface WebResult {
    url?: string;
    status_code?: number;
    status_text?: string;
    protocol?: string;
    tls_version?: string;
    tls_cipher_suite?: string;
    dns_lookup_ms?: number;
    tcp_connect_ms?: number;
    tls_handshake_ms?: number;
    first_byte_ms?: number;
    total_ms?: number;
    body_size?: number;
    content_type?: string;
    remote_addr?: string;
    certificate_info?: WebCertInfo;
    certificate?: WebCertInfo & {
        issuer_org?: string;
        cert_type?: string;
        fingerprint?: string;
        signature_algorithm?: string;
        public_key_algorithm?: string;
        serial_number?: string;
    };
    days_until_expiry?: number;
    content_match?: boolean;
    is_expired?: boolean;
    is_expiring_soon?: boolean;
    error?: string;
    probe_type?: 'HTTP' | 'TLS';
}

export interface WebGroupEntry {
    created_at: string;
    probe_id: number;
    payload: WebResult;
    target: string;
}

export interface WebGroup {
    target: string;
    count: number;
    entries: WebGroupEntry[];
}

export interface WebDashboardData {
    agent_id: number;
    total: number;
    groups: WebGroup[];
    lookback: number;
}