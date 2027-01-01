// Shared application state and cross-module hooks.
import { GetState, SaveSettings } from '../wailsjs/go/main/App';
import { main } from '../wailsjs/go/models';
import { setLang } from './i18n';
import type { Pane } from './pane';
import type { LatexView } from './latexview';
import type { EditorView } from './editor';

export interface ProfileView {
  /** '' = SSH terminal, 'desktop' = remote desktop. */
  type: string;
  id: string; name: string; host: string; port: number; user: string;
  hasPassword: boolean; authType: string; keyPath: string; tmuxSession: string; mac: string;
}

export interface Settings {
  fontFamily: string; fontSize: number; scrollback: number; copyOnSelect: boolean;
  sidebarVisible: boolean; sidebarWidth: number; sidebarFollow: boolean;
  keepaliveSeconds: number; tmuxMouse: boolean; downloadDir: string;
  aiVisible: boolean; aiWidth: number; aiProvider: string; aiModels: Record<string, string>;
  setupDone: boolean;
  editorWordWrap: boolean; editorTabSize: number;
  editorMinimap: boolean; editorWhitespace: boolean; recentFiles: string[];
  skipUpdate: string;
  /** '' = Windows display language, 'id' or 'en' (applied at start-up). */
  language: string;
  aiAgentMode: boolean;
  companion: boolean; companionProvider: string; companionModel: string;
  keys: Record<string, string>; keysVersion: number;
  latexEngine: string; latexAutoBuild: boolean; latexPreviewOff: boolean;
}

export const store = {
  settings: {} as Settings,
  profiles: [] as ProfileView[],
  configPath: '',
  configError: '',
  /** 'windows', 'linux' or 'darwin'. */
  os: 'windows',
  listeners: new Set<() => void>(),
};

export async function refreshState() {
  const s = await GetState();
  store.settings = s.settings as unknown as Settings;
  store.profiles = (s.profiles || []) as unknown as ProfileView[];
  store.configPath = s.configPath;
  store.configError = s.configError;
  store.os = s.os;
  setLang(s.lang);
  store.listeners.forEach(f => f());
}

let saveTimer = 0;
export function saveSettingsSoon() {
  clearTimeout(saveTimer);
  saveTimer = window.setTimeout(() => SaveSettings(main.Settings.createFrom(store.settings)), 600);
}

export function cancelSettingsSave() {
  clearTimeout(saveTimer);
}

/** Hooks implemented by the layout controller (avoids circular imports). */
export const hooks = {
  paneChanged: (_p: Pane) => {},
  closePane: (_p: Pane) => {},
  focusPane: (_p: Pane) => {},
  activePane: (): Pane | null => null,
  latexView: (): LatexView | null => null,
  allPanes: (): Pane[] => [],
  enterPressed: (_p: Pane) => {},
  openEditor: (_src: Pane, _path: string, _asText?: boolean): Promise<Pane | null> => Promise.resolve(null),
  localPane: (): Pane => { throw new Error('not ready'); },
  newDocument: (_text?: string, _name?: string, _language?: string): Promise<Pane> => Promise.reject(new Error('not ready')),
  openExplorer: (_dir?: string): Promise<Pane> => Promise.reject(new Error('not ready')),
  openDocuments: (): Promise<void> => Promise.resolve(),
  openFolder: (): Promise<void> => Promise.resolve(),
  saveAll: (): Promise<void> => Promise.resolve(),
  editorSaved: (_editor?: EditorView) => {},
  /** Opens a new tab with an extra terminal to src's server (for the AI agent). */
  openAITerminal: (_src: Pane, _dir: string): Promise<Pane> => Promise.reject(new Error('not ready')),
  paneFocused: (_p: Pane) => {},
  /** Brings p's tab to the front (used while the AI agent works on it). */
  revealPane: (_p: Pane) => {},
  paneDisposed: (_p: Pane) => {},
  toggleAI: () => {},
  aiAction: (_action: string) => {},
  toggleFullscreen: () => {},
  filesChanged: () => {},
  /** The sidebar opened or reloaded a folder of this computer. */
  localFolderShown: (_path: string) => {},
  showSetup: (_focus: string) => {},
  keysChanged: () => {},
};
