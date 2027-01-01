// Windows Explorer-like browser for local files (the special "local" session).
import './explorer.css';
import {
  CreateFile, ListDir, LocalPath, LocalPlaces, Mkdir, PickFolder, Remove, Rename,
} from '../wailsjs/go/main/App';
import { ClipboardSetText } from '../wailsjs/runtime/runtime';
import { extOf } from './viewers';
import { localFileMenu, nativeLocalPath, openLocalFile } from './localopen';
import { fileIcon, loadIcons } from './fileicons';
import { icons } from './icons';
import { joinPath as join, parentPath as parent } from './sidebar';
import type { Pane } from './pane';
import { hooks, store } from './state';
import { t } from './i18n';
import type { ExplorerText } from './i18n-en-explorer';
import { keyOf, matchKey } from './keys';
import {
  closeMenu, confirmDialog, contextMenu, errMsg, fmtDate, fmtSize, h, isModalOpen, promptText, toast, type MenuItem,
} from './ui';

interface Entry { name: string; size: number; modTime: number; isDir: boolean; isLink: boolean }
interface Place { id: string; name: string; path: string }
type SortKey = 'name' | 'modified' | 'type' | 'size';
type HistoryOp = 'push' | 'back' | 'forward' | 'none';

const ROW_H = 26;
const OVERSCAN = 8;
const names = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true });
const byName = (a: Entry, b: Entry) => names.compare(a.name, b.name);
let nextListId = 0;

// Explorer-only strings must exist in the split English dictionary.
const explorerText = (key: ExplorerText, ...args: (string | number)[]) => t(key, ...args);


function isEntry(value: unknown): value is Entry {
  return typeof value === 'object' && value !== null &&
    'name' in value && typeof value.name === 'string' &&
    'size' in value && typeof value.size === 'number' &&
    'modTime' in value && typeof value.modTime === 'number' &&
    'isDir' in value && typeof value.isDir === 'boolean' &&
    'isLink' in value && typeof value.isLink === 'boolean';
}

function isPlace(value: unknown): value is Place {
  return typeof value === 'object' && value !== null &&
    'id' in value && typeof value.id === 'string' &&
    'name' in value && typeof value.name === 'string' &&
    'path' in value && typeof value.path === 'string';
}

export class ExplorerView {
  el: HTMLElement;
  path: string;
  private onChange: () => void;
  private placesEl: HTMLElement;
  private crumbEl: HTMLElement;
  private pathInput: HTMLInputElement;
  private filterInput: HTMLInputElement;
  private list: HTMLElement;
  private listId = 'ex-list-' + ++nextListId;
  private menu: HTMLElement | null = null;
  private head: HTMLElement;
  private status: HTMLElement;
  private backBtn: HTMLButtonElement;
  private forwardBtn: HTMLButtonElement;
  private upBtn: HTMLButtonElement;
  private newFileBtn: HTMLButtonElement;
  private newFolderBtn: HTMLButtonElement;
  private entries: Entry[] = [];
  private visible: Entry[] = [];
  private selected = new Set<string>();
  private anchor = -1;
  private rangeAnchor = -1;
  private sortKey: SortKey = 'name';
  private sortAsc = true;
  private showHidden = localStorage.getItem('explorer-hidden') !== '0';
  private filter = '';
  private history: string[];
  private historyAt = 0;
  private loadSeq = 0;
  private menuSeq = 0;
  private placesSeq = 0;
  private loadError = '';
  private loading = false;
  private disposed = false;
  private ro: ResizeObserver;
  private typeBuffer = '';
  private typeTimer = 0;

  constructor(opts: { pane: Pane; startDir: string; onChange: () => void }) {
    this.onChange = opts.onChange;
    this.path = opts.startDir || '/';
    this.history = [this.path];

    const tb = (icon: string, label: string, fn: () => void) =>
      h('button', { class: 'icon-btn', type: 'button', title: label, 'aria-label': label, html: icon, onclick: fn });
    this.backBtn = tb('←', explorerText('Kembali'), () => this.goHistory(-1));
    this.forwardBtn = tb('→', explorerText('Maju'), () => this.goHistory(1));
    this.upBtn = tb(icons.up, t('Naik satu folder'), () => this.goUp());
    const refreshBtn = tb(icons.refresh, t('Muat ulang daftar'), () => this.refresh());
    this.crumbEl = h('div', {
      class: 'ex-crumbs', role: 'navigation', tabindex: '0', 'aria-label': explorerText('Path folder'),
    });
    this.crumbEl.addEventListener('click', e => { if (e.target === this.crumbEl) this.editPath(); });
    this.crumbEl.addEventListener('keydown', e => {
      if (e.target === this.crumbEl && (e.key === 'Enter' || e.key === 'F2')) { e.preventDefault(); e.stopPropagation(); this.editPath(); }
    });
    this.pathInput = h('input', {
      class: 'ex-path hidden', type: 'text', spellcheck: 'false', 'aria-label': explorerText('Path folder'),
    });
    this.pathInput.addEventListener('keydown', e => this.pathKey(e));
    this.pathInput.addEventListener('blur', () => this.showCrumbs());
    const nav = h('div', { class: 'ex-toolbar' },
      this.backBtn, this.forwardBtn, this.upBtn, refreshBtn,
      h('div', { class: 'ex-path-wrap' }, this.crumbEl, this.pathInput));

    this.filterInput = h('input', {
      class: 'ex-filter', type: 'search', placeholder: explorerText('Filter folder ini'), 'aria-label': explorerText('Filter folder ini'),
      spellcheck: 'false',
    });
    this.filterInput.addEventListener('input', () => {
      this.filter = this.filterInput.value.trim().toLocaleLowerCase();
      this.selected.clear();
      this.anchor = -1;
      this.rangeAnchor = -1;
      this.list.scrollTop = 0;
      this.updateVisible();
    });
    const textBtn = (icon: string, label: string, fn: () => void) =>
      h('button', { class: 'btn small ex-action', type: 'button', title: label, 'aria-label': label, onclick: fn },
        h('span', { class: 'ex-action-icon', html: icon }), h('span', {}, label));
    this.newFileBtn = textBtn(icons.filePlus, t('File baru'), () => this.newFile());
    this.newFolderBtn = textBtn(icons.folderPlus, t('Folder baru'), () => this.newFolder());
    const pickBtn = textBtn(icons.folder, explorerText('Buka folder…'), () => this.pickFolder());
    const actions = h('div', { class: 'ex-actions' }, this.filterInput, this.newFileBtn, this.newFolderBtn, pickBtn);

    this.placesEl = h('nav', { class: 'ex-places', 'aria-label': explorerText('Lokasi') });
    this.head = h('div', { class: 'ex-head', role: 'row' });
    this.list = h('div', {
      class: 'ex-list', tabindex: '0', role: 'listbox', 'aria-label': explorerText('File dan folder'), 'aria-multiselectable': 'true',
    });
    this.list.addEventListener('scroll', () => this.renderRows());
    this.list.addEventListener('keydown', e => this.onKey(e));
    this.list.addEventListener('mousedown', e => {
      if (e.target === this.list && e.button === 0) {
        this.selected.clear();
        this.anchor = -1;
        this.rangeAnchor = -1;
        this.paintSelection();
      }
    });
    this.list.addEventListener('contextmenu', e => {
      if (!(e.target as Element | null)?.closest?.('.ex-row')) {
        e.preventDefault();
        this.selected.clear();
        this.anchor = -1;
        this.rangeAnchor = -1;
        this.paintSelection();
        this.blankMenu(e.clientX, e.clientY);
      }
    });
    this.status = h('div', { class: 'ex-status', role: 'status', 'aria-live': 'polite' });
    const main = h('section', { class: 'ex-main' }, nav, actions, this.head, this.list, this.status);
    this.el = h('div', { class: 'explorer' }, this.placesEl, main);
    // The layout can reserve Alt+Left/Right in window capture.
    this.el.addEventListener('keydown', e => {
      if (isModalOpen()) return;
      if (e.ctrlKey && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'l') {
        e.preventDefault();
        e.stopPropagation();
        this.editPath();
      } else if (e.altKey && !e.ctrlKey && !e.shiftKey && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
        e.preventDefault();
        e.stopPropagation();
        this.goHistory(e.key === 'ArrowLeft' ? -1 : 1);
      }
    }, true);
    // Mouse buttons 3/4 provide the same history navigation.
    this.el.addEventListener('auxclick', e => {
      if (e.button !== 3 && e.button !== 4) return;
      e.preventDefault();
      e.stopPropagation();
      this.goHistory(e.button === 3 ? -1 : 1);
    });
    this.ro = new ResizeObserver(() => {
      this.el.classList.toggle('narrow', this.el.clientWidth < 640);
      this.renderRows();
    });
    this.ro.observe(this.el);
    this.renderHead();
    this.renderCrumbs();
    this.updateButtons();
    this.updateVisible();
    void this.loadPlaces();
  }

  get title(): string {
    if (this.path === '/') return explorerText('Komputer ini');
    return this.path.replace(/\/+$/, '').split('/').pop() || this.path;
  }

  async load(): Promise<void> {
    await this.loadPath(this.path, 'none');
  }

  async navigate(path: string): Promise<boolean> {
    return this.loadPath(path || '/', 'push');
  }

  focus(): void { this.list.focus(); }

  refresh(): void { void this.loadPath(this.path, 'none'); }

  dispose(): void {
    this.disposed = true;
    this.loadSeq++;
    this.placesSeq++;
    clearTimeout(this.typeTimer);
    this.ro.disconnect();
    if (this.menu?.isConnected) closeMenu();
    this.el.remove();
  }

  private get computer(): boolean { return store.os === 'windows' && this.path === '/'; }

  private async loadPlaces() {
    const seq = ++this.placesSeq;
    try {
      const places: unknown = await LocalPlaces();
      if (this.disposed || seq !== this.placesSeq || !Array.isArray(places)) return;
      const labels = new Map([
        ['home', explorerText('Beranda')], ['desktop', explorerText('Desktop')], ['documents', explorerText('Dokumen')],
        ['downloads', explorerText('Unduhan')], ['pictures', explorerText('Gambar')],
      ]);
      this.placesEl.replaceChildren(h('div', { class: 'ex-places-title' }, explorerText('Komputer ini')),
        ...places.filter(isPlace).map(p => {
          const label = labels.get(p.id) ?? p.name;
          const btn = h('button', {
            class: 'ex-place' + (this.samePath(p.path, this.path) ? ' on' : ''), type: 'button', title: this.nativePath(p.path),
          }, h('span', { class: 'ex-place-icon', html: p.id === 'drive' ? icons.monitor : icons.folder }), h('span', {}, label));
          btn.addEventListener('click', () => { void this.navigate(p.path); });
          btn.dataset.path = p.path;
          return btn;
        }));
    } catch { /* places are optional; navigation still works */ }
  }

  private samePath(a: string, b: string): boolean {
    const norm = (p: string) => p.replace(/\/+$/, '').toLocaleLowerCase() || '/';
    return store.os === 'windows' ? norm(a) === norm(b) : a.replace(/\/+$/, '') === b.replace(/\/+$/, '');
  }

  private async loadPath(target: string, historyOp: HistoryOp): Promise<boolean> {
    if (this.disposed) return false;
    const seq = ++this.loadSeq;
    const scrollTop = this.list.scrollTop;
    this.loading = true;
    this.list.setAttribute('aria-busy', 'true');
    let nextPath = target;
    let entries: Entry[] = [];
    let error = '';
    try {
      const res: unknown = await ListDir('local', target);
      if (typeof res !== 'object' || res === null || !('path' in res) || typeof res.path !== 'string' ||
          !('entries' in res) || !Array.isArray(res.entries) || !res.entries.every(isEntry)) {
        throw new Error(explorerText('Daftar file tidak valid.'));
      }
      nextPath = res.path || target;
      entries = res.entries;
    } catch (e) {
      error = t('Gagal membuka folder: ') + errMsg(e);
    }
    if (seq !== this.loadSeq || this.disposed) return false;
    this.loading = false;
    this.list.setAttribute('aria-busy', 'false');
    const changed = !this.samePath(nextPath, this.path);
    this.path = nextPath;
    this.loadError = error;
    if (changed || error) {
      this.selected.clear();
      this.anchor = -1;
      this.rangeAnchor = -1;
      this.filter = '';
      this.filterInput.value = '';
    } else {
      this.selected = new Set(entries.filter(e => this.selected.has(e.name)).map(e => e.name));
    }
    this.anchor = this.rangeAnchor = -1;
    if (historyOp === 'push' && changed) {
      this.history = this.history.slice(0, this.historyAt + 1);
      this.history.push(nextPath);
      this.historyAt++;
    } else if (historyOp === 'back') this.historyAt--;
    else if (historyOp === 'forward') this.historyAt++;
    this.history[this.historyAt] = nextPath;
    this.entries = entries;
    this.sortEntries();
    this.renderCrumbs();
    this.updateButtons();
    this.list.scrollTop = changed ? 0 : scrollTop;
    this.updateVisible();
    this.markPlace();
    if (changed || historyOp !== 'none') this.onChange();
    void loadIcons(entries).then(() => {
      if (seq === this.loadSeq && !this.disposed) this.renderRows();
    }).catch(() => { /* fallback icons are already visible */ });
    return !error;
  }

  private goHistory(d: number) {
    const at = this.historyAt + d;
    const target = this.history[at];
    if (target === undefined) return;
    void this.loadPath(target, d < 0 ? 'back' : 'forward');
  }

  private goUp() {
    if (this.path !== '/') void this.navigate(parent(this.path));
  }

  private updateButtons() {
    this.backBtn.disabled = this.historyAt <= 0;
    this.forwardBtn.disabled = this.historyAt >= this.history.length - 1;
    this.upBtn.disabled = this.path === '/';
    this.newFileBtn.disabled = this.computer || !!this.loadError;
    this.newFolderBtn.disabled = this.computer || !!this.loadError;
  }

  private markPlace() {
    for (const btn of this.placesEl.querySelectorAll<HTMLButtonElement>('.ex-place')) {
      btn.classList.toggle('on', btn.dataset.path ? this.samePath(btn.dataset.path, this.path) : false);
    }
  }

  private nativePath(path: string): string {
    return nativeLocalPath(path);
  }

  private renderCrumbs() {
    const parts: { label: string; path: string }[] = [];
    parts.push({ label: store.os === 'windows' ? explorerText('Komputer ini') : '/', path: '/' });
    if (this.path !== '/') {
      let at = '';
      for (const part of this.path.split('/').filter(Boolean)) {
        at += '/' + part;
        parts.push({ label: store.os === 'windows' && /^[a-zA-Z]:$/.test(part) ? part + '\\' : part, path: at });
      }
    }
    const nodes: HTMLElement[] = [];
    parts.forEach((p, i) => {
      if (i) nodes.push(h('span', { class: 'ex-crumb-sep' }, store.os === 'windows' ? '›' : '/'));
      const btn = h('button', { class: 'ex-crumb', type: 'button', title: this.nativePath(p.path) }, p.label);
      btn.addEventListener('click', e => {
        e.stopPropagation();
        if (i === parts.length - 1) this.editPath();
        else void this.navigate(p.path);
      });
      nodes.push(btn);
    });
    this.crumbEl.replaceChildren(...nodes);
    this.pathInput.value = this.nativePath(this.path);
  }

  private editPath() {
    this.pathInput.value = this.nativePath(this.path);
    this.crumbEl.classList.add('hidden');
    this.pathInput.classList.remove('hidden');
    this.pathInput.focus();
    this.pathInput.select();
  }

  private showCrumbs() {
    this.pathInput.classList.add('hidden');
    this.crumbEl.classList.remove('hidden');
  }

  private async pathKey(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      this.pathInput.value = this.nativePath(this.path);
      this.showCrumbs();
      this.list.focus();
      return;
    }
    if (e.key !== 'Enter') return;
    e.preventDefault();
    e.stopPropagation();
    let path = this.pathInput.value;
    const seq = this.loadSeq;
    try {
      if (store.os === 'windows' && path && !path.startsWith('/')) {
        const converted: unknown = await LocalPath(path);
        if (typeof converted !== 'string' || !converted.startsWith('/')) throw new Error(explorerText('Path folder tidak valid.'));
        path = converted;
      }
      if (this.disposed || seq !== this.loadSeq) return;
      this.showCrumbs();
      this.list.focus();
      await this.navigate(path || '/');
    } catch (err) {
      if (!this.disposed && seq === this.loadSeq) toast(t('Gagal membuka folder: ') + errMsg(err), 'error');
    }
  }

  private typeOf(e: Entry): string {
    if (e.isDir) return this.computer ? explorerText('Drive') : explorerText('Folder file');
    const ext = extOf(e.name);
    return ext ? explorerText('{0} File', ext.toUpperCase()) : explorerText('File');
  }

  private sortEntries() {
    const dir = this.sortAsc ? 1 : -1;
    this.entries.sort((a, b) => {
      if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
      let r: number;
      if (this.sortKey === 'modified') r = (a.modTime - b.modTime) || byName(a, b);
      else if (this.sortKey === 'size') r = (a.size - b.size) || byName(a, b);
      else if (this.sortKey === 'type') r = this.typeOf(a).localeCompare(this.typeOf(b)) || byName(a, b);
      else r = byName(a, b);
      return r * dir;
    });
  }

  private setSort(key: SortKey) {
    if (this.sortKey === key) this.sortAsc = !this.sortAsc;
    else { this.sortKey = key; this.sortAsc = key === 'name' || key === 'type'; }
    this.sortEntries();
    this.anchor = -1;
    this.rangeAnchor = -1;
    this.renderHead();
    this.updateVisible();
  }

  private renderHead() {
    const col = (key: SortKey, label: string) => {
      const on = this.sortKey === key;
      return h('button', {
        class: 'ex-col ex-' + key + (on ? ' on' : ''), type: 'button', title: t('Klik untuk mengurutkan (naik/turun)'),
        onclick: () => this.setSort(key),
      }, label + (on ? (this.sortAsc ? ' ▲' : ' ▼') : ''));
    };
    this.head.replaceChildren(
      col('name', t('Nama')), col('modified', t('Waktu')), col('type', explorerText('Jenis')), col('size', explorerText('Ukuran')));
  }

  private updateVisible() {
    this.visible = this.entries.filter(e =>
      (this.showHidden || !e.name.startsWith('.')) && (!this.filter || e.name.toLocaleLowerCase().includes(this.filter)));
    this.renderRows();
    this.renderStatus();
  }

  private renderRows() {
    if (this.disposed) return;
    this.list.removeAttribute('aria-activedescendant');
    if (this.loadError) {
      const retry = h('button', { class: 'btn small', type: 'button', onclick: () => this.refresh() }, t('Coba lagi'));
      this.list.replaceChildren(h('div', { class: 'ex-empty ex-error', role: 'alert' },
        h('div', {}, this.loadError), retry));
      return;
    }
    if (!this.visible.length) {
      this.list.replaceChildren(h('div', { class: 'ex-empty' },
        this.filter ? t('Tidak ada yang cocok.') : explorerText('Folder ini kosong.')));
      return;
    }
    const first = Math.max(0, Math.floor(this.list.scrollTop / ROW_H) - OVERSCAN);
    const last = Math.min(this.visible.length, Math.ceil((this.list.scrollTop + this.list.clientHeight) / ROW_H) + OVERSCAN);
    const spacer = h('div', { class: 'ex-spacer', style: `height:${this.visible.length * ROW_H}px` });
    const frag = document.createDocumentFragment();
    frag.append(spacer);
    for (let i = first; i < last; i++) {
      const entry = this.visible[i];
      if (entry) frag.append(this.row(entry, i));
    }
    this.list.replaceChildren(frag);
    this.updateActiveRow();
  }

  private updateActiveRow() {
    const id = `${this.listId}-${this.anchor}`;
    if (this.list.querySelector('#' + id)) this.list.setAttribute('aria-activedescendant', id);
    else this.list.removeAttribute('aria-activedescendant');
  }

  private paintSelection() {
    for (const row of this.list.querySelectorAll<HTMLElement>('.ex-row')) {
      const entry = this.visible[Number(row.dataset.index)];
      const selected = !!entry && this.selected.has(entry.name);
      row.classList.toggle('sel', selected);
      row.setAttribute('aria-selected', selected ? 'true' : 'false');
    }
    this.updateActiveRow();
    this.renderStatus();
  }

  private row(e: Entry, i: number): HTMLElement {
    const row = h('div', {
      class: 'ex-row' + (e.isDir ? ' dir' : '') + (e.name.startsWith('.') ? ' hiddenfile' : '') +
        (this.selected.has(e.name) ? ' sel' : ''),
      id: `${this.listId}-${i}`, role: 'option', 'aria-selected': String(this.selected.has(e.name)),
      'aria-posinset': i + 1, 'aria-setsize': this.visible.length,
      'data-index': i,
      style: `transform:translateY(${i * ROW_H}px)`, title: `${e.name}\n${fmtDate(e.modTime)}${e.isDir ? '' : '  ' + fmtSize(e.size)}`,
    },
      h('div', { class: 'ex-cell ex-name' }, h('span', { class: 'ex-icon' }, fileIcon(e.name, e.isDir)),
        h('span', { class: 'ex-name-text' }, e.name + (e.isLink ? ' →' : ''))),
      h('div', { class: 'ex-cell ex-modified' }, fmtDate(e.modTime)),
      h('div', { class: 'ex-cell ex-type' }, this.typeOf(e)),
      h('div', { class: 'ex-cell ex-size' }, e.isDir ? '' : fmtSize(e.size)));
    row.addEventListener('mousedown', ev => this.clickRow(ev, i));
    row.addEventListener('dblclick', () => this.open(e));
    row.addEventListener('contextmenu', ev => {
      ev.preventDefault();
      if (!this.selected.has(e.name)) { this.selected = new Set([e.name]); this.anchor = i; this.rangeAnchor = i; }
      this.paintSelection();
      this.rowMenu(ev.clientX, ev.clientY, e);
    });
    return row;
  }

  private clickRow(e: MouseEvent, i: number) {
    const entry = this.visible[i];
    if (!entry || e.button !== 0) return;
    this.list.focus({ preventScroll: true });
    if (e.ctrlKey) {
      if (this.selected.has(entry.name)) this.selected.delete(entry.name); else this.selected.add(entry.name);
      this.anchor = i;
      this.rangeAnchor = i;
    } else if (e.shiftKey && this.anchor >= 0) {
      const from = this.rangeAnchor >= 0 ? this.rangeAnchor : this.anchor;
      const a = Math.min(from, i), b = Math.max(from, i);
      this.selected = new Set(this.visible.slice(a, b + 1).map(x => x.name));
      this.anchor = i;
    } else {
      this.selected = new Set([entry.name]);
      this.anchor = i;
      this.rangeAnchor = i;
    }
    this.paintSelection();
  }

  private renderStatus() {
    const parts = [t('{0} item', this.visible.length)];
    if (this.selected.size) {
      const size = this.entries.filter(e => this.selected.has(e.name) && !e.isDir).reduce((n, e) => n + e.size, 0);
      parts.push(explorerText('{0} dipilih', this.selected.size), fmtSize(size));
    }
    this.status.textContent = parts.join(' · ');
  }

  private scrollTo(i: number) {
    const top = i * ROW_H;
    if (top < this.list.scrollTop) this.list.scrollTop = top;
    else if (top + ROW_H > this.list.scrollTop + this.list.clientHeight) {
      this.list.scrollTop = top + ROW_H - this.list.clientHeight;
    }
  }

  private selectIndex(i: number, extend = false) {
    const entry = this.visible[i];
    if (!entry) return;
    if (extend && this.anchor >= 0) {
      const from = this.rangeAnchor >= 0 ? this.rangeAnchor : this.anchor;
      const a = Math.min(from, i), b = Math.max(from, i);
      this.selected = new Set(this.visible.slice(a, b + 1).map(x => x.name));
      this.anchor = i;
    } else if (extend) {
      this.selected.add(entry.name);
      this.anchor = i;
      this.rangeAnchor = i;
    } else {
      this.selected = new Set([entry.name]);
      this.anchor = i;
      this.rangeAnchor = i;
    }
    this.paintSelection();
    this.scrollTo(i);
  }

  private onKey(e: KeyboardEvent) {
    const is = (id: string) => matchKey(e, keyOf(id));
    if (isModalOpen() || e.target !== this.list) return;
    let handled = true;
    const at = this.anchor;
    if (e.key === 'ArrowDown' && !e.ctrlKey && !e.altKey) this.selectIndex(Math.min(this.visible.length - 1, Math.max(0, at + 1)), e.shiftKey);
    else if (e.key === 'ArrowUp' && !e.ctrlKey && !e.altKey) this.selectIndex(Math.max(0, at < 0 ? 0 : at - 1), e.shiftKey);
    else if (e.key === 'Home' && !e.ctrlKey && !e.altKey) this.selectIndex(0, e.shiftKey);
    else if (e.key === 'End' && !e.ctrlKey && !e.altKey) this.selectIndex(this.visible.length - 1, e.shiftKey);
    else if (e.key === 'PageDown' && !e.ctrlKey && !e.altKey) this.selectIndex(Math.min(this.visible.length - 1, Math.max(0, at) + Math.max(1, Math.floor(this.list.clientHeight / ROW_H) - 1)), e.shiftKey);
    else if (e.key === 'PageUp' && !e.ctrlKey && !e.altKey) this.selectIndex(Math.max(0, at - Math.max(1, Math.floor(this.list.clientHeight / ROW_H) - 1)), e.shiftKey);
    else if (e.key === 'Enter' && !e.ctrlKey && !e.altKey) {
      const entry = this.visible[at];
      if (entry) this.open(entry); else handled = false;
    }
    else if (e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10')) {
      const entry = this.visible[at];
      const rect = (this.list.querySelector(`#${this.listId}-${at}`) ?? this.list).getBoundingClientRect();
      if (entry && this.selected.has(entry.name)) this.rowMenu(rect.left, rect.bottom, entry);
      else this.blankMenu(rect.left, rect.top);
    }
    else if (is('file_up')) this.goUp();
    else if (is('file_rename')) void this.rename();
    else if (is('file_delete')) void this.remove();
    else if (is('file_refresh')) this.refresh();
    else if (is('file_select_all')) {
      this.selected = new Set(this.visible.map(x => x.name));
      this.paintSelection();
    }
    else if (e.key.length === 1 && !e.ctrlKey && !e.altKey && !e.metaKey && !/\s/.test(e.key)) this.typeSelect(e.key);
    else handled = false;
    if (handled) { e.preventDefault(); e.stopPropagation(); }
  }

  private typeSelect(key: string) {
    clearTimeout(this.typeTimer);
    this.typeBuffer += key.toLocaleLowerCase();
    this.typeTimer = window.setTimeout(() => { this.typeBuffer = ''; }, 700);
    const start = Math.max(0, this.anchor + 1);
    for (let n = 0; n < this.visible.length; n++) {
      const i = (start + n) % this.visible.length;
      const entry = this.visible[i];
      if (entry?.name.toLocaleLowerCase().startsWith(this.typeBuffer)) { this.selectIndex(i); break; }
    }
  }

  private selectedPaths(): string[] {
    return this.entries.filter(e => this.selected.has(e.name)).map(e => join(this.path, e.name));
  }

  private open(e: Entry) {
    if (this.disposed || this.loading) return;
    const full = join(this.path, e.name);
    if (e.isDir) { void this.navigate(full); return; }
    const seq = this.loadSeq;
    void openLocalFile(full, e.name, () => !this.disposed && seq === this.loadSeq && this.el.getClientRects().length > 0);
  }

  private validName(name: string): boolean {
    if (name !== '.' && name !== '..' && !name.includes('/') && !name.includes('\0') &&
        (store.os !== 'windows' || !/[\\:*?"<>|]|[. ]$/.test(name))) return true;
    toast(explorerText('Nama file atau folder tidak valid.'), 'error');
    return false;
  }

  private async newFile() {
    if (this.disposed || this.loading || this.computer || this.loadError) return;
    const dir = this.path;
    const seq = this.loadSeq;
    const name = await promptText(t('File baru'), t('Nama file di {0}', this.nativePath(dir)));
    if (!name || this.disposed || seq !== this.loadSeq || !this.validName(name)) return;
    const full = join(dir, name);
    try {
      await CreateFile('local', full);
      if (this.disposed) return;
      toast(t('File "{0}" dibuat', name), 'success');
      if (seq === this.loadSeq) this.refresh();
    } catch (e) {
      if (!this.disposed) toast(t('Gagal membuat file') + ': ' + errMsg(e), 'error');
      return;
    }
    if (!this.disposed) await hooks.openEditor(hooks.localPane(), full);
  }

  private async newFolder() {
    if (this.disposed || this.loading || this.computer || this.loadError) return;
    const dir = this.path;
    const seq = this.loadSeq;
    const name = await promptText(t('Folder baru'), t('Nama folder di {0}', this.nativePath(dir)));
    if (!name || this.disposed || seq !== this.loadSeq || !this.validName(name)) return;
    try {
      await Mkdir('local', join(dir, name));
      if (this.disposed) return;
      toast(t('Folder "{0}" dibuat', name), 'success');
      if (seq === this.loadSeq) this.refresh();
    } catch (e) {
      if (!this.disposed) toast(t('Gagal membuat folder') + ': ' + errMsg(e), 'error');
    }
  }

  private async rename() {
    if (this.disposed || this.loading || this.computer || this.loadError) return;
    const paths = this.selectedPaths();
    if (paths.length !== 1) { toast(t('Pilih satu file/folder untuk di-rename')); return; }
    const oldPath = paths[0];
    if (!oldPath) return;
    const old = oldPath.split('/').pop() || oldPath;
    const dir = this.path;
    const seq = this.loadSeq;
    const name = await promptText(t('Ganti nama'), t('Nama baru'), old, true);
    if (!name || name === old || this.disposed || seq !== this.loadSeq || !this.validName(name)) return;
    try {
      await Rename('local', oldPath, join(dir, name));
      if (this.disposed) return;
      toast(t('Rename berhasil: {0} → {1}', old, name), 'success');
      if (seq === this.loadSeq) this.refresh();
    } catch (e) {
      if (!this.disposed) toast(t('Gagal rename') + ': ' + errMsg(e), 'error');
    }
  }

  private async remove() {
    if (this.disposed || this.loading || this.computer || this.loadError) return;
    const paths = this.selectedPaths();
    if (!paths.length) return;
    const seq = this.loadSeq;
    const what = paths.length === 1 ? `"${paths[0]?.split('/').pop() || ''}"` : t('{0} item', paths.length);
    const hasDir = this.entries.some(e => this.selected.has(e.name) && e.isDir);
    const message = hasDir
      ? explorerText('Hapus {0} beserta seluruh isinya secara permanen? Item tidak masuk ke Recycle Bin dan tidak bisa dikembalikan.', what)
      : explorerText('Hapus {0} secara permanen? Item tidak masuk ke Recycle Bin dan tidak bisa dikembalikan.', what);
    if (!await confirmDialog(explorerText('Hapus permanen'), message, t('Hapus'), true) || this.disposed || seq !== this.loadSeq) return;
    try {
      await Remove('local', paths);
      if (this.disposed) return;
      toast(t('{0} dihapus', what), 'success');
    } catch (e) {
      if (!this.disposed) toast(t('Gagal menghapus') + ': ' + errMsg(e), 'error');
    } finally {
      if (!this.disposed && seq === this.loadSeq) this.refresh();
    }
  }

  private async pickFolder() {
    const seq = this.loadSeq;
    try {
      const path: unknown = await PickFolder();
      if (typeof path === 'string' && path && !this.disposed && seq === this.loadSeq) await this.navigate(path);
    } catch (e) {
      if (!this.disposed) toast(t('Gagal membuka folder: ') + errMsg(e), 'error');
    }
  }

  private copyText(text: string) {
    ClipboardSetText(text).then(() => toast(t('Path disalin ke clipboard'), 'success'))
      .catch(() => toast(t('Gagal menyalin ke clipboard'), 'error'));
  }

  private hiddenItem(): MenuItem {
    return {
      label: (this.showHidden ? '✓ ' : '') + explorerText('Tampilkan file tersembunyi'), action: () => {
        this.showHidden = !this.showHidden;
        localStorage.setItem('explorer-hidden', this.showHidden ? '1' : '0');
        this.selected.clear();
        this.anchor = -1;
        this.rangeAnchor = -1;
        this.updateVisible();
      },
    };
  }

  private async rowMenu(x: number, y: number, e: Entry) {
    const menuSeq = ++this.menuSeq;
    const loadSeq = this.loadSeq;
    const current = () => !this.disposed && loadSeq === this.loadSeq && this.el.getClientRects().length > 0;
    const multi = this.selected.size > 1;
    const full = join(this.path, e.name);
    const items: MenuItem[] = [];
    if (!multi && e.isDir) {
      items.push({ label: t('Buka'), icon: icons.folder, hint: 'Enter', action: () => this.open(e) });
    } else if (!multi) {
      items.push(...await localFileMenu(full, e.name, current));
      if (!current() || menuSeq !== this.menuSeq || !this.selected.has(e.name)) return;
    }
    if (!this.computer) items.push(
      { label: t('Ganti nama'), icon: icons.rename, hint: keyOf('file_rename'), disabled: multi, action: () => { void this.rename(); } },
      { label: multi ? t('Hapus {0} item', this.selected.size) : t('Hapus'), icon: icons.trash, hint: keyOf('file_delete'), action: () => { void this.remove(); } });
    items.push({ sep: true }, {
      label: t('Salin path'), icon: icons.copy,
      action: () => this.copyText(multi ? this.selectedPaths().map(p => this.nativePath(p)).join('\r\n') : this.nativePath(full)),
    });
    if (!this.computer) items.push({ sep: true },
      { label: t('File baru'), icon: icons.filePlus, action: () => { void this.newFile(); } },
      { label: t('Folder baru'), icon: icons.folderPlus, action: () => { void this.newFolder(); } });
    items.push({ sep: true }, this.hiddenItem());
    this.showMenu(x, y, items);
  }

  private blankMenu(x: number, y: number) {
    this.menuSeq++;
    const items: MenuItem[] = [];
    if (!this.computer) items.push(
      { label: t('File baru'), icon: icons.filePlus, action: () => { void this.newFile(); } },
      { label: t('Folder baru'), icon: icons.folderPlus, action: () => { void this.newFolder(); } },
      { label: explorerText('Buka folder…'), icon: icons.folder, action: () => { void this.pickFolder(); } },
      { sep: true },
      { label: t('Salin path folder ini'), icon: icons.copy, action: () => this.copyText(this.nativePath(this.path)) });
    items.push(this.hiddenItem(), { label: t('Muat ulang daftar'), icon: icons.refresh, hint: keyOf('file_refresh'), action: () => this.refresh() });
    this.showMenu(x, y, items);
  }

  private showMenu(x: number, y: number, items: MenuItem[]) {
    const seq = this.loadSeq;
    contextMenu(x, y, items.map(item => ({ ...item, action: () => {
      if (this.disposed || seq !== this.loadSeq) return;
      this.focus();
      item.action?.();
    } })), true);
    this.menu = document.querySelector<HTMLElement>('.ctx-menu');
  }
}
