// Tabs, split panes, focus handling and keyboard shortcuts.
import { PickOpenFiles, PickFolder } from '../wailsjs/go/main/App';
import { showAbout } from './about';
import { companion, companionSettings, toggleCompanion } from './companion';
import { WindowIsFullscreen, WindowFullscreen, WindowUnfullscreen } from '../wailsjs/runtime/runtime';
import { icons } from './icons';
import { keyLabel, keyOf, matchKey } from './keys';
import { Pane } from './pane';
import { hooks, saveSettingsSoon, store } from './state';
import type { Sidebar } from './sidebar';
import { confirmDialog, h, isModalOpen, toast, errMsg } from './ui';
import { type DocumentBackup, rememberFile, fileKey, savingTargets } from './editor';
import { hasReadOnlyViewer } from './viewers';
import { LatexView } from './latexview';
import { DocumentBackupManager } from './documentbackup';
import { findFiles } from './findfiles';
import { showHost, watchHost } from './host';
import { t } from './i18n';

type Node = Leaf | Split;
interface Leaf { kind: 'leaf'; pane: Pane }
interface Split { kind: 'split'; dir: 'row' | 'col'; a: Node; b: Node; ratio: number }

class Tab {
  root: Node;
  active: Pane;
  el = h('div', { class: 'tab-content' });
  btn: HTMLDivElement;
  constructor(pane: Pane) {
    this.root = { kind: 'leaf', pane };
    this.active = pane;
    this.btn = h('div', { class: 'tab' });
  }
  panes(): Pane[] {
    const out: Pane[] = [];
    const walk = (n: Node): void => { n.kind === 'leaf' ? out.push(n.pane) : (walk(n.a), walk(n.b)); };
    walk(this.root);
    return out;
  }
}

export class Layout {
  private local = new Pane(false);
  private untitledCount = 0;
  private backup = new DocumentBackupManager(this.local, this);
  private tabs: Tab[] = [];
  private cur!: Tab;
  private tabBar = h('div', { class: 'tabs' });
  private area = h('div', { class: 'tab-area' });
  el: HTMLElement;
  private companionBtn = h('button', {
    class: 'ai-toggle companion-toggle',
    onclick: () => toggleCompanion(),
    oncontextmenu: (e: MouseEvent) => { e.preventDefault(); companionSettings(); },
  }, 'AI Companion');

  constructor(private sidebar: Sidebar) {
    this.local.local = true;
    this.local.sessionId = 'local';
    this.local.state = 'connected';
    this.local.title = t('Komputer ini');
    this.local.sb = { path: '/', follow: false };
    hooks.localPane = () => this.local;
    // Tooltips that name a shortcut are repainted when the keymap changes.
    const titles: (() => void)[] = [];
    const titled = <T extends HTMLElement>(el: T, title: () => string) => {
      titles.push(() => { el.title = title(); el.setAttribute('aria-label', el.title); });
      return el;
    };
    const btn = (icon: string, title: string, fn: () => void) =>
      h('button', { class: 'icon-btn', title, html: icon, onclick: fn });
    titled(this.companionBtn, () => t('AI Companion: saran kode di editor (seperti Copilot), diminta dengan {0}. Klik untuk aktifkan/matikan, klik kanan untuk memilih provider & model.', keyLabel('editor_suggest')));
    const hostBtn = btn(icons.monitor, '', () => showHost());
    hostBtn.classList.add('host-toggle');
    watchHost(hostBtn);
    this.el = h('div', { class: 'layout' },
      h('div', { class: 'topbar' },
        titled(btn(icons.sidebar, '', () => this.toggleSidebar()), () => t('Tampilkan/sembunyikan sidebar ({0})', keyLabel('toggle_sidebar'))),
        this.tabBar,
        titled(btn(icons.file, '', () => { void this.newDocument(); }), () => t('Dokumen baru') + ' (' + keyLabel('editor_new') + ')'),
        titled(btn(icons.plus, '', () => this.newTab()), () => t('Tab baru ({0})', keyLabel('new_tab'))),
        titled(btn(icons.splitV, '', () => this.split('row')), () => t('Split vertikal ({0})', keyLabel('split_vertical'))),
        titled(btn(icons.splitH, '', () => this.split('col')), () => t('Split horizontal ({0})', keyLabel('split_horizontal'))),
        hostBtn,
        btn(icons.settings, t('Program pendukung (cek & pasang), keymap, dan reset setting'), () => hooks.showSetup('')),
        btn(icons.info, t('Informasi: versi, fitur, bahasa, donasi, dan cek update'), () => showAbout()),
        this.companionBtn,
        titled(h('button', { class: 'ai-toggle', onclick: () => hooks.toggleAI() }, 'AI Sidebar'), () => t('AI Sidebar: asisten AI di samping terminal ({0})', keyLabel('toggle_ai')))),
      this.area);

    const paintTitles = () => titles.forEach(f => f());
    paintTitles();
    hooks.keysChanged = () => {
      paintTitles();
      for (const p of hooks.allPanes()) p.keysChanged();
      window.dispatchEvent(new Event('rt:keys'));
    };

    // Editor panes share the connection of the terminal they came from.
    const target = (p: Pane) => p.editorSrc ?? p;
    hooks.paneChanged = p => {
      this.renderTabs();
      this.backup.reportUnsaved();
      this.backup.schedule();
      if (p === this.cur?.active) {
        this.bindSidebar(p);
        hooks.paneFocused(target(p));
      }
    };
    hooks.openEditor = (src, path, asText) => this.openEditor(src, path, undefined, asText);
    hooks.newDocument = (text, name, language) => this.newDocument(text, name, language);
    hooks.openExplorer = dir => this.openExplorer(dir);
    hooks.localFolderShown = path => this.showLocalFolder(path);
    hooks.openDocuments = async () => {
      try {
        const paths = await PickOpenFiles() ?? [];
        for (const path of paths) await this.openEditor(this.local, path);
      } catch (error) {
        toast(errMsg(error), 'error');
      }
    };
    hooks.openFolder = async () => {
      try {
        const path = await PickFolder();
        if (path) await this.openExplorer(path);
      } catch (error) {
        toast(errMsg(error), 'error');
      }
    };
    hooks.saveAll = async () => {
      for (const pane of hooks.allPanes()) {
        if (pane.editor?.dirty) await pane.editor.save();
      }
    };
    hooks.editorSaved = editor => {
      this.backup.schedule(true);
      if (editor) LatexView.documentSaved(editor);
    };
    hooks.openAITerminal = (src, dir) => this.openAITerminal(src, dir);
    hooks.revealPane = p => {
      const tab = this.tabs.find(t => t.panes().includes(p));
      if (tab && tab !== this.cur) this.selectTab(tab);
    };
    hooks.closePane = p => this.closePane(p);
    hooks.toggleFullscreen = () => { void this.toggleFullscreen(); };
    hooks.focusPane = p => this.focusPane(p);
    hooks.activePane = () => this.cur?.active ?? null;
    hooks.latexView = () => {
      const view = this.cur?.active.editor;
      return view instanceof LatexView ? view : null;
    };
    hooks.allPanes = () => this.tabs.flatMap(t => t.panes());
    hooks.enterPressed = p => { if (p === this.cur?.active) this.sidebar.poke(); };

    const paintCompanion = () => {
      this.companionBtn.classList.toggle('on', companion.enabled);
      this.companionBtn.classList.toggle('busy', companion.status === 'thinking');
      this.companionBtn.classList.toggle('err', companion.status === 'error');
    };
    companion.onChange(paintCompanion);
    paintCompanion();

    window.addEventListener('keydown', e => this.onKey(e), true);
    window.addEventListener('wheel', e => this.onWheel(e), { capture: true, passive: false });
    this.newTab();
    window.addEventListener('focus', () => void this.cur.active.editor?.peekEditor?.().checkDisk());
    void this.backup.restore();
  }

  // ---------- tabs ----------
  newTab() {
    const tab = new Tab(new Pane());
    this.tabs.push(tab);
    this.area.append(tab.el);
    this.renderTree(tab);
    this.selectTab(tab);
  }

  private selectTab(tab: Tab) {
    for (const p of hooks.allPanes()) if (p !== tab.active) p.setFull(false);
    this.cur = tab;
    for (const t of this.tabs) t.el.classList.toggle('hidden', t !== tab);
    this.renderTabs();
    this.focusPane(tab.active);
  }

  /** Opens a file in an editor tab or focuses its existing pane. */
  async openEditor(src: Pane, path: string, recovery?: DocumentBackup, asText = false): Promise<Pane | null> {
    const key = fileKey(src.sessionId, path);
    const chooseViewer = src.local && hasReadOnlyViewer(path);
    for (const t of this.tabs) {
      const ed = t.panes().find(p => {
        const view = p.editor;
        if (!view || fileKey(view.sessionId, view.path) !== key) return false;
        const editor = view.peekEditor?.();
        return !editor?.untitled && (!chooseViewer || Boolean(editor) === (asText || Boolean(recovery)));
      });
      if (ed) {
        this.focusPane(ed);
        if (src.local && !this.backup.restoring) rememberFile(path);
        return ed;
      }
    }
    if (savingTargets.has(key)) {
      toast(t('File ini sedang disimpan.'));
      return null;
    }
    const pane = new Pane(false);
    const tab = new Tab(pane);
    const i = this.tabs.indexOf(this.cur);
    this.tabs.splice(i + 1, 0, tab);
    this.area.append(tab.el);
    this.renderTree(tab);
    this.selectTab(tab);
    if (!(await pane.openEditor(src, path, undefined, recovery, asText))) {
      if (this.tabs.includes(tab) && tab.panes().includes(pane)) this.closeTab(tab, true);
      return null;
    }
    if (src.local && recovery) this.backup.removePending(key);
    if (src.local && !this.backup.restoring) rememberFile(path);
    this.backup.schedule(true);
    return pane;
  }

  private documentPane(): Pane {
    if (this.cur.active.state === 'picker' && this.cur.root.kind === 'leaf') return this.cur.active;
    this.newTab();
    return this.cur.active;
  }

  async newDocument(text = '', name?: string, language?: string): Promise<Pane> {
    const pane = this.documentPane();
    let title = name;
    while (!title || hooks.allPanes().some(p => p.editor?.peekEditor?.().untitled && p.editor.fileName === title)) {
      this.untitledCount++;
      title = t('Tanpa judul {0}', this.untitledCount);
    }
    if (!await pane.openEditor(this.local, title, { text, language })) {
      if (hooks.allPanes().includes(pane)) pane.showPicker();
      throw new Error(t('Tidak bisa membuka {0}: {1}', title, ''));
    }
    this.backup.schedule(true);
    return pane;
  }

  async openExplorer(dir = ''): Promise<Pane> {
    const existing = hooks.allPanes().find(p => p.explorer?.path === dir);
    if (existing) {
      this.focusPane(existing);
      return existing;
    }
    const pane = this.cur.active.state === 'picker' ? this.cur.active : this.documentPane();
    await pane.openExplorer(dir);
    return pane;
  }

  /** New tab next to the current one with an extra terminal to src's server. */
  async openAITerminal(src: Pane, dir: string): Promise<Pane> {
    const pane = new Pane(false);
    const tab = new Tab(pane);
    const i = this.tabs.indexOf(this.cur);
    this.tabs.splice(i + 1, 0, tab);
    this.area.append(tab.el);
    this.renderTree(tab);
    this.selectTab(tab);
    try {
      await pane.startSibling(src, dir);
    } catch (e) {
      this.closeTab(tab, true);
      throw e;
    }
    this.renderTabs();
    return pane;
  }

  /** Closing by hand (× / middle click / shortcut) asks first; Enter = Yes. */
  private async askCloseTab(tab: Tab) {
    if (tab.panes().every(p => ['picker', 'editor', 'explorer'].includes(p.state))) return true;
    return confirmDialog(t('Tutup tab'), t('Tutup tab "{0}"?', tab.active.title), t('Ya'));
  }

  private async closeTab(tab: Tab, force = false, ask = false) {
    if (ask && !(await this.askCloseTab(tab))) return;
    if (!force) {
      for (const p of tab.panes()) {
        if (!(await p.canClose())) return;
      }
    }
    const i = this.tabs.indexOf(tab);
    if (i < 0) return;
    tab.panes().forEach(p => p.dispose());
    tab.el.remove();
    this.tabs.splice(i, 1);
    this.backup.schedule(true);
    this.backup.reportUnsaved();
    if (this.tabs.length === 0) { this.newTab(); return; }
    if (tab === this.cur) this.selectTab(this.tabs[Math.min(i, this.tabs.length - 1)]);
    else this.renderTabs();
  }

  private renderTabs() {
    this.tabBar.innerHTML = '';
    for (const tb of this.tabs) {
      const panes = tb.panes();
      const p = tb.active;
      const dot = h('span', { class: 'dot st-' + p.state });
      const label = h('span', { class: 'tab-label', title: p.editor?.path ?? '' }, p.title + (panes.length > 1 ? ` (${panes.length})` : ''));
      const close = h('span', { class: 'tab-close', html: icons.x, title: t('Tutup tab') });
      close.addEventListener('click', e => { e.stopPropagation(); this.closeTab(tb, false, true); });
      tb.btn.className = 'tab' + (tb === this.cur ? ' active' : '');
      tb.btn.replaceChildren(dot, label, close);
      tb.btn.onmousedown = e => { if (e.button === 1) { e.preventDefault(); this.closeTab(tb, false, true); } };
      tb.btn.onclick = () => this.selectTab(tb);
      this.tabBar.append(tb.btn);
    }
  }

  // ---------- splits ----------
  split(dir: 'row' | 'col') {
    const tab = this.cur;
    const target = tab.active;
    const pane = new Pane();
    const replace = (n: Node): Node => {
      if (n.kind === 'leaf') return n.pane === target ? { kind: 'split', dir, a: n, b: { kind: 'leaf', pane }, ratio: 0.5 } : n;
      return { ...n, a: replace(n.a), b: replace(n.b) };
    };
    tab.root = replace(tab.root);
    this.renderTree(tab);
    this.focusPane(pane);
  }

  async closePane(p: Pane, confirmTab = false) {
    const tab = this.tabs.find(t => t.panes().includes(p));
    if (!tab) return;
    if (tab.root.kind === 'leaf') {
      // The last pane closes the whole tab: ask first when done by shortcut
      // (an empty server picker closes straight away).
      this.closeTab(tab, false, confirmTab);
      return;
    }
    if (confirmTab && !['picker', 'editor', 'explorer'].includes(p.state) &&
      !(await confirmDialog(t('Tutup split'), t('Tutup panel split "{0}"?', p.title), t('Ya')))) return;
    if (!(await p.canClose())) return;
    let sibling: Node | null = null;
    const remove = (n: Node): Node => {
      if (n.kind === 'leaf') return n;
      if (n.a.kind === 'leaf' && n.a.pane === p) { sibling = n.b; return n.b; }
      if (n.b.kind === 'leaf' && n.b.pane === p) { sibling = n.a; return n.a; }
      return { ...n, a: remove(n.a), b: remove(n.b) };
    };
    tab.root = remove(tab.root);
    p.dispose();
    this.backup.reportUnsaved();
    this.backup.schedule(true);
    this.renderTree(tab);
    if (tab.active === p) {
      const first = (n: Node): Pane => n.kind === 'leaf' ? n.pane : first(n.a);
      tab.active = first(sibling ?? tab.root);
    }
    if (tab === this.cur) this.focusPane(tab.active);
    this.renderTabs();
  }

  private renderTree(tab: Tab) {
    const build = (n: Node): HTMLElement => {
      if (n.kind === 'leaf') { n.pane.el.style.flex = ''; return n.pane.el; }
      const a = build(n.a), b = build(n.b);
      const box = h('div', { class: 'split ' + n.dir });
      const gutter = h('div', { class: 'gutter ' + n.dir });
      const apply = () => {
        a.style.flex = `${n.ratio} 1 0`;
        b.style.flex = `${1 - n.ratio} 1 0`;
      };
      apply();
      gutter.addEventListener('mousedown', e => {
        e.preventDefault();
        const rect = box.getBoundingClientRect();
        const move = (ev: MouseEvent) => {
          const r = n.dir === 'row' ? (ev.clientX - rect.left) / rect.width : (ev.clientY - rect.top) / rect.height;
          n.ratio = Math.min(0.9, Math.max(0.1, r));
          apply();
        };
        const up = () => { window.removeEventListener('mousemove', move); window.removeEventListener('mouseup', up); document.body.classList.remove('resizing'); };
        document.body.classList.add('resizing');
        window.addEventListener('mousemove', move);
        window.addEventListener('mouseup', up);
      });
      box.append(a, gutter, b);
      return box;
    };
    tab.el.replaceChildren(build(tab.root));
    tab.el.classList.toggle('multi', tab.root.kind === 'split');
    tab.panes().forEach(p => p.refit());
  }

  private bindSidebar(p: Pane) {
    const source = p.editorSrc ?? (p.sidebarLocal ? this.local : p);
    if (p.explorer) this.sidebar.bind(source, p.explorer.folder, true);
    else this.sidebar.bind(source, this.documentFolder(p));
  }

  private showLocalFolder(path: string) {
    const explorer = this.cur?.active.explorer;
    if (!explorer) return;
    if (explorer.path === path) explorer.refresh();
    else void explorer.navigate(path);
  }

  private documentFolder(p: Pane): string | undefined {
    if (p.editorSrc !== this.local || !p.editor || p.editor.peekEditor?.().untitled) return undefined;
    return p.editor.path.slice(0, p.editor.path.lastIndexOf('/')) || '/';
  }

  focusPane(p: Pane) {
    const tab = this.tabs.find(t => t.panes().includes(p));
    if (!tab) return;
    tab.active = p;
    if (tab !== this.cur) { this.selectTab(tab); return; }
    tab.panes().forEach(x => x.el.classList.toggle('active', x === p));
    this.renderTabs();
    this.bindSidebar(p);
    hooks.paneFocused(p.editorSrc ?? p);
    p.focus();
  }

  private focusDir(dx: number, dy: number) {
    const from = this.cur.active.el.getBoundingClientRect();
    const cx = from.left + from.width / 2, cy = from.top + from.height / 2;
    let best: Pane | null = null, bestD = Infinity;
    for (const p of this.cur.panes()) {
      if (p === this.cur.active) continue;
      const r = p.el.getBoundingClientRect();
      const ok = dx > 0 ? r.left >= from.right - 2 : dx < 0 ? r.right <= from.left + 2 :
        dy > 0 ? r.top >= from.bottom - 2 : r.bottom <= from.top + 2;
      if (!ok) continue;
      const d = Math.hypot(r.left + r.width / 2 - cx, r.top + r.height / 2 - cy);
      if (d < bestD) { bestD = d; best = p; }
    }
    if (best) this.focusPane(best);
  }

  toggleSidebar() {
    store.settings.sidebarVisible = !store.settings.sidebarVisible;
    this.sidebar.applyVisibility();
    saveSettingsSoon();
    setTimeout(() => this.cur.panes().forEach(p => p.refit()), 0);
  }

  // ---------- keyboard ----------
  private onKey(e: KeyboardEvent) {
    if (isModalOpen()) return;
    const is = (name: string) => matchKey(e, keyOf(name));
    let handled = true;
    const p = this.cur.active;
    const documentKeys = p.editor || p.state === 'picker' || p.state === 'explorer';
    // A remote desktop gets every key except the few that lead back out of it.
    if (p.desk?.el.contains(e.target as globalThis.Node) &&
      !['new_tab', 'close_pane', 'toggle_sidebar', 'toggle_ai', 'fullscreen'].some(is)) return;
    // These need the rest of the window.
    if (p.full && !is('fullscreen') && ['new_tab', 'toggle_sidebar', 'toggle_ai'].some(is)) {
      p.setFull(false);
      if (is('toggle_sidebar') && store.settings.sidebarVisible) { e.preventDefault(); e.stopPropagation(); return; }
    }
    if (is('new_tab')) this.newTab();
    else if (is('split_vertical')) this.split('row');
    else if (is('split_horizontal')) this.split('col');
    else if (is('close_pane')) this.closePane(p, true);
    else if (is('next_tab')) this.cycleTab(1);
    else if (is('prev_tab')) this.cycleTab(-1);
    else if (is('focus_left')) this.focusDir(-1, 0);
    else if (is('focus_right')) this.focusDir(1, 0);
    else if (is('focus_up')) this.focusDir(0, -1);
    else if (is('focus_down')) this.focusDir(0, 1);
    else if (is('toggle_sidebar')) this.toggleSidebar();
    else if (is('copy')) p.copySelection();
    else if (is('paste')) p.paste();
    else if (is('fullscreen')) this.toggleFullscreen();
    else if (is('toggle_ai')) hooks.toggleAI();
    else if (p.editor && is('editor_save')) p.editor.save();
    else if (p.state === 'picker' && ['server_new', 'server_edit', 'server_delete'].some(is)) return;
    else if (documentKeys && is('editor_new')) void this.newDocument();
    else if (documentKeys && is('editor_open')) void hooks.openDocuments();
    else if (documentKeys && is('editor_save_all')) void hooks.saveAll();
    else if (p.editor && is('editor_save_as')) void p.editor.codeEditor?.().saveAs();
    else if (documentKeys && is('find_in_files')) void findFiles(p.editor?.peekEditor?.());
    else if (p.editor && is('editor_bookmark')) p.editor.codeEditor?.().bookmark('toggle');
    else if (p.editor && is('editor_bookmark_next')) p.editor.codeEditor?.().bookmark('next');
    else if (p.editor && is('editor_bookmark_prev')) p.editor.codeEditor?.().bookmark('prev');
    else if (is('zoom_reset')) this.setFontSize(14);
    else if ([1, 2, 3, 4, 5, 6, 7, 8, 9].some(n => is('tab_' + n))) {
      const t = this.tabs[[1, 2, 3, 4, 5, 6, 7, 8, 9].find(n => is('tab_' + n))! - 1];
      if (t) this.selectTab(t);
    }
    else handled = false;
    if (handled) { e.preventDefault(); e.stopPropagation(); }
  }

  private cycleTab(d: number) {
    const i = this.tabs.indexOf(this.cur);
    this.selectTab(this.tabs[(i + d + this.tabs.length) % this.tabs.length]);
  }

  private async toggleFullscreen() {
    const p = this.cur.active;
    if (p.desk) { // also decides how the next connection starts
      p.setFull(!p.full);
      localStorage.setItem('desk-full', p.full ? '1' : '0');
      return;
    }
    if (await WindowIsFullscreen()) WindowUnfullscreen(); else WindowFullscreen();
  }

  private onWheel(e: WheelEvent) {
    if (!e.ctrlKey || this.cur.active.desk?.el.contains(e.target as globalThis.Node)) return;
    e.preventDefault();
    e.stopPropagation();
    this.setFontSize(store.settings.fontSize + (e.deltaY < 0 ? 1 : -1));
  }

  private setFontSize(size: number) {
    size = Math.max(8, Math.min(32, size));
    store.settings.fontSize = size;
    for (const p of hooks.allPanes()) p.setFont(store.settings.fontFamily, size);
    saveSettingsSoon();
  }
}
