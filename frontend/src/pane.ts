// A pane is one cell of the split layout: either the server picker or a terminal.
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebglAddon } from '@xterm/addon-webgl';
import { Close, Connect, ConnectSibling, Reconnect, Resize, Write, WriteBinary } from '../wailsjs/go/main/App';
import { ClipboardGetText, ClipboardSetText, EventsOn, WindowFullscreen, WindowUnfullscreen } from '../wailsjs/runtime/runtime';
import { askPassword, Picker } from './picker';
import { DesktopView } from './desktop';
import { hooks, refreshState, store, type ProfileView } from './state';
import { viewFor, type FileView } from './viewers';
import { EditorView, type DocumentBackup } from './editor';
import { ExplorerView } from './explorer';
import { errMsg, h, openModal, toast } from './ui';
import { t } from './i18n';
import { keyLabel, keyOf, matchKey } from './keys';

export type PaneState = 'picker' | 'connecting' | 'connected' | 'reconnecting' | 'ended' | 'failed' | 'editor' | 'explorer';

const termTheme = {
  background: '#18181b', foreground: '#e4e4e7', cursor: '#e4e4e7', cursorAccent: '#18181b',
  selectionBackground: '#3f6fb580',
  black: '#27272a', red: '#f87171', green: '#4ade80', yellow: '#facc15', blue: '#60a5fa',
  magenta: '#c084fc', cyan: '#22d3ee', white: '#d4d4d8',
  brightBlack: '#71717a', brightRed: '#fca5a5', brightGreen: '#86efac', brightYellow: '#fde047',
  brightBlue: '#93c5fd', brightMagenta: '#d8b4fe', brightCyan: '#67e8f9', brightWhite: '#fafafa',
};

const termByEl = new WeakMap<Element, Pane>();
let uid = 0;

export class Pane {
  id = ++uid;
  el: HTMLDivElement;
  state: PaneState = 'picker';
  title = t('Pilih server');
  profile: ProfileView | null = null;
  sessionId = '';
  term: Terminal | null = null;
  /** Per-pane sidebar position. */
  sb = { path: '', follow: true };

  private picker: Picker | null = null;
  private fit: FitAddon | null = null;
  private badge: HTMLDivElement;
  private unsubs: (() => void)[] = [];
  private ro: ResizeObserver;

  /** Set when this pane shows a file editor instead of a terminal. */
  editor: FileView | null = null;
  local = false;
  sidebarLocal = false;
  explorer: ExplorerView | null = null;
  /** The terminal pane whose connection the editor uses (for sidebar and AI). */
  editorSrc: Pane | null = null;
  /** Set when this pane shows a remote desktop. */
  desk: DesktopView | null = null;

  /** A remote desktop that covers the whole screen. */
  full = false;
  setFull(on: boolean) {
    if (on === this.full || (on && !this.desk)) return;
    this.full = on;
    this.el.classList.toggle('full', on);
    if (on) WindowFullscreen(); else WindowUnfullscreen();
    this.desk?.focus();
  }

  constructor(showPicker = true) {
    this.badge = h('div', { class: 'pane-badge hidden' });
    this.el = h('div', { class: 'pane' });
    this.el.addEventListener('mousedown', () => { if (hooks.activePane() !== this) hooks.focusPane(this); }, true);
    this.ro = new ResizeObserver(() => this.refit());
    this.ro.observe(this.el);
    if (showPicker) this.showPicker();
  }

  get connected() { return this.state === 'connected' && !!this.sessionId; }

  focus() {
    if (this.explorer) this.explorer.focus();
    else if (this.editor) { this.editor.focus(); void this.editor.peekEditor?.().checkDisk(); }
    else if (this.desk) this.desk.focus();
    else if (this.term) this.term.focus();
    else this.picker?.focus();
  }

  /** Turns this pane into an editor for a remote file. Resolves false if it could not be opened. */
  async openEditor(src: Pane, path: string, initial?: { text: string; language?: string }, backup?: DocumentBackup, asText = false): Promise<boolean> {
    this.picker?.dispose();
    this.picker = null;
    this.sidebarLocal = false;
    this.editorSrc = src;
    const changed = () => {
      this.editorSrc = hooks.allPanes().find(p => p.sessionId === ed.sessionId) ?? (ed.sessionId === 'local' ? hooks.localPane() : src);
      this.title = (ed.dirty ? '● ' : '') + ed.fileName;
      hooks.paneChanged(this);
    };
    const ed: FileView = initial ? new EditorView(src.sessionId, path, changed, initial) : viewFor(src.sessionId, path, changed, backup, asText);
    this.editor = ed;
    this.title = ed.fileName;
    this.el.replaceChildren(ed.el);
    this.state = 'editor';
    this.el.style.setProperty('--wails-drop-target', 'drop');
    hooks.paneChanged(this);
    try {
      await ed.load();
      return !this.disposed && this.editor === ed;
    } catch (e) {
      if (!this.disposed && this.editor === ed) toast(t('Tidak bisa membuka {0}: {1}', ed.fileName, errMsg(e)), 'error');
      return false;
    }
  }

  async openExplorer(startDir: string) {
    this.el.style.removeProperty('--wails-drop-target');
    this.picker?.dispose();
    this.picker = null;
    this.sidebarLocal = false;
    this.profile = null;
    this.editorSrc = hooks.localPane();
    this.state = 'explorer';
    const changed = () => {
      this.title = this.explorer?.title || t('Komputer ini');
      hooks.paneChanged(this);
    };
    this.explorer = new ExplorerView({ pane: this, startDir, onChange: changed });
    this.el.replaceChildren(this.explorer.el);
    changed();
    await this.explorer.load();
  }

  /** Asks about unsaved changes. Resolves true when the pane may be closed. */
  async canClose(): Promise<boolean> {
    if (this.editor?.peekEditor?.().isSaving) {
      toast(t('File ini sedang disimpan.'));
      return false;
    }
    if (!this.editor?.dirty) return true;
    const body = h('div', { class: 'modal-text' });
    body.textContent = t('Simpan perubahan pada "{0}" sebelum ditutup?', this.editor.fileName);
    const r = await openModal(t('Perubahan belum disimpan'), body, [
      { label: t('Batal'), value: 'cancel' },
      { label: t('Jangan simpan'), value: 'discard', danger: true },
      { label: t('Simpan'), value: 'save', primary: true },
    ]);
    if (r === 'save') return this.editor.save();
    return r === 'discard';
  }

  private setState(s: PaneState) {
    this.state = s;
    hooks.paneChanged(this);
  }

  showPicker() {
    this.teardownTerm();
    this.editor?.dispose();
    this.editor = null;
    this.editorSrc = null;
    this.profile = null;
    this.sidebarLocal = false;
    this.title = t('Pilih server');
    this.el.innerHTML = '';
    this.picker = new Picker(p => this.start(p));
    this.el.style.setProperty('--wails-drop-target', 'drop');
    this.el.append(this.picker.el);
    this.setState('picker');
    setTimeout(() => { if (hooks.activePane() === this) this.focus(); }, 0);
  }

  private mountTerm() {
    this.sidebarLocal = false;
    this.el.style.removeProperty('--wails-drop-target');
    this.picker?.dispose();
    this.picker = null;
    this.el.innerHTML = '';
    const host = h('div', { class: 'term-host' });
    this.el.append(host, this.badge);
    const s = store.settings;
    const term = new Terminal({
      fontFamily: s.fontFamily, fontSize: s.fontSize, scrollback: s.scrollback,
      cursorBlink: true, allowProposedApi: true, theme: termTheme,
      rightClickSelectsWord: false, macOptionClickForcesSelection: false,
      drawBoldTextInBrightColors: false, minimumContrastRatio: 1,
    });
    this.fit = new FitAddon();
    term.loadAddon(this.fit);
    term.open(host);
    try {
      const gl = new WebglAddon();
      gl.onContextLoss(() => gl.dispose());
      term.loadAddon(gl);
    } catch { /* canvas/DOM renderer fallback */ }
    termByEl.set(host, this);
    this.term = term;

    term.onData(d => this.input(d));
    term.onBinary(d => {
      if (!this.connected) return;
      let b = '';
      for (let i = 0; i < d.length; i++) b += String.fromCharCode(d.charCodeAt(i) & 0xff);
      this.out(true, b);
    });
    term.onResize(({ cols, rows }) => { if (this.sessionId) Resize(this.sessionId, cols, rows); });
    term.attachCustomKeyEventHandler(e => {
      if (e.type === 'keydown' && matchKey(e, keyOf('paste_alt'))) { e.preventDefault(); this.paste(); return false; }
      return true;
    });
    host.addEventListener('contextmenu', e => { e.preventDefault(); this.paste(); });
    host.addEventListener('auxclick', e => { if (e.button === 1) { e.preventDefault(); this.paste(); } });
    this.refit();
  }

  private teardownTerm() {
    this.unsubs.forEach(f => f());
    this.unsubs = [];
    if (this.sessionId) Close(this.sessionId);
    this.sessionId = '';
    this.outQ = [];
    this.setFull(false);
    this.desk?.dispose();
    this.desk = null;
    this.term?.dispose();
    this.term = null;
    this.fit = null;
    this.badge.classList.add('hidden');
  }

  refit() {
    this.desk?.fit();
    if (!this.term || !this.fit) return;
    if (this.el.clientWidth < 20 || this.el.clientHeight < 20) return;
    requestAnimationFrame(() => {
      try { this.fit?.fit(); } catch { /* not visible */ }
    });
  }

  keysChanged() {
    this.picker?.keysChanged();
    this.editor?.keysChanged?.();
  }

  setFont(family: string, size: number) {
    this.editor?.setFontSize(size);
    if (!this.term) return;
    this.term.options.fontFamily = family;
    this.term.options.fontSize = size;
    this.refit();
  }

  /** Copies the selection to the Windows clipboard (never the server's). */
  copySelection() {
    if (!this.term) return;
    const text = selectionText(this.term);
    if (!text) return;
    ClipboardSetText(text).then(ok => {
      if (ok === false) { toast(t('Gagal menyalin ke clipboard'), 'error'); return; }
      const lines = text.split('\r\n').length;
      toast(lines > 1 ? t('Copy berhasil ({0} baris)', lines) : t('Copy berhasil'), 'success');
    }).catch(() => toast(t('Gagal menyalin ke clipboard'), 'error'));
  }

  async paste() {
    const text = await ClipboardGetText();
    if (text && this.term) this.term.paste(text.replace(/\r?\n/g, '\r'));
  }

  private failedRetry: (() => void) | null = null;

  private input(d: string) {
    if (this.state === 'connected') {
      this.out(false, d);
      if (d.includes('\r')) hooks.enterPressed(this);
      return;
    }
    if (this.state === 'ended') {
      if (d === '\r') this.reconnect();
      return;
    }
    if (this.state === 'failed') {
      if (d === '\r') this.failedRetry?.();
      else if (d === '\x1b') this.showPicker();
    }
  }

  private status(msg: string, color = '90') {
    this.term?.write(`\r\n\x1b[${color}m${msg}\x1b[0m\r\n`);
  }

  /** Start a new connection from the picker. */
  async start(p: ProfileView, password = "", save = false): Promise<void> {
    // Key logins try without asking; a passphrase is requested only if the key needs one.
    if (p.authType !== 'key' && !p.hasPassword && !password) {
      const r = await askPassword(p);
      if (!r) return;
      password = r.password; save = r.save;
    }
    if (p.type === 'desktop') return this.startDesktop(p, password, save);
    this.profile = p;
    this.title = p.name;
    if (!this.term) this.mountTerm();
    this.setState('connecting');
    this.term!.write(`\x1b[90m${t('Menghubungkan ke {0} …', `${p.user}@${p.host}:${p.port}`)}\x1b[0m`);
    await new Promise(r => setTimeout(r, 30)); // let fit settle
    const { cols, rows } = this.term!;
    try {
      const id = await Connect(p.id, password, save, cols, rows);
      this.sessionId = id;
      this.term!.reset();
      this.unsubs.push(
        EventsOn('d:' + id, (b64: string) => this.term?.write(b64ToBytes(b64))),
        EventsOn('s:' + id, (st: { state: string; msg: string }) => this.onSessionState(st)),
      );
      this.setState('connected');
      if (save) refreshState();
      this.term!.focus();
    } catch (e) {
      const msg = String(e);
      if (msg.startsWith('auth:')) {
        const r = await askPassword(p, errMsg(e));
        if (!r) { this.showPicker(); return; }
        this.term!.write('\r\n');
        return this.start(p, r.password, r.save);
      }
      this.setState('failed');
      this.status(t('Gagal konek: ') + errMsg(e), '31');
      this.status(t('Enter = coba lagi · Esc = kembali ke daftar server'));
      this.failedRetry = () => { this.term!.write('\r\n'); this.start(p, password, false); };
    }
  }

  /** A message in the middle of the pane, for remote desktops (no terminal to write to). */
  private message(text: string, ...buttons: [string, () => void][]) {
    this.el.querySelector('.desk-message')?.remove();
    if (!text) return;
    this.el.append(h('div', { class: 'desk-message' }, h('div', {}, text),
      h('div', { class: 'desk-message-buttons' }, ...buttons.map(([label, fn], i) =>
        h('button', { class: 'btn' + (i ? '' : ' primary'), onclick: fn }, label)))));
  }

  private async startDesktop(p: ProfileView, password: string, save: boolean): Promise<void> {
    this.sidebarLocal = false;
    this.el.style.removeProperty('--wails-drop-target');
    this.profile = p;
    this.title = p.name;
    this.sb.follow = false; // there is no terminal folder to follow
    this.picker?.dispose();
    this.picker = null;
    this.el.replaceChildren(this.badge);
    this.setState('connecting');
    this.message(t('Menghubungkan ke {0} …', `${p.host}:${p.port}`));
    const back: [string, () => void] = [t('Daftar server'), () => this.showPicker()];
    try {
      const id = await Connect(p.id, password, save, 80, 24);
      if (this.disposed) { Close(id); return; }
      this.sessionId = id;
      this.message('');
      this.desk = new DesktopView(id, () => hooks.toggleFullscreen());
      this.el.prepend(this.desk.el);
      this.unsubs.push(EventsOn('s:' + id, (st: { state: string; msg: string }) => this.onDesktopState(st)));
      this.setState('connected');
      if (save) refreshState();
      if (hooks.activePane() === this) {
        this.focus();
        if (localStorage.getItem('desk-full') !== '0') {
          this.setFull(true);
          toast(t('Layar penuh. Tekan {0} atau arahkan mouse ke tepi atas untuk keluar, misalnya untuk membuka sidebar file.', keyLabel('fullscreen')));
        }
      }
    } catch (e) {
      if (this.disposed) return;
      if (String(e).startsWith('auth:')) {
        const r = await askPassword(p, errMsg(e));
        if (!r) { this.showPicker(); return; }
        return this.startDesktop(p, r.password, r.save);
      }
      this.setState('failed');
      this.message(t('Gagal konek: ') + errMsg(e), [t('Coba lagi'), () => this.startDesktop(p, password, false)], back);
    }
  }

  private onDesktopState(st: { state: string; msg: string }) {
    const desk = this.desk;
    if (!desk) return;
    desk.live = st.state === 'connected';
    this.badge.classList.toggle('hidden', st.state !== 'reconnecting');
    const again: [string, () => void] = [t('Sambung ulang'), () => {
      this.message(t('Menyambung ulang…'));
      this.setState('connecting');
      Reconnect(this.sessionId, '').catch(e => this.onDesktopState({ state: 'error', msg: errMsg(e) }));
    }];
    const back: [string, () => void] = [t('Daftar server'), () => this.showPicker()];
    if (st.state === 'exited' || st.state === 'error') this.setFull(false);
    switch (st.state) {
      case 'connected': this.message(''); this.setState('connected'); break;
      case 'reconnecting': this.badge.textContent = st.msg || t('Menyambung ulang…'); this.setState('reconnecting'); break;
      case 'exited': this.message(t('Sesi diakhiri oleh komputer tujuan.'), again, back); this.setState('ended'); break;
      case 'error': this.message(st.msg, again, back); this.setState('ended'); break;
    }
  }

  /** Connects this (new) pane to the same server as src, reusing its login,
   *  as a plain shell in dir. Used by the AI agent. Throws on failure. */
  async startSibling(src: Pane, dir: string): Promise<void> {
    this.profile = src.profile;
    this.title = (src.profile?.name ?? 'Server') + ' · AI';
    this.mountTerm();
    this.setState('connecting');
    await new Promise(r => setTimeout(r, 30)); // let fit settle
    const { cols, rows } = this.term!;
    try {
      const id = await ConnectSibling(src.sessionId, dir, cols, rows);
      this.sessionId = id;
      this.term!.reset();
      this.unsubs.push(
        EventsOn('d:' + id, (b64: string) => this.term?.write(b64ToBytes(b64))),
        EventsOn('s:' + id, (st: { state: string; msg: string }) => this.onSessionState(st)),
      );
      this.setState('connected');
    } catch (e) {
      this.setState('failed');
      this.status(t('Gagal konek: ') + errMsg(e), '31');
      throw e;
    }
  }

  private onSessionState(st: { state: string; msg: string }) {
    switch (st.state) {
      case 'connected':
        this.badge.classList.add('hidden');
        this.setState('connected');
        break;
      case 'reconnecting':
        this.badge.textContent = st.msg || t('Menyambung ulang…');
        this.badge.classList.remove('hidden');
        this.setState('reconnecting');
        break;
      case 'exited':
        this.badge.classList.add('hidden');
        this.setState('ended');
        this.status(t('[Sesi berakhir — Enter: sambung ulang · {0}: tutup]', keyLabel('close_pane')));
        break;
      case 'error':
        this.badge.classList.add('hidden');
        this.setState('ended');
        this.status(st.msg, '31');
        this.status(t('[Enter: sambung ulang · {0}: tutup]', keyLabel('close_pane')));
        break;
    }
  }

  private async reconnect(password = ""): Promise<void> {
    if (!this.sessionId || !this.profile) return;
    this.setState('connecting');
    this.status(t('Menyambung ulang…'));
    try {
      await Reconnect(this.sessionId, password);
    } catch (e) {
      if (String(e).startsWith('auth:')) {
        const r = await askPassword(this.profile, errMsg(e));
        if (r) return this.reconnect(r.password);
      } else {
        this.status(t('Gagal: ') + errMsg(e), '31');
      }
      this.setState('ended');
      this.status(t('[Enter: coba lagi · {0}: tutup]', keyLabel('close_pane')));
    }
  }

  /** Type text into the shell (e.g. "cd" from the sidebar). */
  send(text: string) {
    if (this.connected) this.out(false, text);
  }

  // Input goes out strictly in order, one call at a time. Wails runs each call
  // in its own goroutine, so firing one Write per mouse-motion report let them
  // race and arrive reordered; input that piles up meanwhile is sent together.
  private outQ: { bin: boolean; data: string }[] = [];
  private outBusy = false;

  private out(bin: boolean, data: string) {
    const last = this.outQ[this.outQ.length - 1];
    if (last && last.bin === bin) last.data += data;
    else this.outQ.push({ bin, data });
    if (!this.outBusy) void this.flushOut();
  }

  private async flushOut() {
    this.outBusy = true;
    try {
      while (this.outQ.length) {
        const { bin, data } = this.outQ.shift()!;
        const id = this.sessionId;
        if (!id) continue;
        try { await (bin ? WriteBinary(id, btoa(data)) : Write(id, data)); } catch { /* session gone */ }
      }
    } finally {
      this.outBusy = false;
    }
  }

  private disposed = false;

  dispose() {
    this.disposed = true;
    hooks.paneDisposed(this);
    this.ro.disconnect();
    this.teardownTerm();
    this.picker?.dispose();
    this.editor?.dispose();
    this.explorer?.dispose();
    this.el.remove();
  }
}

/** One screen row of a selection. */
export interface SelRow {
  /** Selected part of the row, including trailing blanks. */
  full: string;
  /** True when the next row is a continuation of this one (soft-wrapped). */
  wrapsToNext: boolean;
}

const BLANK_END = /[ \t ]+$/;

/**
 * Builds clipboard text from selected screen rows:
 * - blanks at the end of every row are dropped (programs and tmux pad rows with spaces),
 * - rows that only continue because the line was too long for the screen are joined
 *   back into one line, so sentences flow; if the program padded the row before
 *   wrapping (it broke at a space), a single space is put between the words,
 * - real line breaks become CRLF, which Notepad and Word understand.
 */
export function joinSelectionRows(rows: SelRow[]): string {
  let out = '';
  for (let i = 0; i < rows.length; i++) {
    const prev = rows[i - 1];
    let text = rows[i].full.replace(BLANK_END, '');
    if (prev) {
      if (prev.wrapsToNext) {
        const prevPadded = BLANK_END.test(prev.full);
        if (prevPadded) {
          text = text.replace(/^[ \t ]+/, '');
          if (text && out && !/\s$/.test(out)) out += ' ';
        }
      } else {
        out += '\r\n';
      }
    }
    out += text;
  }
  return out.replace(/(\r\n)+$/, '');
}

/** Reads the current selection row by row from the terminal buffer. */
export function selectionText(term: Terminal): string {
  const pos = term.getSelectionPosition();
  if (!pos) return '';
  const buf = term.buffer.active;
  // xterm reports 0-based columns/rows here (despite its docs saying 1-based).
  const rows: SelRow[] = [];
  for (let y = pos.start.y; y <= pos.end.y; y++) {
    const line = buf.getLine(y);
    if (!line) continue;
    const from = y === pos.start.y ? pos.start.x : 0;
    const to = y === pos.end.y ? pos.end.x : term.cols;
    const next = y < pos.end.y ? buf.getLine(y + 1) : undefined;
    rows.push({ full: line.translateToString(false, from, to), wrapsToNext: !!next?.isWrapped });
  }
  return joinSelectionRows(rows);
}

function b64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

// ---------------------------------------------------------------------------
// Mouse behaviour.
// - Plain shell (the program has not asked for the mouse): xterm.js selects
//   natively; the selection is copied when the button is released.
// - A program that uses the mouse (tmux with mouse on, opencode, htop, mc…):
//   a plain CLICK goes to the program (tabs, buttons, panes), while a DRAG or a
//   double/triple click selects text locally and copies it. For that the press
//   is held back until we know which one it is; a drag then starts a selection
//   with xterm's "force selection" modifier (Shift), a click is replayed to the
//   program as a normal press + release.
// The wheel is not touched, so it still scrolls (tmux history included).
let dragging = false;
let dragPane: Pane | null = null;
let forced = false; // the current drag selects locally in a mouse-using program
let pending: { pane: Pane; down: MouseEvent; target: EventTarget } | null = null;
const synthetic = new WeakSet<Event>();

function forceShift(e: MouseEvent) {
  if (!e.shiftKey) Object.defineProperty(e, 'shiftKey', { get: () => true });
}
function inTerm(e: Event): Pane | null {
  const host = (e.target as Element | null)?.closest?.('.term-host');
  return host ? termByEl.get(host) ?? null : null;
}
const usesMouse = (p: Pane) => (p.term?.modes.mouseTrackingMode ?? 'none') !== 'none';

/** Replays a mouse event to xterm.js (which does not check isTrusted). */
function replay(target: EventTarget, type: 'mousedown' | 'mouseup', from: MouseEvent, shift: boolean) {
  const ev = new MouseEvent(type, {
    bubbles: true, cancelable: true, composed: true, view: window, detail: 1,
    clientX: from.clientX, clientY: from.clientY, screenX: from.screenX, screenY: from.screenY,
    button: 0, buttons: type === 'mousedown' ? 1 : 0,
    shiftKey: shift, ctrlKey: from.ctrlKey, altKey: from.altKey, metaKey: from.metaKey,
  });
  synthetic.add(ev);
  target.dispatchEvent(ev);
}

function endDrag() {
  dragging = false;
  forced = false;
  const p = dragPane;
  dragPane = null;
  // Copy once the selection is final (after xterm handled this mouseup).
  // Covers drags, double-click (word) and triple-click (line) selection.
  if (p && store.settings.copyOnSelect) setTimeout(() => { if (p.term?.hasSelection()) p.copySelection(); }, 0);
}

window.addEventListener('mousedown', e => {
  if (synthetic.has(e)) return;
  const p = inTerm(e);
  if (!p) return;
  if (e.button === 0 && e.detail === 1 && !e.shiftKey) p.term?.clearSelection();
  if (!usesMouse(p)) { // plain shell: native selection
    if (e.button === 0) { dragging = true; dragPane = p; }
    return;
  }
  if (e.button !== 0) { forceShift(e); return; } // right/middle click: paste, not sent to the program
  if (e.shiftKey || e.detail >= 2) { // Shift+drag, double/triple click: select locally
    dragging = true; dragPane = p; forced = true;
    forceShift(e);
    return;
  }
  // Left press in a mouse-using program: wait to see if it is a click or a drag.
  e.stopImmediatePropagation();
  e.preventDefault();
  hooks.focusPane(p);
  p.term?.focus();
  pending = { pane: p, down: e, target: e.target! };
}, true);

window.addEventListener('mousemove', e => {
  if (synthetic.has(e)) return;
  if (pending) {
    const d = pending.down;
    if (Math.abs(e.clientX - d.clientX) + Math.abs(e.clientY - d.clientY) < 4) { e.stopImmediatePropagation(); return; }
    // It is a drag: start a local selection where the button went down.
    const { pane, target } = pending;
    pending = null;
    dragging = true; dragPane = pane; forced = true;
    replay(target, 'mousedown', d, true);
  }
  if (dragging && forced) forceShift(e);
}, true);

window.addEventListener('mouseup', e => {
  if (synthetic.has(e)) return;
  if (pending) {
    // A click: give it to the program (e.g. a tab or button in opencode).
    const { target, down } = pending;
    pending = null;
    e.stopImmediatePropagation();
    replay(target, 'mousedown', down, false);
    replay(target, 'mouseup', e, false);
    return;
  }
  if (!dragging) return;
  if (forced) forceShift(e);
  endDrag();
}, true);

for (const type of ['click', 'dblclick'] as const) {
  window.addEventListener(type, e => { if (forced || (inTerm(e) && dragging)) forceShift(e as MouseEvent); }, true);
}
