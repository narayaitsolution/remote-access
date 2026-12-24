// The remote desktop view of a pane: draws the host's screen, fits it to the
// pane, and sends mouse and keyboard. Messages are defined in rdesk/proto.go.
import { DesktopEndpoint, DesktopEvents, DesktopSend } from '../wailsjs/go/main/App';
import { EventsOn } from '../wailsjs/runtime/runtime';
import { icons } from './icons';
import { store } from './state';
import { t } from './i18n';
import { contextMenu, h } from './ui';

const HELLO = 1, FRAME = 2, CURSOR = 3, NOTICE = 5;
const ACK = 16, INPUT = 17, DISPLAY = 18, PAUSE = 19, SCREEN = 20;
const LOSSLESS = 6;

interface Display { x: number; y: number; w: number; h: number }
interface Hello { name: string; os: string; displays: Display[]; current: number }

const noticeText = (code: string): string => ({
  blocked: t('Layar komputer ini sedang tidak bisa ditampilkan (terkunci, atau ada permintaan izin administrator di sana). Supaya bisa, aktifkan "Izinkan juga di layar login" pada pengaturan Remote Desktop di komputer itu.'),
  wayland: t('Komputer ini memakai Wayland, yang belum didukung. Login ulang di sana dengan sesi Xorg/X11.'),
  nodisplay: t('Komputer ini tidak punya layar X11 yang bisa ditampilkan.'),
  permission: t('macOS belum mengizinkan perekaman layar. Aktifkan Remote Terminal di System Settings → Privacy & Security → Screen Recording dan Accessibility, lalu buka ulang aplikasinya di sana.'),
}[code] ?? code);

export class DesktopView {
  el: HTMLElement;
  private canvas = h('canvas', { class: 'desk-canvas', tabindex: '0' });
  private ctx = this.canvas.getContext('2d', { alpha: false, desynchronized: true })!;
  private stage: HTMLElement;
  private noticeEl = h('div', { class: 'desk-notice hidden' });
  private quality = h('span', { class: 'desk-quality' });
  private monitors = h('span', { class: 'desk-monitors' });
  private hello: Hello | null = null;
  private ws: WebSocket | null = null;
  private unsub: (() => void) | null = null;
  private queue: Promise<void> = Promise.resolve();
  private closed = false;
  private held = new Set<string>();
  private vis: IntersectionObserver;
  private paused = false;
  /** False while the connection is down: input is dropped. */
  live = true;

  constructor(private id: string, private onFullscreen: () => void) {
    const bar = h('div', { class: 'desk-bar' },
      this.monitors, this.quality,
      h('button', { class: 'icon-btn', title: t('Kirim tombol khusus'), html: icons.keyboard, onclick: (e: MouseEvent) => this.keysMenu(e) }),
      h('button', { class: 'icon-btn', title: t('Layar penuh'), html: icons.fullscreen, onclick: () => { this.onFullscreen(); this.focus(); } }));
    this.stage = h('div', { class: 'desk-stage' }, this.canvas);
    this.el = h('div', { class: 'desk-host' }, this.stage, bar, this.noticeEl);
    this.canvas.width = this.canvas.height = 1;
    this.mouse();
    this.keyboard();
    // A hidden tab needs no pictures.
    this.vis = new IntersectionObserver(es => {
      this.paused = !es[es.length - 1].isIntersecting;
      this.send(PAUSE, [this.paused ? 1 : 0]);
    });
    this.vis.observe(this.el);
    void this.open();
  }

  focus() { this.canvas.focus({ preventScroll: true }); }

  dispose() {
    this.closed = true;
    this.vis.disconnect();
    this.unsub?.();
    this.ws?.close();
    this.el.remove();
  }

  // ---------- connection to the Go side ----------

  private async open() {
    let url = '';
    try { url = await DesktopEndpoint(this.id); } catch { /* use events */ }
    if (this.closed) return;
    if (!url) { this.useEvents(); return; }
    let ws: WebSocket;
    try { ws = new WebSocket(url); } catch { this.useEvents(); return; }
    ws.binaryType = 'arraybuffer';
    this.ws = ws;
    ws.onmessage = e => this.receive(new Uint8Array(e.data as ArrayBuffer));
    ws.onopen = () => { if (this.paused) this.send(PAUSE, [1]); };
    ws.onclose = () => { this.ws = null; if (!this.closed) this.useEvents(); };
  }

  /** Slower path that always works, should the WebSocket be refused. */
  private useEvents() {
    if (this.unsub) return;
    this.unsub = EventsOn('k:' + this.id, (b64: string) => this.receive(Uint8Array.from(atob(b64), c => c.charCodeAt(0))));
    DesktopEvents(this.id).then(() => this.send(DISPLAY, [this.hello?.current ?? 0])).catch(() => { /* closed */ });
  }

  // Calls made through Wails may overtake each other; keep them in order.
  private evq: Promise<unknown> = Promise.resolve();

  private send(type: number, body: ArrayLike<number>) {
    const msg = new Uint8Array(1 + body.length);
    msg[0] = type;
    msg.set(body, 1);
    if (this.ws) {
      if (this.ws.readyState === WebSocket.OPEN) this.ws.send(msg);
    } else if (this.unsub) {
      this.evq = this.evq.then(() => DesktopSend(this.id, btoa(String.fromCharCode(...msg)))).catch(() => { /* closed */ });
    }
  }

  private input(ev: Record<string, unknown>) {
    if (this.live) this.send(INPUT, new TextEncoder().encode(JSON.stringify(ev)));
  }

  private receive(m: Uint8Array) {
    const text = () => new TextDecoder().decode(m.subarray(1));
    switch (m[0]) {
      case FRAME:
        this.setNotice(''); // there is a picture again, also after a reconnect
        // Frames are drawn strictly in order; the answer tells the host how fast that went.
        this.queue = this.queue.then(() => this.draw(m)).catch(() => { /* broken picture: skip */ })
          .then(() => { if (!this.closed) this.send(ACK, m.subarray(1, 5)); });
        break;
      case HELLO: this.hello = JSON.parse(text()); this.paintMonitors(); this.sendScreen(); break;
      case CURSOR: this.canvas.style.cursor = text() || 'default'; break;
      case NOTICE: this.setNotice(noticeText(text())); break;
    }
  }

  // ---------- picture ----------

  private async draw(m: Uint8Array) {
    const v = new DataView(m.buffer, m.byteOffset, m.byteLength);
    const w = v.getUint16(5), hgt = v.getUint16(7), level = v.getUint8(9), ms = v.getUint16(10), n = v.getUint16(12);
    const jobs: Promise<{ x: number; y: number; w: number; h: number; bmp: ImageBitmap }>[] = [];
    let p = 14;
    for (let i = 0; i < n; i++) {
      const r = { x: v.getUint16(p), y: v.getUint16(p + 2), w: v.getUint16(p + 4), h: v.getUint16(p + 6) };
      const size = v.getUint32(p + 8);
      const blob = new Blob([m.subarray(p + 12, p + 12 + size) as BlobPart], { type: level >= LOSSLESS ? 'image/png' : 'image/jpeg' });
      jobs.push(createImageBitmap(blob).then(bmp => ({ ...r, bmp })));
      p += 12 + size;
    }
    const parts = await Promise.all(jobs);
    if (this.closed) return;
    if (this.canvas.width !== w || this.canvas.height !== hgt) {
      this.canvas.width = w;
      this.canvas.height = hgt;
      this.fit();
    }
    for (const r of parts) {
      this.ctx.drawImage(r.bmp, r.x, r.y, r.w, r.h);
      r.bmp.close();
    }
    this.paintQuality(level, ms);
  }

  /** Asks the host for the resolution of this screen, so the picture is not
   *  scaled in full screen. The host keeps its own when it has no such mode. */
  private sendScreen() {
    const k = window.devicePixelRatio || 1;
    const w = Math.round(screen.width * k), hgt = Math.round(screen.height * k);
    this.lastScreen = w + 'x' + hgt;
    this.send(SCREEN, [w >> 8, w & 255, hgt >> 8, hgt & 255]);
  }
  private lastScreen = '';

  /** Scales the picture to the pane, keeping the proportions of the host's screen. */
  fit() {
    // The window may have moved to another monitor.
    const k = window.devicePixelRatio || 1;
    if (this.hello && this.lastScreen !== Math.round(screen.width * k) + 'x' + Math.round(screen.height * k)) this.sendScreen();
    const { width, height } = this.canvas;
    const bw = this.stage.clientWidth, bh = this.stage.clientHeight;
    if (width < 2 || !bw || !bh) return;
    // One host pixel on one local pixel when that is almost what fits: sharpest.
    const dpr = window.devicePixelRatio || 1;
    let s = Math.min(bw / width, bh / height);
    if (Math.abs(s * dpr - 1) < 0.02 && 1 / dpr <= s) s = 1 / dpr;
    this.canvas.style.width = width * s + 'px';
    this.canvas.style.height = height * s + 'px';
  }

  private lastQ = '';
  private paintQuality(level: number, ms: number) {
    const bars = Math.max(1, Math.min(5, level));
    const key = bars + '|' + Math.round(ms / 5);
    if (key === this.lastQ) return;
    this.lastQ = key;
    this.quality.textContent = '●'.repeat(bars) + '○'.repeat(5 - bars) + ` ${ms} ms`;
    this.quality.title = t('Kualitas gambar (otomatis, mengikuti koneksi) dan waktu respons');
  }

  setNotice(msg: string) {
    if (this.noticeEl.textContent === msg) return;
    this.noticeEl.textContent = msg;
    this.noticeEl.classList.toggle('hidden', !msg);
  }

  private paintMonitors() {
    const d = this.hello!;
    this.monitors.replaceChildren(...(d.displays.length < 2 ? [] : d.displays.map((s, i) =>
      h('button', {
        class: 'icon-btn' + (i === d.current ? ' on' : ''), title: t('Monitor {0} ({1}×{2})', i + 1, s.w, s.h),
        onclick: () => { this.releaseKeys(); this.send(DISPLAY, [i]); this.focus(); },
      }, String(i + 1)))));
  }

  // ---------- mouse ----------

  private mouse() {
    const c = this.canvas;
    const pos = (e: MouseEvent) => {
      const r = c.getBoundingClientRect();
      return { x: (e.clientX - r.left) / r.width, y: (e.clientY - r.top) / r.height };
    };
    let last = 0, timer = 0, next: { x: number; y: number } | null = null;
    const flush = () => {
      clearTimeout(timer);
      timer = 0;
      if (next) { this.input({ t: 'm', ...next }); next = null; last = performance.now(); }
    };
    c.addEventListener('pointermove', e => {
      next = pos(e);
      // At most one move per 8 ms; the newest position always gets through.
      if (performance.now() - last >= 8) flush();
      else if (!timer) timer = window.setTimeout(flush, 8);
    });
    const button = (e: PointerEvent, down: boolean) => {
      e.preventDefault();
      next = pos(e);
      flush();
      this.input({ t: 'b', b: e.button, d: down });
    };
    // Pointer events report only the first button; mouse events report each one.
    c.addEventListener('pointerdown', e => { this.focus(); try { c.setPointerCapture(e.pointerId); } catch { /* gone */ } });
    c.addEventListener('mousedown', e => button(e as PointerEvent, true));
    c.addEventListener('mouseup', e => button(e as PointerEvent, false));
    c.addEventListener('contextmenu', e => e.preventDefault());
    c.addEventListener('wheel', e => {
      e.preventDefault();
      // 100 px = one notch in Chromium; the host counts 120 per notch.
      const k = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? 800 : 1.2;
      flush();
      this.input({ t: 'w', x: e.deltaX * k, y: e.deltaY * k });
    }, { passive: false });
  }

  // ---------- keyboard ----------

  /** Ctrl and Cmd change places between a Mac and other systems, so Ctrl+C is
   *  "copy" on both sides. The right Ctrl key stays Ctrl. */
  private map(code: string): string {
    const mac = this.hello?.os === 'darwin', here = store.os === 'darwin';
    if (this.hello && mac !== here) {
      if (code === 'ControlLeft') return 'MetaLeft';
      if (code === 'MetaLeft' || (here && code === 'MetaRight')) return 'ControlLeft';
    }
    return code;
  }

  private key(code: string, down: boolean) {
    code = this.map(code);
    if (down) this.held.add(code); else this.held.delete(code);
    this.input({ t: 'k', c: code, d: down });
  }

  releaseKeys() { for (const c of [...this.held]) { this.held.delete(c); this.input({ t: 'k', c, d: false }); } }

  private keyboard() {
    const c = this.canvas;
    c.addEventListener('keydown', e => {
      if (!e.code) return;
      e.preventDefault();
      e.stopPropagation();
      this.key(e.code, true);
    });
    c.addEventListener('keyup', e => {
      if (!e.code) return;
      e.preventDefault();
      e.stopPropagation();
      this.key(e.code, false);
      // macOS sends no key-up for keys released while Cmd is down.
      if (store.os === 'darwin' && e.key === 'Meta') this.releaseKeys();
    });
    c.addEventListener('blur', () => this.releaseKeys());
  }

  /** Shortcuts Windows keeps for itself, so they cannot simply be typed. */
  private keysMenu(e: MouseEvent) {
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const mac = this.hello?.os === 'darwin';
    const combo = (label: string, ...codes: string[]) => ({
      label, action: () => {
        for (const k of codes) this.input({ t: 'k', c: k, d: true });
        for (const k of codes.reverse()) this.input({ t: 'k', c: k, d: false });
        this.focus();
      },
    });
    contextMenu(r.left, r.bottom + 2, mac ? [
      combo('Cmd+Tab', 'MetaLeft', 'Tab'),
      combo('Cmd+Space', 'MetaLeft', 'Space'),
      combo('Cmd+Q', 'MetaLeft', 'KeyQ'),
    ] : [
      combo('Win / Super', 'MetaLeft'),
      combo('Alt+Tab', 'AltLeft', 'Tab'),
      combo('Alt+F4', 'AltLeft', 'F4'),
      combo('Win+D', 'MetaLeft', 'KeyD'),
      combo('Win+E', 'MetaLeft', 'KeyE'),
      combo('Ctrl+Shift+Esc', 'ControlLeft', 'ShiftLeft', 'Escape'),
      combo('Print Screen', 'PrintScreen'),
    ]);
  }
}
