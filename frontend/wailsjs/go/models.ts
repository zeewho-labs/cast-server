export namespace media {
	
	export class NALCount {
	    type: number;
	    name: string;
	    count: number;
	
	    static createFrom(source: any = {}) {
	        return new NALCount(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.name = source["name"];
	        this.count = source["count"];
	    }
	}
	export class PreviewTools {
	    ffplay: string;
	    ffmpeg: string;
	    fileOpener: string;
	    searched: string[];
	
	    static createFrom(source: any = {}) {
	        return new PreviewTools(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ffplay = source["ffplay"];
	        this.ffmpeg = source["ffmpeg"];
	        this.fileOpener = source["fileOpener"];
	        this.searched = source["searched"];
	    }
	}
	export class Stats {
	    frames: number;
	    bytes: number;
	    idrCount: number;
	    spsCount: number;
	    ppsCount: number;
	    nonAnnexB: number;
	    emptyResponses: number;
	    timeouts: number;
	    pulls: number;
	    fps: number;
	    bitrateKbps: number;
	    avgBitrateKbps: number;
	    firstFrameMs: number;
	    lastFrameBytes: number;
	    maxFrameBytes: number;
	    elapsedMs: number;
	    sawSps: boolean;
	    sawPps: boolean;
	    sawIdr: boolean;
	    nalTypes: NALCount[];
	    streamPath: string;
	    streamBytes: number;
	
	    static createFrom(source: any = {}) {
	        return new Stats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.frames = source["frames"];
	        this.bytes = source["bytes"];
	        this.idrCount = source["idrCount"];
	        this.spsCount = source["spsCount"];
	        this.ppsCount = source["ppsCount"];
	        this.nonAnnexB = source["nonAnnexB"];
	        this.emptyResponses = source["emptyResponses"];
	        this.timeouts = source["timeouts"];
	        this.pulls = source["pulls"];
	        this.fps = source["fps"];
	        this.bitrateKbps = source["bitrateKbps"];
	        this.avgBitrateKbps = source["avgBitrateKbps"];
	        this.firstFrameMs = source["firstFrameMs"];
	        this.lastFrameBytes = source["lastFrameBytes"];
	        this.maxFrameBytes = source["maxFrameBytes"];
	        this.elapsedMs = source["elapsedMs"];
	        this.sawSps = source["sawSps"];
	        this.sawPps = source["sawPps"];
	        this.sawIdr = source["sawIdr"];
	        this.nalTypes = this.convertValues(source["nalTypes"], NALCount);
	        this.streamPath = source["streamPath"];
	        this.streamBytes = source["streamBytes"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace obs {
	
	export class Record {
	    seq: number;
	    at: number;
	    level: string;
	    role: string;
	    tag: string;
	    dir: string;
	    msg: string;
	    hex: string;
	
	    static createFrom(source: any = {}) {
	        return new Record(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.seq = source["seq"];
	        this.at = source["at"];
	        this.level = source["level"];
	        this.role = source["role"];
	        this.tag = source["tag"];
	        this.dir = source["dir"];
	        this.msg = source["msg"];
	        this.hex = source["hex"];
	    }
	}
	export class Step {
	    key: string;
	    label: string;
	    status: string;
	    startedAt: number;
	    durationMs: number;
	    detail: string;
	
	    static createFrom(source: any = {}) {
	        return new Step(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.label = source["label"];
	        this.status = source["status"];
	        this.startedAt = source["startedAt"];
	        this.durationMs = source["durationMs"];
	        this.detail = source["detail"];
	    }
	}

}

export namespace session {
	
	export class Config {
	    mode: string;
	    portVariant: string;
	    phoneHost: string;
	    phoneAddrPolicy: string;
	    probeBindHost: string;
	    dialBindHost: string;
	    probePort: number;
	    pxcPort: number;
	    ctrlPort: number;
	    dataPort: number;
	    width: number;
	    height: number;
	    fps: number;
	    bitRate: number;
	    encoder: number;
	    orientation: number;
	    touchMode: number;
	    supportExtend: boolean;
	    sendConfigExtend: boolean;
	    sendGetVersion: boolean;
	    xorKey: number;
	    trailerPolicy: string;
	    requestToken: number;
	    replyToken: number;
	    strictTrailer: boolean;
	    sendConnectType: boolean;
	    sendExtraBandwidth: boolean;
	    huid: string;
	    huName: string;
	    uuid: string;
	    package: string;
	    channel: string;
	    flavor: number;
	    carBrand: string;
	    carModel: string;
	    supportFunction: number;
	    supportConnect: number;
	    transportType: number;
	    verifyHuid: boolean;
	    configCarriesHuid: boolean;
	    advertiseMdns: boolean;
	    serviceInstance: string;
	    mdnsHostname: string;
	    autoProbeGateway: boolean;
	    gatewayProbeTimeoutMs: number;
	    gatewayProbeConcurrency: number;
	    gatewayWatchIntervalMs: number;
	    gatewayIncludeKnown: boolean;
	    phoneProbeGateway: boolean;
	    connectTimeoutMs: number;
	    dialAttempts: number;
	    dialRetryDelayMs: number;
	    authResultTimeoutMs: number;
	    ctrlTimeoutMs: number;
	    pxcTimeoutMs: number;
	    heartbeatMs: number;
	    ctrlHeartbeatMs: number;
	    pullIntervalMs: number;
	    pullTimeoutMs: number;
	    autoReconnect: boolean;
	    reconnectDelayMs: number;
	    recordStream: boolean;
	    outputDir: string;
	    maxStreamMb: number;
	    phoneAutoProbe: boolean;
	    phoneProbeHost: string;
	    phoneType: string;
	    phonePackage: string;
	    phoneSourcePath: string;
	    phoneAdvanceFrames: boolean;
	    phoneListenHost: string;
	    phoneTokenInReply: number;
	    phoneEmitHuidProof: boolean;
	    phoneCaptureWidth: number;
	    phoneCaptureHeight: number;
	    phoneStarveFirstPull: boolean;
	    logLevel: string;
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.portVariant = source["portVariant"];
	        this.phoneHost = source["phoneHost"];
	        this.phoneAddrPolicy = source["phoneAddrPolicy"];
	        this.probeBindHost = source["probeBindHost"];
	        this.dialBindHost = source["dialBindHost"];
	        this.probePort = source["probePort"];
	        this.pxcPort = source["pxcPort"];
	        this.ctrlPort = source["ctrlPort"];
	        this.dataPort = source["dataPort"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.fps = source["fps"];
	        this.bitRate = source["bitRate"];
	        this.encoder = source["encoder"];
	        this.orientation = source["orientation"];
	        this.touchMode = source["touchMode"];
	        this.supportExtend = source["supportExtend"];
	        this.sendConfigExtend = source["sendConfigExtend"];
	        this.sendGetVersion = source["sendGetVersion"];
	        this.xorKey = source["xorKey"];
	        this.trailerPolicy = source["trailerPolicy"];
	        this.requestToken = source["requestToken"];
	        this.replyToken = source["replyToken"];
	        this.strictTrailer = source["strictTrailer"];
	        this.sendConnectType = source["sendConnectType"];
	        this.sendExtraBandwidth = source["sendExtraBandwidth"];
	        this.huid = source["huid"];
	        this.huName = source["huName"];
	        this.uuid = source["uuid"];
	        this.package = source["package"];
	        this.channel = source["channel"];
	        this.flavor = source["flavor"];
	        this.carBrand = source["carBrand"];
	        this.carModel = source["carModel"];
	        this.supportFunction = source["supportFunction"];
	        this.supportConnect = source["supportConnect"];
	        this.transportType = source["transportType"];
	        this.verifyHuid = source["verifyHuid"];
	        this.configCarriesHuid = source["configCarriesHuid"];
	        this.advertiseMdns = source["advertiseMdns"];
	        this.serviceInstance = source["serviceInstance"];
	        this.mdnsHostname = source["mdnsHostname"];
	        this.autoProbeGateway = source["autoProbeGateway"];
	        this.gatewayProbeTimeoutMs = source["gatewayProbeTimeoutMs"];
	        this.gatewayProbeConcurrency = source["gatewayProbeConcurrency"];
	        this.gatewayWatchIntervalMs = source["gatewayWatchIntervalMs"];
	        this.gatewayIncludeKnown = source["gatewayIncludeKnown"];
	        this.phoneProbeGateway = source["phoneProbeGateway"];
	        this.connectTimeoutMs = source["connectTimeoutMs"];
	        this.dialAttempts = source["dialAttempts"];
	        this.dialRetryDelayMs = source["dialRetryDelayMs"];
	        this.authResultTimeoutMs = source["authResultTimeoutMs"];
	        this.ctrlTimeoutMs = source["ctrlTimeoutMs"];
	        this.pxcTimeoutMs = source["pxcTimeoutMs"];
	        this.heartbeatMs = source["heartbeatMs"];
	        this.ctrlHeartbeatMs = source["ctrlHeartbeatMs"];
	        this.pullIntervalMs = source["pullIntervalMs"];
	        this.pullTimeoutMs = source["pullTimeoutMs"];
	        this.autoReconnect = source["autoReconnect"];
	        this.reconnectDelayMs = source["reconnectDelayMs"];
	        this.recordStream = source["recordStream"];
	        this.outputDir = source["outputDir"];
	        this.maxStreamMb = source["maxStreamMb"];
	        this.phoneAutoProbe = source["phoneAutoProbe"];
	        this.phoneProbeHost = source["phoneProbeHost"];
	        this.phoneType = source["phoneType"];
	        this.phonePackage = source["phonePackage"];
	        this.phoneSourcePath = source["phoneSourcePath"];
	        this.phoneAdvanceFrames = source["phoneAdvanceFrames"];
	        this.phoneListenHost = source["phoneListenHost"];
	        this.phoneTokenInReply = source["phoneTokenInReply"];
	        this.phoneEmitHuidProof = source["phoneEmitHuidProof"];
	        this.phoneCaptureWidth = source["phoneCaptureWidth"];
	        this.phoneCaptureHeight = source["phoneCaptureHeight"];
	        this.phoneStarveFirstPull = source["phoneStarveFirstPull"];
	        this.logLevel = source["logLevel"];
	    }
	}
	export class ProbeResult {
	    ip: string;
	    source: string;
	    iface: string;
	    hit: boolean;
	    port: number;
	    portsTried: number;
	    rttMs: number;
	    status: string;
	    reserved: number;
	    ackPayload: string;
	    error: string;
	    at: number;
	    self: boolean;
	    selfIface: string;
	
	    static createFrom(source: any = {}) {
	        return new ProbeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ip = source["ip"];
	        this.source = source["source"];
	        this.iface = source["iface"];
	        this.hit = source["hit"];
	        this.port = source["port"];
	        this.portsTried = source["portsTried"];
	        this.rttMs = source["rttMs"];
	        this.status = source["status"];
	        this.reserved = source["reserved"];
	        this.ackPayload = source["ackPayload"];
	        this.error = source["error"];
	        this.at = source["at"];
	        this.self = source["self"];
	        this.selfIface = source["selfIface"];
	    }
	}
	export class GatewayScan {
	    running: boolean;
	    at: number;
	    durationMs: number;
	    portFrom: number;
	    portTo: number;
	    timeoutMs: number;
	    ssid: string;
	    ssidState: string;
	    results: ProbeResult[];
	    hits: number;
	    selfHits: number;
	    error: string;
	    hint: string;
	    trigger: string;
	
	    static createFrom(source: any = {}) {
	        return new GatewayScan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.at = source["at"];
	        this.durationMs = source["durationMs"];
	        this.portFrom = source["portFrom"];
	        this.portTo = source["portTo"];
	        this.timeoutMs = source["timeoutMs"];
	        this.ssid = source["ssid"];
	        this.ssidState = source["ssidState"];
	        this.results = this.convertValues(source["results"], ProbeResult);
	        this.hits = source["hits"];
	        this.selfHits = source["selfHits"];
	        this.error = source["error"];
	        this.hint = source["hint"];
	        this.trigger = source["trigger"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LearnedPhone {
	    ip: string;
	    phoneType: string;
	    packageName: string;
	    transport: number;
	    probePort: number;
	    firstAt: number;
	    lastAt: number;
	    count: number;
	
	    static createFrom(source: any = {}) {
	        return new LearnedPhone(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ip = source["ip"];
	        this.phoneType = source["phoneType"];
	        this.packageName = source["packageName"];
	        this.transport = source["transport"];
	        this.probePort = source["probePort"];
	        this.firstAt = source["firstAt"];
	        this.lastAt = source["lastAt"];
	        this.count = source["count"];
	    }
	}
	export class ListenInfo {
	    label: string;
	    addr: string;
	
	    static createFrom(source: any = {}) {
	        return new ListenInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.addr = source["addr"];
	    }
	}
	export class MDNSRecord {
	    instance: string;
	    host: string;
	    port: number;
	    addrs: string[];
	    txt: string[];
	    seenAt: number;
	
	    static createFrom(source: any = {}) {
	        return new MDNSRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.instance = source["instance"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.addrs = source["addrs"];
	        this.txt = source["txt"];
	        this.seenAt = source["seenAt"];
	    }
	}
	export class NetInterface {
	    name: string;
	    up: boolean;
	    addrs: string[];
	
	    static createFrom(source: any = {}) {
	        return new NetInterface(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.up = source["up"];
	        this.addrs = source["addrs"];
	    }
	}
	export class PeerInfo {
	    label: string;
	    local: string;
	    remote: string;
	
	    static createFrom(source: any = {}) {
	        return new PeerInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.local = source["local"];
	        this.remote = source["remote"];
	    }
	}
	export class PhoneAddrState {
	    effective: string;
	    source: string;
	    policy: string;
	    manual: string;
	    learned: LearnedPhone[];
	    note: string;
	
	    static createFrom(source: any = {}) {
	        return new PhoneAddrState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.effective = source["effective"];
	        this.source = source["source"];
	        this.policy = source["policy"];
	        this.manual = source["manual"];
	        this.learned = this.convertValues(source["learned"], LearnedPhone);
	        this.note = source["note"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PortsInfo {
	    variant: string;
	    probe: number;
	    probeActual: number;
	    probeShifted: boolean;
	    pxc: number;
	    ctrl: number;
	    data: number;
	    ctrlName: string;
	    dataName: string;
	
	    static createFrom(source: any = {}) {
	        return new PortsInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.variant = source["variant"];
	        this.probe = source["probe"];
	        this.probeActual = source["probeActual"];
	        this.probeShifted = source["probeShifted"];
	        this.pxc = source["pxc"];
	        this.ctrl = source["ctrl"];
	        this.data = source["data"];
	        this.ctrlName = source["ctrlName"];
	        this.dataName = source["dataName"];
	    }
	}
	export class ProbeCandidate {
	    ip: string;
	    source: string;
	    iface: string;
	
	    static createFrom(source: any = {}) {
	        return new ProbeCandidate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ip = source["ip"];
	        this.source = source["source"];
	        this.iface = source["iface"];
	    }
	}
	
	export class RoleState {
	    role: string;
	    running: boolean;
	    phase: string;
	    detail: string;
	    steps: obs.Step[];
	    listening: ListenInfo[];
	    peers: PeerInfo[];
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new RoleState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.role = source["role"];
	        this.running = source["running"];
	        this.phase = source["phase"];
	        this.detail = source["detail"];
	        this.steps = this.convertValues(source["steps"], obs.Step);
	        this.listening = this.convertValues(source["listening"], ListenInfo);
	        this.peers = this.convertValues(source["peers"], PeerInfo);
	        this.error = source["error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Snapshot {
	    running: boolean;
	    mode: string;
	    startedAt: number;
	    hu?: RoleState;
	    phone?: RoleState;
	    stats: media.Stats;
	    ports: PortsInfo;
	    lastError: string;
	    discovery: MDNSRecord[];
	    gateway: GatewayScan;
	    phoneAddr: PhoneAddrState;
	
	    static createFrom(source: any = {}) {
	        return new Snapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.mode = source["mode"];
	        this.startedAt = source["startedAt"];
	        this.hu = this.convertValues(source["hu"], RoleState);
	        this.phone = this.convertValues(source["phone"], RoleState);
	        this.stats = this.convertValues(source["stats"], media.Stats);
	        this.ports = this.convertValues(source["ports"], PortsInfo);
	        this.lastError = source["lastError"];
	        this.discovery = this.convertValues(source["discovery"], MDNSRecord);
	        this.gateway = this.convertValues(source["gateway"], GatewayScan);
	        this.phoneAddr = this.convertValues(source["phoneAddr"], PhoneAddrState);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

