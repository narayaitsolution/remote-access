export namespace main {
	
	export class AIProviderInfo {
	    id: string;
	    name: string;
	    installed: boolean;
	    path: string;
	    models: string[];
	    defaultModel: string;
	    kind: string;
	
	    static createFrom(source: any = {}) {
	        return new AIProviderInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.installed = source["installed"];
	        this.path = source["path"];
	        this.models = source["models"];
	        this.defaultModel = source["defaultModel"];
	        this.kind = source["kind"];
	    }
	}
	export class AIProviderInput {
	    id: string;
	    name: string;
	    baseUrl: string;
	    apiKey: string;
	    keepKey: boolean;
	    models: string;
	
	    static createFrom(source: any = {}) {
	        return new AIProviderInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.baseUrl = source["baseUrl"];
	        this.apiKey = source["apiKey"];
	        this.keepKey = source["keepKey"];
	        this.models = source["models"];
	    }
	}
	export class AIProviderView {
	    id: string;
	    name: string;
	    baseUrl: string;
	    hasKey: boolean;
	    models: string[];
	
	    static createFrom(source: any = {}) {
	        return new AIProviderView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.baseUrl = source["baseUrl"];
	        this.hasKey = source["hasKey"];
	        this.models = source["models"];
	    }
	}
	export class AppLocation {
	    exePath: string;
	    exeDir: string;
	    configPath: string;
	
	    static createFrom(source: any = {}) {
	        return new AppLocation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.exePath = source["exePath"];
	        this.exeDir = source["exeDir"];
	        this.configPath = source["configPath"];
	    }
	}
	export class ProfileView {
	    id: string;
	    type: string;
	    name: string;
	    host: string;
	    port: number;
	    user: string;
	    hasPassword: boolean;
	    authType: string;
	    keyPath: string;
	    tmuxSession: string;
	    mac: string;
	
	    static createFrom(source: any = {}) {
	        return new ProfileView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.hasPassword = source["hasPassword"];
	        this.authType = source["authType"];
	        this.keyPath = source["keyPath"];
	        this.tmuxSession = source["tmuxSession"];
	        this.mac = source["mac"];
	    }
	}
	export class Settings {
	    editorMinimap: boolean;
	    editorWhitespace: boolean;
	    recentFiles: string[];
	    fontFamily: string;
	    fontSize: number;
	    scrollback: number;
	    copyOnSelect: boolean;
	    sidebarVisible: boolean;
	    sidebarWidth: number;
	    sidebarFollow: boolean;
	    keepaliveSeconds: number;
	    tmuxMouse: boolean;
	    downloadDir: string;
	    aiVisible: boolean;
	    aiWidth: number;
	    aiProvider: string;
	    aiModels: Record<string, string>;
	    language: string;
	    skipUpdate: string;
	    setupDone: boolean;
	    editorWordWrap: boolean;
	    editorTabSize: number;
	    aiAgentMode: boolean;
	    companion: boolean;
	    companionProvider: string;
	    companionModel: string;
	    keys: Record<string, string>;
	    keysVersion: number;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.editorMinimap = source["editorMinimap"];
	        this.editorWhitespace = source["editorWhitespace"];
	        this.recentFiles = source["recentFiles"];
	        this.fontFamily = source["fontFamily"];
	        this.fontSize = source["fontSize"];
	        this.scrollback = source["scrollback"];
	        this.copyOnSelect = source["copyOnSelect"];
	        this.sidebarVisible = source["sidebarVisible"];
	        this.sidebarWidth = source["sidebarWidth"];
	        this.sidebarFollow = source["sidebarFollow"];
	        this.keepaliveSeconds = source["keepaliveSeconds"];
	        this.tmuxMouse = source["tmuxMouse"];
	        this.downloadDir = source["downloadDir"];
	        this.aiVisible = source["aiVisible"];
	        this.aiWidth = source["aiWidth"];
	        this.aiProvider = source["aiProvider"];
	        this.aiModels = source["aiModels"];
	        this.language = source["language"];
	        this.skipUpdate = source["skipUpdate"];
	        this.setupDone = source["setupDone"];
	        this.editorWordWrap = source["editorWordWrap"];
	        this.editorTabSize = source["editorTabSize"];
	        this.aiAgentMode = source["aiAgentMode"];
	        this.companion = source["companion"];
	        this.companionProvider = source["companionProvider"];
	        this.companionModel = source["companionModel"];
	        this.keys = source["keys"];
	        this.keysVersion = source["keysVersion"];
	    }
	}
	export class AppState {
	    settings: Settings;
	    profiles: ProfileView[];
	    configPath: string;
	    configError: string;
	    lang: string;
	    os: string;
	
	    static createFrom(source: any = {}) {
	        return new AppState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], Settings);
	        this.profiles = this.convertValues(source["profiles"], ProfileView);
	        this.configPath = source["configPath"];
	        this.configError = source["configError"];
	        this.lang = source["lang"];
	        this.os = source["os"];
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
	export class CompletionRequest {
	    id: string;
	    provider: string;
	    model: string;
	    path: string;
	    language: string;
	    prefix: string;
	    suffix: string;
	
	    static createFrom(source: any = {}) {
	        return new CompletionRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.provider = source["provider"];
	        this.model = source["model"];
	        this.path = source["path"];
	        this.language = source["language"];
	        this.prefix = source["prefix"];
	        this.suffix = source["suffix"];
	    }
	}
	export class DepStatus {
	    id: string;
	    name: string;
	    purpose: string;
	    status: string;
	    detail: string;
	    installable: boolean;
	    needsLogin: boolean;
	    manual: string;
	
	    static createFrom(source: any = {}) {
	        return new DepStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.purpose = source["purpose"];
	        this.status = source["status"];
	        this.detail = source["detail"];
	        this.installable = source["installable"];
	        this.needsLogin = source["needsLogin"];
	        this.manual = source["manual"];
	    }
	}
	export class DesktopHost {
	    enabled: boolean;
	    running: boolean;
	    error: string;
	    name: string;
	    port: number;
	    hasPassword: boolean;
	    addrs: string[];
	    fingerprint: string;
	    clients: rdesk.Client[];
	    os: string;
	    loginSupported: boolean;
	    loginScreen: boolean;
	    serviceOld: string;
	    publicNetwork: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DesktopHost(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.running = source["running"];
	        this.error = source["error"];
	        this.name = source["name"];
	        this.port = source["port"];
	        this.hasPassword = source["hasPassword"];
	        this.addrs = source["addrs"];
	        this.fingerprint = source["fingerprint"];
	        this.clients = this.convertValues(source["clients"], rdesk.Client);
	        this.os = source["os"];
	        this.loginSupported = source["loginSupported"];
	        this.loginScreen = source["loginScreen"];
	        this.serviceOld = source["serviceOld"];
	        this.publicNetwork = source["publicNetwork"];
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
	export class FileEntry {
	    name: string;
	    size: number;
	    mode: string;
	    modTime: number;
	    isDir: boolean;
	    isLink: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FileEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.size = source["size"];
	        this.mode = source["mode"];
	        this.modTime = source["modTime"];
	        this.isDir = source["isDir"];
	        this.isLink = source["isLink"];
	    }
	}
	export class DirListing {
	    path: string;
	    entries: FileEntry[];
	
	    static createFrom(source: any = {}) {
	        return new DirListing(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.entries = this.convertValues(source["entries"], FileEntry);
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
	export class DonateLink {
	    name: string;
	    url: string;
	
	    static createFrom(source: any = {}) {
	        return new DonateLink(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.url = source["url"];
	    }
	}
	export class Donor {
	    name: string;
	    note?: string;
	    date?: string;
	
	    static createFrom(source: any = {}) {
	        return new Donor(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.note = source["note"];
	        this.date = source["date"];
	    }
	}
	export class DonorInfo {
	    links: DonateLink[];
	    donors: Donor[];
	    online: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DonorInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.links = this.convertValues(source["links"], DonateLink);
	        this.donors = this.convertValues(source["donors"], Donor);
	        this.online = source["online"];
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
	export class EditFile {
	    path: string;
	    content: string;
	    stamp: string;
	    size: number;
	    mode: string;
	    encoding: string;
	    eol: string;
	
	    static createFrom(source: any = {}) {
	        return new EditFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.content = source["content"];
	        this.stamp = source["stamp"];
	        this.size = source["size"];
	        this.mode = source["mode"];
	        this.encoding = source["encoding"];
	        this.eol = source["eol"];
	    }
	}
	
	export class FindMatch {
	    path: string;
	    line: number;
	    col: number;
	    length: number;
	    text: string;
	
	    static createFrom(source: any = {}) {
	        return new FindMatch(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.line = source["line"];
	        this.col = source["col"];
	        this.length = source["length"];
	        this.text = source["text"];
	    }
	}
	export class FindQuery {
	    reqId: string;
	    dir: string;
	    pattern: string;
	    glob: string;
	    regex: boolean;
	    matchCase: boolean;
	    wholeWord: boolean;
	    recursive: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FindQuery(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reqId = source["reqId"];
	        this.dir = source["dir"];
	        this.pattern = source["pattern"];
	        this.glob = source["glob"];
	        this.regex = source["regex"];
	        this.matchCase = source["matchCase"];
	        this.wholeWord = source["wholeWord"];
	        this.recursive = source["recursive"];
	    }
	}
	export class FindResult {
	    matches: FindMatch[];
	    files: number;
	    truncated: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FindResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.matches = this.convertValues(source["matches"], FindMatch);
	        this.files = source["files"];
	        this.truncated = source["truncated"];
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
	export class LocalEditVersion {
	    size: number;
	    time: number;
	
	    static createFrom(source: any = {}) {
	        return new LocalEditVersion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.size = source["size"];
	        this.time = source["time"];
	    }
	}
	export class LocalEdit {
	    id: string;
	    sessId: string;
	    remote: string;
	    name: string;
	    server: string;
	    app: string;
	    state: string;
	    error: string;
	    conflict: boolean;
	    local: LocalEditVersion;
	    current?: LocalEditVersion;
	    uploaded: string;
	    revision: number;
	
	    static createFrom(source: any = {}) {
	        return new LocalEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.sessId = source["sessId"];
	        this.remote = source["remote"];
	        this.name = source["name"];
	        this.server = source["server"];
	        this.app = source["app"];
	        this.state = source["state"];
	        this.error = source["error"];
	        this.conflict = source["conflict"];
	        this.local = this.convertValues(source["local"], LocalEditVersion);
	        this.current = this.convertValues(source["current"], LocalEditVersion);
	        this.uploaded = source["uploaded"];
	        this.revision = source["revision"];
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
	
	export class LocalPlace {
	    id: string;
	    name: string;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new LocalPlace(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	    }
	}
	export class ProfileInput {
	    id: string;
	    type: string;
	    name: string;
	    host: string;
	    port: number;
	    user: string;
	    password: string;
	    savePassword: boolean;
	    keepPassword: boolean;
	    authType: string;
	    keyPath: string;
	    tmuxSession: string;
	    mac: string;
	
	    static createFrom(source: any = {}) {
	        return new ProfileInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.password = source["password"];
	        this.savePassword = source["savePassword"];
	        this.keepPassword = source["keepPassword"];
	        this.authType = source["authType"];
	        this.keyPath = source["keyPath"];
	        this.tmuxSession = source["tmuxSession"];
	        this.mac = source["mac"];
	    }
	}
	
	export class ReleaseNote {
	    version: string;
	    date: string;
	    notes: string;
	
	    static createFrom(source: any = {}) {
	        return new ReleaseNote(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.date = source["date"];
	        this.notes = source["notes"];
	    }
	}
	export class SessionInfo {
	    cwd: string;
	    tmux: string;
	    cmd: string;
	
	    static createFrom(source: any = {}) {
	        return new SessionInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cwd = source["cwd"];
	        this.tmux = source["tmux"];
	        this.cmd = source["cmd"];
	    }
	}
	
	export class UpdateInfo {
	    current: string;
	    latest: string;
	    available: boolean;
	    notes: ReleaseNote[];
	    assetUrl: string;
	    assetName: string;
	    size: number;
	    pageUrl: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.current = source["current"];
	        this.latest = source["latest"];
	        this.available = source["available"];
	        this.notes = this.convertValues(source["notes"], ReleaseNote);
	        this.assetUrl = source["assetUrl"];
	        this.assetName = source["assetName"];
	        this.size = source["size"];
	        this.pageUrl = source["pageUrl"];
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

export namespace rdesk {
	
	export class Client {
	    id: string;
	    addr: string;
	    since: number;
	
	    static createFrom(source: any = {}) {
	        return new Client(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.addr = source["addr"];
	        this.since = source["since"];
	    }
	}
	export class Found {
	    name: string;
	    os: string;
	    host: string;
	    port: number;
	
	    static createFrom(source: any = {}) {
	        return new Found(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.os = source["os"];
	        this.host = source["host"];
	        this.port = source["port"];
	    }
	}

}

