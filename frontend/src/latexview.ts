import { CancelTexBuild, FileExists, InstallTex, ListDir, TexBuild, TexCheck, TexForward, TexInverse, TexProjectInfo } from '../wailsjs/go/main/App';
import type { main } from '../wailsjs/go/models';
import { ClipboardSetText, EventsOn } from '../wailsjs/runtime/runtime';
import type { IDisposable } from 'monaco-editor';
import { EditorView, fileKey, type DocumentBackup } from './editor';
import type { FileView } from './viewers';
import { hooks, saveSettingsSoon, store } from './state';
import { keyLabel, keyOf, matchKey } from './keys';
import { h, errMsg, isModalOpen, openModal, toast, closeContextMenuWithin, contextMenu } from './ui';
import { icons } from './icons';
import { t } from './i18n';
import { PdfPreview } from './latexpreview';
import { useTexProject } from './latexlang';
import { latexMenu, pickTexItem } from './latexmenu';
import { record, texLine, texPath, texPoint, texProject, texResult, texStatus,
  type TexProject, type TexBuildResult, type TexIssue, type TexStatus } from './latexdata';
import './latex.css';

const engines: [main.TexBuildRequest['engine'], string, string[]][] = [
  ['auto', 'Otomatis', []], ['tectonic', 'Tectonic', ['tectonic']],
  ['latexmk-pdf', 'pdfLaTeX', ['latexmk-pdf', 'pdflatex']],
  ['latexmk-xe', 'XeLaTeX', ['latexmk-xe', 'xelatex']],
  ['latexmk-lua', 'LuaLaTeX', ['latexmk-lua', 'lualatex']],
];
const severities = ['error', 'warning', 'info'] as const;
const severityNames = { error: 'Kesalahan', warning: 'Peringatan', info: 'Info' };
const SLOW_BUILD_MS = 8000;
const builds = new Map<string, LatexView>();
let localInstallation: Promise<void> | null = null;
const terminalInstructions = [
  ['Debian / Ubuntu', 'sudo apt install texlive-latex-extra latexmk'],
  ['Fedora / RHEL', 'sudo dnf install texlive-scheme-medium latexmk'],
  ['Arch', 'sudo pacman -S texlive-latexextra texlive-binextra'],
];

export const isLatexFile = (path: string) => /\.(tex|ltx|sty|cls|bib)$/i.test(path);
const isSource = (path: string) => /\.(tex|ltx)$/i.test(path);
const button = (label: string, action: () => void) => h('button', { type: 'button', class: 'btn small', onclick: action }, label);
const preference = (key: string) => localStorage.getItem('latex.' + key);
const remember = (key: string, value: string) => localStorage.setItem('latex.' + key, value);

/** Drag or arrow keys move a divider; Home and End go to its limits. */
function bindDivider(divider: HTMLElement, steps: Record<string, number>, drag: (event: PointerEvent) => void, set: (percent: number) => void) {
  divider.addEventListener('pointerdown', event => {
    if (event.button !== 0) return;
    divider.setPointerCapture(event.pointerId);
    drag(event);
  });
  divider.addEventListener('pointermove', event => {
    if (divider.hasPointerCapture(event.pointerId)) drag(event);
  });
  divider.addEventListener('keydown', event => {
    const limits: Record<string, number> = { Home: Number(divider.ariaValueMin), End: Number(divider.ariaValueMax) };
    const value = event.key in steps ? Number(divider.ariaValueNow) + steps[event.key] : limits[event.key];
    if (value === undefined) return;
    event.preventDefault();
    set(value);
  });
}

interface Build {
  requestId: string;
  cancelled: boolean;
  running: boolean;
}

export class LatexView implements FileView {
  readonly editor: EditorView;
  readonly el: HTMLElement;
  project: TexProject | null = null;
  lastBuild: TexBuildResult | null = null;
  private disposed = false;
  private readonly listeners = new AbortController();
  private modelListener?: IDisposable;
  private job: Build | null = null;
  private autoTimer = 0;
  private previewRevision = 0;
  private projectRevision = 0;
  private panel = h('div', { class: 'latex-panel' });
  private notice = h('div', { class: 'latex-notice', role: 'status', hidden: true });
  private problems = h('section', { class: 'latex-problems', hidden: true, 'aria-label': t('Masalah LaTeX') });
  private source: HTMLElement;
  private split = h('div', { class: 'latex-split' });
  private divider = h('div', { class: 'latex-divider', role: 'separator', tabindex: '0', 'aria-orientation': 'vertical',
    'aria-label': t('Lebar sumber LaTeX'), 'aria-valuemin': '20', 'aria-valuemax': '80' });
  private problemDivider = h('div', { class: 'latex-divider horizontal', role: 'separator', tabindex: '0', 'aria-orientation': 'horizontal',
    'aria-label': t('Tinggi daftar masalah'), 'aria-valuemin': '10', 'aria-valuemax': '80', 'aria-valuenow': '32', hidden: true });
  private preview = new PdfPreview((page, x, y) => void this.inverse(page, x, y));
  private engine = h('select', { 'aria-label': t('Mesin LaTeX') });
  private progress = h('progress', { 'aria-label': t('Kompilasi LaTeX'), hidden: true });
  private compileButton = button(t('Kompilasi'), () => this.runOrStop());
  private previewButton = button(t('PDF'), () => this.setPreview(this.panel.hidden, true));
  private syncButton = button(t('Sinkronkan PDF'), () => void this.sync());
  private filter = h('select', { 'aria-label': t('Saring masalah') });
  private pdf = '';
  private pdfNeedsLoad = false;
  private pendingPdf: Promise<void> | null = null;
  private synced = false;
  private slowBuild = false;
  private rebuild = false;
  private status: TexStatus | null = null;
  private identity = '';
  private assets: string[] = [];
  private marked = new Set<EditorView>();

  constructor(sessionId: string, path: string, onChange: () => void, initial?: { text: string; language?: string }, backup?: DocumentBackup) {
    this.editor = new EditorView(sessionId, path, () => {
      onChange();
      if (this.identity && this.identity !== fileKey(this.sessionId, this.path)) void this.refreshDocument();
    }, initial, backup);
    const toolbar = this.makeToolbar();
    this.editor.crumbExtra = toolbar;
    this.editor.crumbElement.querySelector('.ed-spacer')?.after(toolbar);
    this.source = h('div', { class: 'latex-source' }, this.editor.el, this.problemDivider, this.problems);
    this.panel.append(this.notice, this.preview.controls, this.preview.body);
    this.split.append(this.source, this.divider, this.panel);
    this.el = h('div', { class: 'latex-view' }, this.editor.crumbElement, this.split);
    const previewDefault = isSource(path) || !isLatexFile(path) && initial?.language === 'latex';
    this.setPreview(previewDefault && !store.settings.latexPreviewOff);
    this.resize(Number(preference('width')) || 55);
    const problemsHeight = Number(preference('problemsHeight'));
    if (problemsHeight) this.resizeProblems(problemsHeight);
    this.bindDividers();
    this.el.addEventListener('keydown', event => {
      if (isModalOpen() || event.repeat || event.getModifierState('AltGraph')) return;
      if (matchKey(event, keyOf('latex_build'))) this.runOrStop();
      else if (matchKey(event, keyOf('latex_sync'))) void this.sync();
      else return;
      event.preventDefault();
      event.stopPropagation();
    }, { capture: true, signal: this.listeners.signal });
  }

  get path() { return this.editor.path; }
  get sessionId() { return this.editor.sessionId; }
  get fileName() { return this.editor.fileName; }
  get dirty() { return this.editor.dirty; }
  get mainFile() { return this.project?.main || this.path; }
  get closed() { return this.disposed; }
  get building() { return builds.has(fileKey(this.sessionId, this.mainFile)) || !!this.job; }
  codeEditor() { return this.editor; }
  peekEditor() { return this.editor; }
  focus() { this.editor.focus(); }
  save() { return this.editor.save(); }
  setFontSize(size: number) { this.editor.setFontSize(size); }
  keysChanged() { this.editor.keysChanged(); this.updateToolbar(); }

  async load() {
    await this.editor.load();
    if (this.disposed) return;
    const model = this.editor.code?.getModel();
    if (model) {
      useTexProject(model, () => this.project && { ...this.project, files: [...new Set([...this.project.files, ...this.assets])] });
      this.modelListener = model.onDidChangeContent(() => {
        this.editor.setDiagnostics('latex', []);
        this.clearMarkers();
      });
    }
    void this.refreshDocument();
  }

  private makeToolbar() {
    const auto = h('input', { type: 'checkbox', checked: !!store.settings.latexAutoBuild });
    auto.addEventListener('change', () => {
      store.settings.latexAutoBuild = auto.checked;
      saveSettingsSoon();
    });
    this.engine.addEventListener('change', () => {
      store.settings.latexEngine = this.engine.value;
      saveSettingsSoon();
    });
    const menu = button('LaTeX', () => {
      const rect = menu.getBoundingClientRect();
      contextMenu(rect.left, rect.bottom, latexMenu(this), true, menu);
    });
    menu.setAttribute('aria-haspopup', 'menu');
    this.updateToolbar();
    return h('div', { class: 'latex-toolbar' }, this.compileButton, this.progress, this.engine,
      h('label', {}, auto, t('Kompilasi saat menyimpan')),
      button(t('Kerangka'), () => void this.outline()), this.syncButton, this.previewButton, menu);
  }

  private updateToolbar() {
    this.compileButton.textContent = this.job ? t('Berhenti') : t('Kompilasi');
    this.compileButton.title = t('Kompilasi LaTeX') + ' (' + keyLabel('latex_build') + ')';
    this.syncButton.title = t('Sinkronkan PDF') + ' (' + keyLabel('latex_sync') + ')';
    this.progress.hidden = !this.job;
    this.syncButton.disabled = !this.synced;
  }

  private resize(width: number) {
    const value = this.setDivider(this.divider, width);
    this.split.style.setProperty('--latex-source-width', value + '%');
    remember('width', String(value));
  }

  private resizeProblems(height: number) {
    const value = this.setDivider(this.problemDivider, height);
    this.problems.style.height = value + '%';
    this.problems.style.maxHeight = 'none';
    remember('problemsHeight', String(value));
  }

  private setDivider(divider: HTMLElement, percent: number): number {
    const value = Math.max(Number(divider.ariaValueMin), Math.min(Number(divider.ariaValueMax), Math.round(percent)));
    divider.ariaValueNow = String(value);
    return value;
  }

  private bindDividers() {
    bindDivider(this.divider, { ArrowLeft: -2, ArrowRight: 2 }, event => {
      const rect = this.split.getBoundingClientRect();
      if (rect.width > 0) this.resize((event.clientX - rect.left) * 100 / rect.width);
    }, width => this.resize(width));
    bindDivider(this.problemDivider, { ArrowUp: 2, ArrowDown: -2 }, event => {
      const rect = this.source.getBoundingClientRect();
      if (rect.height > 0) this.resizeProblems((rect.bottom - event.clientY) * 100 / rect.height);
    }, height => this.resizeProblems(height));
  }

  private showProblems(visible: boolean) {
    const minimized = preference('problemsMinimized') === '1';
    this.problems.hidden = !visible;
    this.problems.classList.toggle('minimized', minimized);
    this.problemDivider.hidden = !visible || minimized;
  }

  private minimizeButton(): HTMLButtonElement {
    const minimized = preference('problemsMinimized') === '1';
    const label = minimized ? t('Tampilkan daftar masalah') : t('Kecilkan daftar masalah');
    return h('button', {
      type: 'button', class: 'icon-btn latex-problem-toggle', title: label, 'aria-label': label, 'aria-expanded': String(!minimized),
      html: minimized ? icons.arrowUp : icons.arrowDown,
      onclick: () => {
        remember('problemsMinimized', minimized ? '0' : '1');
        this.renderProblems();
        this.problems.querySelector<HTMLElement>('.latex-problem-toggle')?.focus();
      },
    });
  }

  private setPreview(visible: boolean, persist = false) {
    this.panel.hidden = this.divider.hidden = !visible;
    this.split.classList.toggle('latex-split-open', visible);
    this.previewButton.setAttribute('aria-expanded', String(visible));
    this.previewButton.setAttribute('aria-label', visible ? t('Tutup pratinjau PDF') : t('Buka pratinjau PDF'));
    if (persist) {
      store.settings.latexPreviewOff = !visible;
      saveSettingsSoon();
    }
    if (visible) {
      if (this.pdf && this.pdfNeedsLoad) void this.ensurePdf().catch(error => { if (!this.disposed) this.showNotice(errMsg(error)); });
      else void this.openExistingPdf();
    }
  }

  private showNotice(message: string | Node = '') {
    this.notice.replaceChildren(message);
    this.notice.hidden = !message;
  }

  async refreshProject() {
    if (this.editor.untitled || this.disposed) return null;
    const revision = ++this.projectRevision;
    const project = texProject(await TexProjectInfo(this.sessionId, texPath(this.path)));
    if (this.disposed || revision !== this.projectRevision) return null;
    this.project = project;
    return project;
  }

  private async refreshDocument() {
    if (this.identity) {
      if (this.job) this.cancel(this.job);
      this.pdf = '';
      this.pdfNeedsLoad = false;
      this.synced = false;
      this.lastBuild = null;
      ++this.previewRevision;
      this.preview.reset();
      this.showProblems(false);
      this.showNotice();
      this.updateToolbar();
    }
    this.identity = fileKey(this.sessionId, this.path);
    this.project = null;
    this.assets = [];
    const identity = this.identity;
    const results = await Promise.allSettled([this.refreshProject(), this.checkEngine()]);
    if (this.disposed || identity !== this.identity) return;
    for (const result of results) if (result.status === 'rejected') toast(errMsg(result.reason), 'error');
    if (this.project) void this.refreshAssets(this.mainFile, identity);
    if (!this.panel.hidden) await this.openExistingPdf();
  }

  private async refreshAssets(main: string, identity: string) {
    const folder = main.slice(0, main.lastIndexOf('/') + 1);
    try {
      const listing = record(await ListDir(this.sessionId, folder));
      if (this.disposed || this.identity !== identity || this.mainFile !== main) return;
      if (!Array.isArray(listing.entries) || listing.entries.length > 100000) return;
      const files: string[] = [];
      for (const value of listing.entries) {
        const entry = record(value);
        const name = entry.name;
        if (entry.isDir !== false || typeof name !== 'string' || /[\/\\\x00-\x1f\x7f]/.test(name)) continue;
        if (!/\.(tex|ltx|pdf|png|jpe?g|eps|svg|webp)$/i.test(name)) continue;
        files.push(texPath(folder + name));
        if (files.length === 2000) break;
      }
      this.assets = files;
    } catch (error) {
      if (!this.disposed && this.identity === identity) console.warn('TeX project file list:', errMsg(error));
    }
  }

  private async openExistingPdf() {
    if (this.editor.untitled || this.disposed || this.pdf || this.job) return;
    const revision = ++this.previewRevision;
    try {
      const candidates = new Set([this.mainFile, this.path].map(path => path.replace(/\.[^/.]+$/, '') + '.pdf'));
      for (const path of candidates) {
        const exists: unknown = await FileExists(this.sessionId, path);
        if (!this.currentPreview(revision) || this.job) return;
        if (exists !== true) continue;
        await this.preview.load(this.sessionId, path);
        if (!this.currentPreview(revision)) return;
        this.pdf = path;
        const synced: unknown = await FileExists(this.sessionId, path.replace(/\.pdf$/i, '.synctex.gz'));
        if (this.currentPreview(revision)) {
          this.synced = synced === true;
          this.updateToolbar();
        }
        return;
      }
    } catch (error) {
      if (this.currentPreview(revision)) this.showNotice(errMsg(error));
    }
  }

  private currentPreview(revision: number) { return !this.disposed && revision === this.previewRevision; }

  private async checkEngine() {
    const session = this.sessionId;
    const status = texStatus(await TexCheck(session));
    if (this.disposed || session !== this.sessionId) return;
    this.status = status;
    const previous = this.engine.value || store.settings.latexEngine;
    this.engine.replaceChildren();
    const available = new Set(status.engines.concat(status.engine));
    for (const [value, label, names] of engines) {
      if (names.length && !names.some(name => available.has(name))) continue;
      this.engine.append(h('option', { value }, value === 'auto' ? t(label) : label));
    }
    if ([...this.engine.options].some(option => option.value === previous)) this.engine.value = previous;
    if (!status.engine) this.showMissingEngine();
  }

  private showMissingEngine() {
    const heading = h('strong', {}, t('LaTeX belum terpasang'));
    const content = h('div', { class: 'latex-install' }, heading);
    if (this.sessionId === 'local') {
      if (this.status?.installable) {
        const progress = h('progress', { hidden: true, 'aria-label': t('Pemasangan Tectonic') });
        const install = button(t('Pasang Tectonic (sekitar 20 MB)'), () => void this.install(install, progress));
        content.append(install, progress, h('span', {}, t('Paket diunduh saat kompilasi pertama.')));
      }
    } else {
      for (const [distribution, command] of terminalInstructions) {
        content.append(h('div', { class: 'latex-install-row' }, h('strong', {}, distribution), h('code', {}, command),
          button(t('Salin'), () => { void ClipboardSetText(command).then(ok => {
            if (!ok) throw new Error(t('Gagal menyalin perintah.'));
          }).catch(error => toast(errMsg(error), 'error')); })));
      }
    }
    this.showNotice(content);
  }

  private async install(install: HTMLButtonElement, progress: HTMLProgressElement) {
    install.disabled = true;
    progress.hidden = false;
    const off = EventsOn('tex:install', (value: unknown) => {
      if (this.disposed || typeof value !== 'object' || !value) return;
      const { done, total } = record(value);
      if (typeof done === 'number' && typeof total === 'number' && Number.isFinite(total) && total > 0 && done >= 0 && done <= total) {
        progress.max = total;
        progress.value = done;
      }
    });
    this.listeners.signal.addEventListener('abort', off, { once: true });
    try {
      localInstallation ??= InstallTex().finally(() => { localInstallation = null; });
      await localInstallation;
      if (this.disposed) return;
      this.showNotice();
      await this.checkEngine();
    } catch (error) {
      if (!this.disposed) toast(errMsg(error), 'error');
    } finally {
      if (!this.disposed) off();
      this.listeners.signal.removeEventListener('abort', off);
      install.disabled = false;
      progress.hidden = true;
    }
  }

  static documentSaved(editor: EditorView) {
    const building = [...builds.values()].find(view => view.includes(editor));
    if (building) {
      if (building.job?.running && store.settings.latexAutoBuild) building.rebuild = true;
      return;
    }
    const views = hooks.allPanes().map(pane => pane.editor).filter(view => view instanceof LatexView);
    const related = views.filter(view => view.includes(editor));
    if (!store.settings.latexAutoBuild) {
      for (const view of related) {
        void view.refreshProject().then(project => {
          if (project) void view.refreshAssets(project.main, view.identity);
        }).catch(error => { if (!view.disposed) toast(errMsg(error), 'error'); });
      }
      return;
    }
    const active = hooks.latexView();
    const view = (active?.includes(editor) ? active : views.find(view => view.includes(editor)));
    if (!view || view.job) return;
    clearTimeout(view.autoTimer);
    view.autoTimer = window.setTimeout(() => void view.build(), 150);
  }

  private includes(editor: EditorView) {
    if (editor === this.editor) return true;
    if (editor.sessionId !== this.sessionId || editor.untitled) return false;
    const key = fileKey(editor.sessionId, editor.path);
    return [this.mainFile, ...this.project?.files ?? []].some(path => fileKey(this.sessionId, path) === key);
  }

  private runOrStop() {
    if (this.job) this.cancel(this.job);
    else void this.build();
  }

  private cancel(job: Build) {
    if (job.cancelled) return;
    job.cancelled = true;
    if (job.running) void CancelTexBuild(job.requestId).catch(error => {
      if (!this.disposed) toast(errMsg(error), 'error');
    });
  }

  async build(): Promise<TexBuildResult | null> {
    if (this.job || this.disposed) return null;
    if (this.editor.untitled) { toast(t('Simpan dokumen LaTeX sebelum kompilasi.')); return null; }
    const job: Build = { requestId: crypto.randomUUID(), cancelled: false, running: false };
    this.job = job;
    this.updateToolbar();
    let key: string | undefined;
    try {
      if (!this.status?.engine) await this.checkEngine();
      if (job.cancelled || this.disposed) return null;
      if (!this.status?.engine) { this.setPreview(true); return null; }
      const project = await this.refreshProject();
      if (!project || job.cancelled) return null;
      const candidate = fileKey(this.sessionId, project.main);
      if (builds.has(candidate)) { toast(t('File utama sedang dikompilasi.')); return null; }
      key = candidate;
      builds.set(key, this);
      this.clearProjectResults(key);
      if (!await this.saveProject(job)) return null;
      const main = this.mainFile;
      const savedKey = fileKey(this.sessionId, main);
      if (savedKey !== key) {
        if (builds.has(savedKey)) { toast(t('File utama sedang dikompilasi.')); return null; }
        builds.delete(key);
        key = savedKey;
        builds.set(key, this);
        this.clearProjectResults(key);
      }
      const engine = engines.find(([value]) => value === this.engine.value)?.[0] ?? 'auto';
      job.running = true;
      const slowNotice = window.setTimeout(() => this.showSlowBuild(), SLOW_BUILD_MS);
      let result: TexBuildResult;
      try {
        result = texResult(await TexBuild(this.sessionId, { reqId: job.requestId, main, engine }));
      } finally {
        clearTimeout(slowNotice);
        this.hideSlowBuild();
      }
      job.running = false;
      if (this.disposed || job.cancelled && !result.cancelled) return null;
      this.publishBuild(key, result);
      return this.disposed ? null : result;
    } catch (error) {
      if (!this.disposed) {
        const result: TexBuildResult = { ok: false, pdf: '', log: errMsg(error), issues: [], sync: false, cancelled: job.cancelled };
        if (job.running && key) { this.publishBuild(key, result); return result; }
        else if (!job.cancelled) toast(errMsg(error), 'error');
      }
      return null;
    } finally {
      if (key) builds.delete(key);
      this.job = null;
      if (!this.disposed) this.updateToolbar();
      const rebuild = this.rebuild && !job.cancelled && !this.disposed;
      this.rebuild = false;
      if (rebuild) void this.build();
    }
  }

  private showSlowBuild() {
    if (this.disposed || !this.notice.hidden || this.status?.engine !== 'tectonic') return;
    this.slowBuild = true;
    this.showNotice(t('Masih mengompilasi. Kompilasi pertama mengunduh paket LaTeX dan bisa memakan beberapa menit.'));
  }

  private hideSlowBuild() {
    if (this.slowBuild) this.showNotice();
    this.slowBuild = false;
  }

  private async saveProject(job: Build) {
    for (let pass = 0; pass < 12; pass++) {
      const editors = hooks.allPanes().flatMap(pane => pane.editor?.peekEditor?.() ?? []);
      const dirty = editors.filter(editor => this.includes(editor) && editor.dirty);
      if (!dirty.length) return !this.disposed && !job.cancelled;
      for (const editor of dirty) {
        if (this.disposed || job.cancelled || editor.busy) return false;
        const conflicts = editor.saveConflicts;
        if (!await editor.save(false, true) || conflicts !== editor.saveConflicts) return false;
      }
      if (!await this.refreshProject()) return false;
    }
    toast(t('Dokumen proyek masih berubah. Jalankan kompilasi lagi.'));
    return false;
  }

  private projectViews(key: string) {
    return hooks.allPanes().flatMap(pane => {
      const view = pane.editor;
      return view instanceof LatexView && !view.disposed && fileKey(view.sessionId, view.mainFile) === key ? [view] : [];
    });
  }

  private clearProjectResults(key: string) {
    for (const view of this.projectViews(key)) view.clearMarkers();
  }

  // A hidden window does not draw, so the build must not wait for the preview.
  private publishBuild(key: string, result: TexBuildResult) {
    this.applyMarkers(result.issues);
    for (const view of this.projectViews(key)) void view.showBuild(result);
    hooks.filesChanged();
    if (!this.disposed) window.dispatchEvent(new CustomEvent('latex:build', { detail: result }));
  }

  private async showBuild(result: TexBuildResult) {
    if (this.disposed) return;
    this.lastBuild = result;
    this.renderProblems();
    if (!result.ok || !result.pdf) {
      if (!result.cancelled) {
        this.synced = false;
        this.updateToolbar();
        this.showNotice(this.pdf ? t('Kompilasi gagal. PDF sebelumnya tetap ditampilkan.') : t('Kompilasi gagal.'));
      }
      return;
    }
    const revision = ++this.previewRevision;
    if (this.panel.hidden) {
      this.pdf = result.pdf;
      this.synced = result.sync;
      this.pdfNeedsLoad = true;
      this.updateToolbar();
      return;
    }
    try {
      await this.preview.load(this.sessionId, result.pdf);
      if (!this.currentPreview(revision)) return;
      this.pdf = result.pdf;
      this.synced = result.sync;
      this.pdfNeedsLoad = false;
      this.showNotice();
    } catch (error) {
      if (this.currentPreview(revision)) this.showNotice(errMsg(error));
    }
    this.updateToolbar();
  }

  private renderProblems() {
    const result = this.lastBuild;
    if (!result) return;
    const selection = this.filter.value || 'all';
    this.filter.replaceChildren(h('option', { value: 'all' }, t('Semua ({0})', result.issues.length)));
    for (const severity of severities) {
      const count = result.issues.filter(issue => issue.severity === severity).length;
      this.filter.append(h('option', { value: severity }, t(severityNames[severity]) + ' (' + count + ')'));
    }
    this.filter.value = selection;
    this.filter.onchange = () => this.renderProblems();
    const issues = result.issues.filter(issue => selection === 'all' || issue.severity === selection);
    this.problems.replaceChildren(h('div', { class: 'latex-problem-bar' }, this.filter,
      button(t('Log lengkap'), () => void this.log()), this.minimizeButton()),
    h('div', { class: 'latex-problem-list' }, ...issues.map(issue => h('button', {
      type: 'button', class: 'latex-result', 'data-severity': issue.severity, disabled: !issue.line,
      onclick: () => void this.showLine(issue.file || this.mainFile, issue.line),
    }, t(severityNames[issue.severity]) + ' · ' + (issue.file ? issue.file.split('/').at(-1) + ':' + issue.line + ' · ' : '') + issue.message))));
    this.showProblems(true);
  }

  private async log() {
    if (!this.lastBuild) return;
    await openModal(t('Log LaTeX'), h('pre', { class: 'latex-log', tabindex: '0' }, this.lastBuild.log),
      [{ label: t('Tutup'), value: 'close', primary: true }], undefined, 'wide');
  }

  private clearMarkers() {
    for (const editor of this.marked) editor.setDiagnostics('latex', []);
    this.marked.clear();
  }

  private applyMarkers(issues: TexIssue[]) {
    this.clearMarkers();
    for (const pane of hooks.allPanes()) {
      const editor = pane.editor?.peekEditor?.();
      if (!editor || editor.sessionId !== this.sessionId || editor.untitled) continue;
      const key = fileKey(editor.sessionId, editor.path);
      const matches = issues.filter(issue => issue.line && key === fileKey(this.sessionId, issue.file || this.mainFile));
      if (!matches.length) continue;
      editor.setDiagnostics('latex', matches);
      this.marked.add(editor);
    }
  }

  async showLine(file: string, line: number) {
    if (this.disposed) return;
    try {
      if (file === this.path || fileKey(this.sessionId, texPath(file)) === fileKey(this.sessionId, this.path)) {
        this.editor.selectMatch(texLine(line), 1, 0);
        return;
      }
      const owner = hooks.allPanes().find(pane => pane.editor === this);
      const source = this.sessionId === 'local' ? hooks.localPane() : owner?.editorSrc;
      if (!source || source.sessionId !== this.sessionId) return;
      const pane = await hooks.openEditor(source, texPath(file));
      if (!this.disposed) {
        const editor = pane?.editor?.codeEditor?.();
        if (!editor) return;
        editor.selectMatch(texLine(line), 1, 0);
        const issues = this.lastBuild?.issues.filter(issue => issue.line && fileKey(this.sessionId, issue.file || this.mainFile) === fileKey(editor.sessionId, editor.path)) ?? [];
        if (issues.length) {
          editor.setDiagnostics('latex', issues);
          this.marked.add(editor);
        }
      }
    } catch (error) { if (!this.disposed) toast(errMsg(error), 'error'); }
  }

  private async outline() {
    try {
      const project = await this.refreshProject();
      if (!project || this.disposed) return;
      const item = await pickTexItem(t('Kerangka'), project.outline.map(item => ({
        value: item, name: item.title, detail: item.kind + ' · ' + item.file + ':' + item.line, level: item.level,
      })));
      if (item && !this.disposed) await this.showLine(item.file, item.line);
    } catch (error) { if (!this.disposed) toast(errMsg(error), 'error'); }
  }

  private async sync() {
    const position = this.editor.code?.getPosition();
    const pdf = this.pdf;
    if (!position || !pdf || !this.synced) return;
    try {
      this.setPreview(true);
      await this.ensurePdf();
      if (this.disposed || this.pdf !== pdf) return;
      const revision = this.previewRevision;
      const hit = record(await TexForward(this.sessionId, pdf, this.path, position.lineNumber, position.column));
      if (this.currentPreview(revision) && this.synced && this.pdf === pdf) {
        this.preview.mark(texLine(hit.page), texPoint(hit.x), texPoint(hit.y), texPoint(hit.w), texPoint(hit.h));
      }
    } catch (error) { if (!this.disposed) toast(errMsg(error), 'error'); }
  }

  private async ensurePdf() {
    if (!this.pdfNeedsLoad) return;
    if (this.pendingPdf) return this.pendingPdf;
    const path = this.pdf;
    const revision = ++this.previewRevision;
    this.pendingPdf = this.preview.load(this.sessionId, path).then(() => {
      if (this.currentPreview(revision)) {
        this.pdfNeedsLoad = false;
        if (this.lastBuild?.ok) this.showNotice();
      }
    }).finally(() => { this.pendingPdf = null; });
    return this.pendingPdf;
  }

  private async inverse(page: number, x: number, y: number) {
    const pdf = this.pdf;
    if (!pdf || !this.synced || this.pdfNeedsLoad) return;
    const revision = this.previewRevision;
    try {
      const hit = record(await TexInverse(this.sessionId, pdf, texLine(page), texPoint(x), texPoint(y)));
      if (this.currentPreview(revision) && this.synced && this.pdf === pdf) await this.showLine(texPath(hit.file), texLine(hit.line));
    } catch (error) { if (!this.disposed) toast(errMsg(error), 'error'); }
  }

  dispose() {
    this.disposed = true;
    this.listeners.abort();
    this.modelListener?.dispose();
    closeContextMenuWithin(this.el);
    clearTimeout(this.autoTimer);
    if (this.job) this.cancel(this.job);
    this.clearMarkers();
    this.preview.dispose();
    this.editor.dispose();
    this.el.remove();
  }
}
