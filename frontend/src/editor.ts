// A remote file opened in the built-in editor (Monaco, like VS Code).
import { shownFolder } from './localopen';
import { OpenFileForEdit, OpenFileWithEncoding, SaveEditedFile } from '../wailsjs/go/main/App';
import { companion, companionSettings, toggleCompanion } from './companion';
import { hooks, saveSettingsSoon, store } from './state';
import { confirmDialog, contextMenu, errMsg, h, openModal, toast, type MenuItem } from './ui';
import { t } from './i18n';
import { keyLabel, keyOf, monacoKeys } from './keys';
import { findFiles } from './findfiles';
import { aiActionsFor, editorMenuButtons } from './editormenu';
import { Suggestions } from './suggestions';
import { chooseSaveTarget, saveToTarget } from './saveas';

type MonacoMod = typeof import('./monaco');

let monacoMod: Promise<MonacoMod> | null = null;
let modelId = 0;
const loadMonaco = () => (monacoMod ??= import('./monaco'));
const encodings = ['utf-8', 'utf-8-bom', 'utf-16le', 'utf-16be', 'windows-1252'];
const RECENT_FILE_LIMIT = 15;
const STATS_DELAY_MS = 120;
const DISK_CHECK_INTERVAL_MS = 2000;
export function fileKey(id: string, path: string) {
  const canonical = path.split('/').reduce<string[]>((parts, part) => {
    if (part === '..') parts.pop();
    else if (part && part !== '.') parts.push(part);
    return parts;
  }, []).join('/');
  return id + '/' + (id === 'local' && store.os === 'windows' ? canonical.toLowerCase() : canonical);
}
export const savingTargets = new Set<string>();
export interface DocumentBackup {
  path: string;
  untitled: boolean;
  text?: string;
  stamp?: string;
  encoding?: string;
  language?: string;
  eol?: string;
}
export function rememberFile(path: string) {
  const recentFiles = (store.settings.recentFiles ?? []).filter(p => p !== path);
  store.settings.recentFiles = [path, ...recentFiles].slice(0, RECENT_FILE_LIMIT);
  saveSettingsSoon();
  store.listeners.forEach(f => f());
}

export class EditorView {
  el: HTMLElement;
  private host: HTMLElement;
  private status: HTMLElement;
  private crumb: HTMLElement;
  private ed: import('monaco-editor').editor.IStandaloneCodeEditor | null = null;
  private writingSuggestions: Suggestions | null = null;
  private stamp = '';
  private savedVersion = 0;
  private saving = false;
  private loading = true;
  private ready = false;
  private disposed = false;
  private encoding = 'utf-8';
  private savedEncoding = 'utf-8';
  private restoredDirty = false;
  private lastDiskCheck = 0;
  private statTimer = 0;
  private stats = '';
  private bookmarks: string[] = [];
  private aiTimers = new Set<number>();
  untitled: boolean;
  get busy() { return this.saving || this.loading || this.disposed; }
  /** Showing a tab checks the file on disk; until that ends, edits are ignored. */
  async whenReady(timeoutMs = 10000): Promise<boolean> {
    const end = Date.now() + timeoutMs;
    while (this.busy && !this.disposed && Date.now() < end) await new Promise(resolve => setTimeout(resolve, 50));
    return !this.busy;
  }
  get isSaving() { return this.saving; }
  saveConflicts = 0;
  crumbExtra: HTMLElement | null = null;
  get crumbElement() { return this.crumb; }
  get code() { return this.ed; }
  get suggestions() { return this.writingSuggestions; }
  setDiagnostics(owner: string, issues: { line: number; severity: 'error' | 'warning' | 'info'; message: string }[]) {
    const model = this.ed?.getModel();
    const monaco = this.monaco;
    if (!model || !monaco) return;
    const levels = { error: monaco.MarkerSeverity.Error, warning: monaco.MarkerSeverity.Warning, info: monaco.MarkerSeverity.Info };
    monaco.editor.setModelMarkers(model, owner, issues.map(issue => {
      const line = Math.max(1, Math.min(issue.line, model.getLineCount()));
      return { startLineNumber: line, endLineNumber: line, startColumn: 1, endColumn: model.getLineMaxColumn(line),
        message: issue.message, severity: levels[issue.severity] };
    }));
  }
  language = 'plaintext';
  private ownWrap?: boolean;
  private mod: MonacoMod | null = null;
  private offCompanion: (() => void) | null = null;

  constructor(public sessionId: string, public path: string, private onChange: () => void,
    private initial?: { text: string; language?: string }, private recovery?: DocumentBackup) {
    this.untitled = initial !== undefined;
    this.crumb = h('div', { class: 'ed-crumb', title: path });
    this.host = h('div', { class: 'ed-host' }, h('div', { class: 'ed-loading' }, t('Membuka {0} …', path)));
    this.status = h('div', { class: 'ed-status' });
    this.el = h('div', { class: 'editor-view' }, this.crumb, this.host, this.status);
    this.renderCrumb();
  }

  get fileName() { return this.path.split('/').pop() || this.path; }

  get dirty(): boolean {
    const m = this.ed?.getModel();
    return !!m && (this.restoredDirty || this.encoding !== this.savedEncoding || m.getAlternativeVersionId() !== this.savedVersion);
  }

  /** Loads the file; throws with a readable message on failure. */
  async load() {
    const [mod, file] = await Promise.all([loadMonaco(), this.initialFile()]);
    if (this.disposed) return;
    const { monaco, languageFor, languageName } = mod;
    this.monaco = monaco;
    this.mod = mod;
    this.stamp = file.stamp;
    this.encoding = this.savedEncoding = file.encoding || 'utf-8';
    this.language = this.initial?.language || this.recovery?.language || languageFor(this.fileName);
    const uri = this.untitled ? undefined : monaco.Uri.from({ scheme: 'remote', authority: this.sessionId, path: this.path, query: String(++modelId) });
    const model = monaco.editor.createModel(file.content, this.language, uri);
    if (this.untitled || this.recovery?.eol) {
      const eol = this.recovery?.eol ?? (store.os === 'windows' ? '\r\n' : '\n');
      model.setEOL(eol === '\r\n' ? monaco.editor.EndOfLineSequence.CRLF : monaco.editor.EndOfLineSequence.LF);
    }
    this.host.replaceChildren();
    this.ed = monaco.editor.create(this.host, {
      model,
      theme: 'vs-dark',
      automaticLayout: true,
      fontFamily: store.settings.fontFamily,
      fontSize: store.settings.fontSize,
      lineNumbers: 'on',
      minimap: { enabled: !!store.settings.editorMinimap },
      glyphMargin: true,
      wordWrap: this.wraps() ? 'on' : 'off',
      wordBasedSuggestions: 'currentDocument',
      quickSuggestions: { other: true, comments: false, strings: false },
      suggestOnTriggerCharacters: true,
      tabCompletion: 'on',
      snippetSuggestions: 'top',
      parameterHints: { enabled: true },
      folding: true,
      showFoldingControls: 'mouseover',
      guides: { indentation: true, bracketPairs: 'active' },
      stickyScroll: { enabled: false },
      linkedEditing: true,
      autoClosingBrackets: 'languageDefined',
      autoClosingQuotes: 'languageDefined',
      autoIndent: 'full',
      matchBrackets: 'always',
      inlineSuggest: { enabled: true, showToolbar: 'onHover' },
      renderWhitespace: store.settings.editorWhitespace ? 'all' : 'none',
      renderControlCharacters: !!store.settings.editorWhitespace,
      scrollBeyondLastLine: false,
      smoothScrolling: true,
      mouseWheelZoom: false,
      tabSize: store.settings.editorTabSize || 4,
      detectIndentation: true,
      bracketPairColorization: { enabled: true },
      unicodeHighlight: { ambiguousCharacters: false },
    });
    this.writingSuggestions = new Suggestions(this.ed, model, monaco);
    this.savedVersion = model.getAlternativeVersionId();
    this.restoredDirty = !!this.initial?.text || typeof this.recovery?.text === 'string';
    this.loading = false;
    this.ready = true;
    this.initial = undefined;
    this.recovery = undefined;
    this.bindKeys();
    this.ed.addAction({ id: 'rt.companionToggle', label: t('AI Companion: Aktifkan / Matikan'), run: () => { toggleCompanion(); } });
    this.ed.addAction({ id: 'rt.companionSettings', label: t('AI Companion: Pilih Provider & Model'), run: () => { companionSettings(); } });
    for (const [action, label] of aiActionsFor(this.language)) this.ed.addAction({ id: 'rt.ai.' + action, label: 'AI: ' + t(label), contextMenuGroupId: 'ai', run: () => hooks.aiAction(action) });
    this.offCompanion = companion.onChange(() => this.renderStatus());
    model.onDidChangeContent(() => {
      this.renderCrumb();
      this.scheduleStats();
      this.onChange();
    });
    this.ed.onDidChangeCursorSelection(() => this.scheduleStats());
    this.scheduleStats();
    this.renderStatus(languageName(this.language));
    this.renderCrumb();
    if (hooks.activePane()?.editor?.peekEditor?.() === this) this.ed.focus();
    this.onChange();
  }

  private async initialFile() {
    if (this.initial) return { stamp: '', encoding: 'utf-8', content: this.initial.text };
    if (typeof this.recovery?.text === 'string') {
      return {
        stamp: this.recovery.stamp ?? '',
        encoding: this.recovery.encoding ?? 'utf-8',
        content: this.recovery.text,
      };
    }
    return OpenFileForEdit(this.sessionId, this.path);
  }

  private monaco: MonacoMod['monaco'] | null = null;
  private keyActions: import('monaco-editor').IDisposable[] = [];

  /** (Re)creates the editor actions that have a remappable shortcut. */
  private bindKeys() {
    const ed = this.ed, monaco = this.monaco;
    if (!ed || !monaco) return;
    this.keyActions.forEach(a => a.dispose());
    const add = (id: string, label: string, key: string, run: () => void) =>
      ed.addAction({ id, label, keybindings: monacoKeys(monaco, keyOf(key)), run });
    this.keyActions = [
      add('rt.save', 'File: Save', 'editor_save', () => { this.save(); }),
      // VS Code shortcuts that the standalone Monaco editor doesn't define itself.
      add('rt.toggleWordWrap', 'View: Toggle Word Wrap', 'editor_wrap', () => this.toggleWrap()),
      add('rt.changeLanguage', 'Change Language Mode', 'editor_language', () => { this.pickLanguage(); }),
      add('rt.companionTrigger', t('AI Companion: Minta Saran'), 'editor_suggest', () => {
        if (!companion.enabled) { toast(t('AI Companion belum aktif. Aktifkan lewat tombol AI Companion di bagian atas.')); return; }
        ed.trigger('companion', 'editor.action.inlineSuggest.trigger', {});
      }),
    ];
  }

  keysChanged() {
    if (!this.ed) return;
    this.bindKeys();
    this.renderCrumb();
    this.renderStatus();
  }

  private renderCrumb() {
    this.crumb.title = this.path;
    this.crumb.replaceChildren(
      editorMenuButtons(this, {
        showMenu: (event, items) => this.showMenu(event, items),
        runAction: id => this.runAction(id),
        editLines: operation => this.editLines(operation),
        hasSelection: () => this.ed?.getSelection()?.isEmpty() === false,
        toggleDisplay: key => this.toggleDisplay(key),
        zoom: delta => this.zoom(delta),
        format: () => this.format(),
        toggleWrap: () => this.toggleWrap(),
        encodingItems: () => this.encodingItems(),
        eolItems: () => this.eolItems(),
        pickLanguage: () => this.pickLanguage(),
      }),
      h('span', { class: 'ed-path' }, this.untitled ? '' : shownFolder(this.sessionId, this.path)),
      h('span', { class: 'ed-file' }, this.fileName),
      ...(this.dirty ? [h('span', { class: 'ed-dirty', title: t('Belum disimpan') }, '●')] : []),
      h('span', { class: 'ed-spacer' }),
      ...(this.crumbExtra ? [this.crumbExtra] : []),
      h('button', { class: 'btn small' + (this.dirty ? ' primary' : ''), title: t('Simpan ({0})', keyLabel('editor_save')), onclick: () => this.save() }, t('Simpan')));
  }

  private langLabel = '';
  private renderStatus(lang?: string) {
    if (lang) this.langLabel = lang;
    const m = this.ed?.getModel();
    const pos = this.ed?.getPosition();
    if (!m || !pos) return;
    const opts = m.getOptions();
    const eol = m.getEOL() === '\r\n' ? 'CRLF' : 'LF';
    const sel = this.ed?.getSelection();
    const selLen = sel && !sel.isEmpty() ? m.getValueLengthInRange(sel) : 0;
    this.status.replaceChildren(
      h('span', {}, `Ln ${pos.lineNumber}, Col ${pos.column}` + (selLen ? t(' ({0} dipilih)', selLen) : '')),
      h('span', { class: 'ed-spacer' }),
      ...(this.dirty ? [h('span', {}, t('belum disimpan'))] : []),
      h('span', {}, opts.insertSpaces ? t('Spasi: ') + opts.tabSize : 'Tab: ' + opts.tabSize),
      h('span', {}, this.stats),
      h('button', { class: 'ed-st-btn', title: t('Encoding file'), onclick: (e: MouseEvent) => this.showMenu(e, this.encodingItems()) }, this.encoding.toUpperCase()),
      h('button', { class: 'ed-st-btn', title: t('Akhir baris'), onclick: (e: MouseEvent) => this.showMenu(e, this.eolItems()) }, eol),
      this.companionBadge(),
      h('button', { class: 'ed-st-btn', title: t('Ganti bahasa ({0})', keyLabel('editor_language')), onclick: () => this.pickLanguage() }, this.langLabel));
  }

  private companionBadge(): HTMLElement {
    const st = companion.status;
    const label = st === 'off' ? t('AI Companion: mati') : st === 'thinking' ? t('AI Companion: berpikir…') : st === 'error' ? t('AI Companion: galat') : 'AI Companion: ' + keyLabel('editor_suggest');
    const title = st === 'error' ? companion.error + '\n' + t('Klik untuk mengatur provider.') : t('AI Companion: Tab terima saran, Esc tolak, {0} minta saran. Klik untuk mengatur provider.', keyLabel('editor_suggest'));
    return h('button', { class: 'ed-st-btn companion-' + st, title, onclick: () => companionSettings() }, label);
  }

  private scheduleStats() {
    clearTimeout(this.statTimer);
    this.statTimer = window.setTimeout(() => {
      const selected = this.selectionInfo();
      const text = selected?.text ?? this.text();
      const lines = selected ? selected.endLine - selected.startLine + 1 : this.ed?.getModel()?.getLineCount() ?? 0;
      this.stats = t('{0} kata · {1} karakter · {2} baris', text.match(/\S+/g)?.length ?? 0, [...text].length, lines);
      this.renderStatus();
    }, STATS_DELAY_MS);
  }

  private showMenu(e: MouseEvent, items: MenuItem[]) {
    if (!(e.currentTarget instanceof HTMLElement)) return;
    const rect = e.currentTarget.getBoundingClientRect();
    contextMenu(rect.left, rect.bottom, items.map(item => ({
      ...item, action: item.action && (() => { if (!this.disposed) item.action?.(); }),
    })), e.detail === 0);
  }

  private toggleDisplay(key: 'editorMinimap' | 'editorWhitespace') {
    store.settings[key] = !store.settings[key];
    for (const pane of hooks.allPanes()) pane.editor?.peekEditor?.().syncDisplay();
    saveSettingsSoon();
  }

  private syncDisplay() {
    this.ed?.updateOptions({
      minimap: { enabled: !!store.settings.editorMinimap },
      renderWhitespace: store.settings.editorWhitespace ? 'all' : 'none',
      renderControlCharacters: !!store.settings.editorWhitespace,
      wordWrap: this.wraps() ? 'on' : 'off',
    });
  }

  private zoom(delta: number) {
    store.settings.fontSize = Math.max(8, Math.min(32, store.settings.fontSize + delta));
    for (const pane of hooks.allPanes()) pane.setFont(store.settings.fontFamily, store.settings.fontSize);
    saveSettingsSoon();
  }

  private editLines(op: (text: string, size: number) => string) {
    const editor = this.ed;
    const model = editor?.getModel();
    if (!editor || !model || this.busy) return;
    const selection = editor.getSelection();
    const selected = selection && !selection.isEmpty();
    const start = selected ? selection.startLineNumber : 1;
    const end = selected ? selection.endLineNumber - Number(selection.endColumn === 1) : model.getLineCount();
    const range = { startLineNumber: start, startColumn: 1, endLineNumber: end, endColumn: model.getLineMaxColumn(end) };
    const original = model.getValueInRange(range);
    const normalized = original.replace(/\r\n/g, '\n');
    const edited = op(normalized, model.getOptions().tabSize).replace(/\n/g, model.getEOL());
    if (edited !== original) this.edit(range, edited);
    editor.focus();
  }

  private edit(range: import('monaco-editor').IRange, text: string) {
    if (!this.ed || this.busy) return;
    this.ed.pushUndoStop();
    this.ed.executeEdits('rt', [{ range, text }]);
    this.ed.pushUndoStop();
  }

  selectionInfo() {
    const ed = this.ed;
    const m = ed?.getModel();
    const sel = ed?.getSelection();
    if (!m || !sel || sel.isEmpty()) return null;
    return { text: m.getValueInRange(sel), startLine: sel.startLineNumber, endLine: sel.endLineNumber };
  }

  selectedText() { return this.selectionInfo()?.text ?? ''; }
  /** Selection as offsets in text(). */
  selectionOffsets(): { start: number; end: number } | null {
    const offsets = this.cursorOffsets();
    return offsets && offsets.start < offsets.end ? offsets : null;
  }

  /** Like selectionOffsets, but an empty selection gives the cursor position. */
  cursorOffsets(): { start: number; end: number } | null {
    const model = this.ed?.getModel();
    const selection = this.ed?.getSelection();
    if (!model || !selection) return null;
    return {
      start: model.getOffsetAt(selection.getStartPosition()),
      end: model.getOffsetAt(selection.getEndPosition()),
    };
  }

  replaceOffsets(start: number, end: number, text: string) {
    const model = this.ed?.getModel();
    if (!model) return;
    const from = model.getPositionAt(start);
    const to = model.getPositionAt(end);
    this.edit({ startLineNumber: from.lineNumber, startColumn: from.column, endLineNumber: to.lineNumber, endColumn: to.column }, text);
  }

  insertOrReplace(text: string) {
    const sel = this.ed?.getSelection();
    if (sel) this.edit(sel, text);
  }
  replaceAll(text: string) {
    const m = this.ed?.getModel();
    if (m) this.edit(m.getFullModelRange(), text);
  }
  appendText(text: string) {
    const m = this.ed?.getModel();
    if (!m) return;
    const line = m.getLineCount();
    const col = m.getLineMaxColumn(line);
    this.edit({ startLineNumber: line, startColumn: col, endLineNumber: line, endColumn: col }, text);
  }

  bookmark(action: 'toggle' | 'next' | 'prev' | 'clear') {
    const ed = this.ed;
    const m = ed?.getModel();
    const monaco = this.monaco;
    const at = ed?.getPosition();
    if (!ed || !m || !monaco || !at || this.busy) return;
    const lines = this.bookmarks.flatMap(id => {
      const range = m.getDecorationRange(id);
      return range ? [{ id, line: range.startLineNumber }] : [];
    }).sort((a, b) => a.line - b.line);
    if (action === 'clear') this.bookmarks = m.deltaDecorations(this.bookmarks, []);
    else if (action === 'toggle') {
      const existing = lines.filter(item => item.line === at.lineNumber).map(item => item.id);
      const added = m.deltaDecorations(existing, existing.length ? [] : [{
        range: new monaco.Range(at.lineNumber, 1, at.lineNumber, 1),
        options: { glyphMarginClassName: 'ed-bookmark', stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges },
      }]);
      this.bookmarks = this.bookmarks.filter(id => !existing.includes(id)).concat(added);
    } else if (lines.length) {
      const next = action === 'next' ? lines.find(item => item.line > at.lineNumber) ?? lines[0]
        : [...lines].reverse().find(item => item.line < at.lineNumber) ?? lines[lines.length - 1];
      this.selectMatch(next.line, 1, 0);
    }
  }

  selectMatch(line: number, col: number, length: number) {
    const ed = this.ed;
    const model = ed?.getModel();
    if (!ed || !model) return;
    const start = model.validatePosition({ lineNumber: line, column: col });
    const end = model.getPositionAt(model.getOffsetAt(start) + length);
    ed.setSelection({ startLineNumber: start.lineNumber, startColumn: start.column, endLineNumber: end.lineNumber, endColumn: end.column });
    ed.revealLineInCenterIfOutsideViewport(start.lineNumber);
    ed.focus();
  }

  findFiles() { return findFiles(this); }

  private encodingItems(): MenuItem[] {
    return [
      { label: this.encoding.toUpperCase(), disabled: true },
      { label: t('Buka ulang sebagai…'), disabled: this.untitled, action: () => void this.chooseEncoding(true) },
      { label: t('Ubah ke…'), action: () => void this.chooseEncoding(false) },
    ];
  }

  private eolItems(): MenuItem[] {
    return ['LF', 'CRLF'].map(eol => ({ label: eol, action: () => {
      const m = this.ed?.getModel();
      const monaco = this.monaco;
      if (!m || !monaco || this.busy) return;
      m.pushStackElement();
      m.pushEOL(eol === 'LF' ? monaco.editor.EndOfLineSequence.LF : monaco.editor.EndOfLineSequence.CRLF);
      m.pushStackElement();
    } }));
  }

  private async chooseEncoding(reopen: boolean) {
    if (this.busy) return;
    const select = h('select', {}, ...encodings.map(value => h('option', { value }, value.toUpperCase())));
    select.value = this.encoding;
    const answer = await openModal(t(reopen ? 'Buka ulang sebagai…' : 'Ubah ke…'), select, [
      { label: t('Batal'), value: 'cancel' }, { label: 'OK', value: 'ok', primary: true },
    ]);
    if (answer !== 'ok' || this.busy || !encodings.includes(select.value)) return;
    if (reopen) await this.reload(true, select.value).catch(e => toast(errMsg(e), 'error'));
    else {
      this.encoding = select.value;
      this.renderCrumb();
      this.renderStatus();
      this.onChange();
    }
  }

  async reload(ask: boolean, encoding?: string, onlyChanged = false) {
    const m = this.ed?.getModel();
    if (this.untitled || !m || this.busy) return;
    this.loading = true;
    this.ed?.updateOptions({ readOnly: true });
    try {
      if (this.dirty && (!ask || !await confirmDialog(t('Muat ulang dari disk'), t('Buang perubahan yang belum disimpan?')))) return;
      await this.loadFromDisk(m, encoding, onlyChanged);
    } finally {
      this.loading = false;
      this.ed?.updateOptions({ readOnly: false });
    }
  }

  private async loadFromDisk(m: import('monaco-editor').editor.ITextModel, encoding?: string, onlyChanged = false) {
    const file = encoding ? await OpenFileWithEncoding(this.sessionId, this.path, encoding) : await OpenFileForEdit(this.sessionId, this.path);
    if (this.disposed || (onlyChanged && this.stamp === file.stamp)) return;
    this.stamp = file.stamp;
    this.encoding = this.savedEncoding = file.encoding || 'utf-8';
    this.restoredDirty = false;
    m.setValue(file.content);
    this.savedVersion = m.getAlternativeVersionId();
    this.renderCrumb();
    this.renderStatus();
    this.onChange();
  }

  async checkDisk() {
    if (this.sessionId !== 'local' || this.untitled || this.dirty || this.busy || Date.now() - this.lastDiskCheck < DISK_CHECK_INTERVAL_MS) return;
    this.lastDiskCheck = Date.now();
    await this.reload(false, undefined, true).catch(error => console.warn('Editor disk check failed:', errMsg(error)));
  }

  async saveAs(): Promise<boolean> {
    const m = this.ed?.getModel();
    if (!m || this.busy) return false;
    this.saving = true;
    this.ed?.updateOptions({ readOnly: true });
    let reservedTarget: string | undefined;
    try {
      const destination = await chooseSaveTarget(this.fileName);
      if (!destination || this.disposed) return false;
      const { id, path } = destination;
      const target = fileKey(id, path);
      const openElsewhere = hooks.allPanes().some(pane => {
        if (!pane.editor) return false;
        const editor = pane.editor.peekEditor?.();
        return editor !== this && !editor?.untitled && fileKey(pane.editor.sessionId, pane.editor.path) === target;
      });
      if (savingTargets.has(target) || openElsewhere) {
        toast(t('File sudah terbuka di tab lain.'), 'error');
        return false;
      }
      savingTargets.add(target);
      reservedTarget = target;
      const saved = await saveToTarget(destination, {
        encoding: this.encoding,
        readText: () => m.getValue(),
        isDisposed: () => this.disposed,
      });
      if (!saved) return false;
      if (this.disposed) return true;
      this.stamp = saved.stamp;
      this.sessionId = id;
      this.path = path;
      this.untitled = false;
      this.savedVersion = m.getAlternativeVersionId();
      this.encoding = saved.encoding;
      this.savedEncoding = saved.encoding;
      this.restoredDirty = false;
      if (this.mod) {
        this.language = this.mod.languageFor(this.fileName);
        this.mod.monaco.editor.setModelLanguage(m, this.language);
        this.langLabel = this.mod.languageName(this.language);
      }
      this.crumb.title = path;
      if (id === 'local') rememberFile(path);
      this.renderCrumb();
      this.renderStatus();
      this.onChange();
      hooks.editorSaved(this);
      hooks.filesChanged();
      return true;
    } catch (e) {
      toast(errMsg(e), 'error');
      return false;
    } finally {
      if (reservedTarget !== undefined) savingTargets.delete(reservedTarget);
      this.saving = false;
      this.ed?.updateOptions({ readOnly: false });
    }
  }

  backup(): DocumentBackup | null {
    if (this.sessionId !== 'local' || !this.ready || this.disposed) return null;
    return {
      path: this.path, untitled: this.untitled,
      ...(this.dirty ? { text: this.text(), stamp: this.stamp, encoding: this.encoding, language: this.language, eol: this.ed?.getModel()?.getEOL() } : {}),
    };
  }

  backupVersion(): string {
    return JSON.stringify([this.ed?.getModel()?.getVersionId(), this.path, this.untitled, this.stamp, this.encoding, this.language]);
  }

  restoreBackup(backup: DocumentBackup) {
    if (typeof backup.text !== 'string' || this.busy) return;
    this.replaceAll(backup.text);
    if (!this.untitled && typeof backup.stamp === 'string') this.stamp = backup.stamp;
    if (backup.encoding && encodings.includes(backup.encoding)) this.encoding = backup.encoding;
    const monaco = this.monaco;
    if (backup.eol && monaco) {
      const eol = backup.eol === '\r\n' ? monaco.editor.EndOfLineSequence.CRLF : monaco.editor.EndOfLineSequence.LF;
      this.ed?.getModel()?.setEOL(eol);
    }
    this.restoredDirty = true;
    this.renderCrumb();
    this.renderStatus();
    this.onChange();
  }

  private runAction(id: string) {
    const ed = this.ed;
    if (!ed || this.busy) return;
    ed.focus();
    void ed.getAction(id)?.run();
  }

  /** Formats the document (Monaco has formatters for JSON, HTML, CSS, JS and TS). */
  private async format() {
    if (this.busy) return;
    const a = this.ed?.getAction('editor.action.formatDocument');
    if (!a || !a.isSupported()) {
      toast(t('Format otomatis belum tersedia untuk {0}', this.langLabel), 'info');
      return;
    }
    await a.run();
    this.ed?.focus();
  }

  private wraps() {
    return this.ownWrap ?? (store.settings.editorWordWrap || this.language === 'latex');
  }

  private toggleWrap() {
    if (this.language === 'latex') {
      this.ownWrap = !this.wraps();
      this.syncDisplay();
      return;
    }
    store.settings.editorWordWrap = !store.settings.editorWordWrap;
    saveSettingsSoon();
    for (const pane of hooks.allPanes()) pane.editor?.peekEditor?.().syncDisplay();
    this.renderCrumb();
  }

  /** Lets the user change the language used for highlighting and completion. */
  private async pickLanguage() {
    if (this.busy) return;
    const mod = this.mod, m = this.ed?.getModel();
    if (!mod || !m) return;
    const list = mod.languageList();
    const filter = h('input', { class: 'lang-filter', type: 'text', placeholder: t('Cari bahasa…'), spellcheck: 'false' });
    const box = h('div', { class: 'lang-list' });
    const close = () => filter.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    const choose = (id: string) => {
      mod.monaco.editor.setModelLanguage(m, id);
      this.language = id;
      this.renderStatus(mod.languageName(id));
      close();
    };
    const render = () => {
      const q = filter.value.trim().toLowerCase();
      box.replaceChildren(...list.filter(l => !q || l.name.toLowerCase().includes(q) || l.id.includes(q)).map(l =>
        h('button', { class: 'lang-item' + (l.id === this.language ? ' on' : ''), onclick: () => choose(l.id) },
          h('span', {}, l.name), h('small', {}, l.id))));
    };
    filter.addEventListener('input', render);
    filter.addEventListener('keydown', e => {
      if (e.key === 'Enter') { e.preventDefault(); box.querySelector<HTMLButtonElement>('button')?.click(); }
    });
    render();
    await openModal(t('Pilih bahasa'), h('div', {}, filter, box), [{ label: t('Tutup'), value: 'close' }]);
    this.ed?.focus();
  }

  /** Saves to the server. Resolves true when the file is saved. */
  async save(force = false, buildSave = false): Promise<boolean> {
    const m = this.ed?.getModel();
    if (!m || this.busy) return false;
    if (this.untitled) return this.saveAs();
    this.saving = true;
    this.ed?.updateOptions({ readOnly: true });
    const version = m.getAlternativeVersionId();
    try {
      this.stamp = await SaveEditedFile(this.sessionId, this.path, m.getValue(), this.encoding, this.stamp, force);
      this.savedVersion = version;
      this.savedEncoding = this.encoding;
      this.restoredDirty = false;
      toast(t('Tersimpan: {0}', this.fileName), 'success');
      this.renderCrumb(); this.renderStatus(); this.onChange();
      hooks.editorSaved(this);
      hooks.filesChanged();
      return true;
    } catch (e) {
      const msg = errMsg(e);
      if (msg.startsWith('conflict:')) {
        this.saveConflicts++;
        const body = h('div', { class: 'modal-text' });
        body.textContent = msg.slice('conflict:'.length) + t('. Menyimpan sekarang akan menimpa perubahan tersebut.');
        const r = await openModal(t(this.sessionId === 'local' ? 'File berubah di disk' : 'File berubah di server'), body, [
          { label: t('Batal'), value: 'cancel' },
          { label: t('Timpa'), value: 'overwrite', danger: true, primary: true },
        ]);
        this.saving = false;
        return r === 'overwrite' ? await this.save(true, buildSave) : false;
      }
      if (!buildSave && msg.startsWith('encoding:') && await confirmDialog(t('Encoding'), t('Simpan sebagai UTF-8?'), t('Simpan'))) {
        this.encoding = 'utf-8';
        this.saving = false;
        return await this.save(force);
      }
      toast(t('Gagal menyimpan {0}: {1}', this.fileName, errMsg(e)), 'error');
      return false;
    } finally {
      this.saving = false;
      this.ed?.updateOptions({ readOnly: false });
    }
  }

  // ---------- used by the AI agent (visible editing) ----------

  /** Itself; Markdown and other views return their inner code editor. */
  codeEditor(): EditorView { return this; }
  peekEditor(): EditorView { return this; }

  /** Reloads the file from the server unless the user has unsaved changes. */
  async aiReload() {
    if (this.untitled || this.dirty || this.busy) return;
    await this.reload(false);
  }

  /** The content with line numbers, as the AI sees it. */
  numbered(maxBytes = 200000): string {
    const m = this.ed?.getModel();
    if (!m) return '';
    const lines = m.getLinesContent();
    const w = String(lines.length).length;
    let out = '', i = 0;
    for (; i < lines.length && out.length < maxBytes; i++) out += `${String(i + 1).padStart(w)}| ${lines[i]}\n`;
    if (i < lines.length) out += `… (${lines.length - i} more lines not shown)\n`;
    return out;
  }

  /** Applies exact-text replacements visibly (undoable with Ctrl+Z), highlights
   *  them and returns a summary. Throws when a text is missing or ambiguous. */
  aiApplyEdits(edits: { old_text: string; new_text: string }[]): string {
    const m = this.ed?.getModel();
    const mod = this.mod;
    if (!m || !mod || !this.ed || this.busy) throw new Error('editor not ready');
    const eol = m.getEOL();
    const norm = (s: string) => s.replace(/\r\n/g, '\n').replace(/\n/g, eol);
    const text = m.getValue();
    const ops: { range: import('monaco-editor').Range; text: string; old: string }[] = [];
    edits.forEach((e, n) => {
      const oldT = norm(String(e.old_text ?? ''));
      const newT = norm(String(e.new_text ?? ''));
      if (!oldT) throw new Error(`edit ${n + 1}: old_text is empty (use write_file to create a file, or include surrounding text to insert)`);
      const at = text.indexOf(oldT);
      if (at < 0) throw new Error(`edit ${n + 1}: old_text was not found in ${this.path}. Nothing was changed. Use open_file to see the exact current text (including indentation) and try again.`);
      if (text.indexOf(oldT, at + 1) >= 0) throw new Error(`edit ${n + 1}: old_text occurs more than once in ${this.path}. Nothing was changed. Include more surrounding lines so it is unique.`);
      const s = m.getPositionAt(at), en = m.getPositionAt(at + oldT.length);
      ops.push({ range: new mod.monaco.Range(s.lineNumber, s.column, en.lineNumber, en.column), text: newT, old: oldT });
    });
    for (let i = 0; i < ops.length; i++) for (let j = i + 1; j < ops.length; j++) {
      if (mod.monaco.Range.areIntersectingOrTouching(ops[i].range, ops[j].range)) throw new Error(`edits ${i + 1} and ${j + 1} overlap; merge them into one edit. Nothing was changed.`);
    }
    this.ed.pushUndoStop();
    this.ed.executeEdits('ai', ops.map(o => ({ range: o.range, text: o.text, forceMoveMarkers: true })));
    this.ed.pushUndoStop();
    // Highlight what changed: compute the new ranges from the end positions.
    const changed: { start: number; end: number }[] = [];
    let shift = 0;
    for (const o of [...ops].sort((a, b) => a.range.startLineNumber - b.range.startLineNumber)) {
      const start = o.range.startLineNumber + shift;
      const newLines = o.text.split(eol).length;
      changed.push({ start, end: start + newLines - 1 });
      shift += newLines - o.old.split(eol).length;
    }
    const deco = this.ed.createDecorationsCollection(changed.map(c => ({
      range: new mod.monaco.Range(c.start, 1, c.end, 1),
      options: { isWholeLine: true, className: 'ai-edit-line', linesDecorationsClassName: 'ai-edit-gutter' },
    })));
    const timer = window.setTimeout(() => { this.aiTimers.delete(timer); deco.clear(); }, 6000);
    this.aiTimers.add(timer);
    if (changed.length) this.ed.revealLinesInCenterIfOutsideViewport(changed[0].start, changed[0].end);
    return changed.map(c => c.start === c.end ? `line ${c.start}` : `lines ${c.start}-${c.end}`).join(', ');
  }

  /** Saves without dialogs; throws a readable error (e.g. on a conflict). */
  async aiSave() {
    if (this.untitled) return;
    const m = this.ed?.getModel();
    if (!m || this.busy) throw new Error('editor not ready');
    this.saving = true;
    this.ed?.updateOptions({ readOnly: true });
    const version = m.getAlternativeVersionId();
    try {
      this.stamp = await SaveEditedFile(this.sessionId, this.path, m.getValue(), this.encoding, this.stamp, false);
    } catch (e) {
      const msg = errMsg(e);
      if (msg.startsWith('conflict:')) {
        await this.loadFromDisk(m);
        throw new Error(`${this.path} was changed on the server meanwhile (${msg.slice(9).trim()}), so the edit was NOT saved; the editor now shows the server's version. Run open_file again and redo the edit.`);
      }
      throw e;
    } finally {
      this.saving = false;
      this.ed?.updateOptions({ readOnly: false });
    }
    this.savedVersion = version;
    this.savedEncoding = this.encoding;
    this.restoredDirty = false;
    this.renderCrumb(); this.renderStatus(); this.onChange();
    hooks.editorSaved(this);
  }

  /** Current text in the editor. */
  text(): string { return this.ed?.getModel()?.getValue() ?? ''; }

  focus() { this.ed?.focus(); }

  setFontSize(size: number) { this.ed?.updateOptions({ fontSize: size }); }

  dispose() {
    this.disposed = true;
    clearTimeout(this.statTimer);
    this.aiTimers.forEach(timer => clearTimeout(timer));
    this.offCompanion?.();
    this.writingSuggestions?.dispose();
    this.writingSuggestions = null;
    const m = this.ed?.getModel();
    this.ed?.dispose();
    this.ed = null;
    m?.dispose();
    this.el.remove();
  }
}
