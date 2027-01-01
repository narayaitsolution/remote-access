// AI assistant panel. The AI CLI (Claude Code / Codex) runs locally with the
// user's own login; its tool calls arrive here, are shown to the user, need
// approval when they change something, and are executed in the visible terminal.
import { t } from './i18n';
import { keyLabel } from './keys';
import {
  AIProviders, AIReset, DeleteAIProvider, ListAIProviders, SaveAIProvider, TestAIProvider, AISend, AIStop, AIToolResult, CaptureTmux, Info, ListDir, ReadFileText, RunHidden, WriteFileText,
} from '../wailsjs/go/main/App';
import { dangerReason } from './agent';
import type { EditorView } from './editor';
import type { QuickAction } from './docai';
import { activePdf, findPdf, pdfPrefix, pdfQuickPrompt, readPdf, type OpenPdf, type PdfText } from './aipdf';
import { actionLabels, activeDocument, captureDocument, docPrefix, DOC_TOOLS, docT, DocumentChrome, documentEmptyState, documentPanes, documentTool, findDocument, openDocumentAt, shownDocumentReady, latexView, promptTranslation, quickLabel, quickMessage, summarizeDocumentTool, type DocRef, type OpenDocument } from './aidocuments';
import { applyLatexResults, attachQuickResult, renderTextResult, updateInsertLabels, type TextResult } from './airesults';
import { invalidateCompanionProviders } from './companion';
import { EventsOn } from '../wailsjs/runtime/runtime';
import type { Pane } from './pane';
import { hooks, saveSettingsSoon, store } from './state';
import { closeContextMenuWithin, confirmDialog, errMsg, fmtSize, h, openModal, promptText, toast } from './ui';
import { main } from '../wailsjs/go/models';
import { isLatex, latexContext, LATEX_IN_PLACE } from './latexai';
import { guardLatexEdit, LatexChat, latexToolRefusal, LATEX_TOOLS, type LatexChatState, type Paper } from './latexchat';

interface ProviderInfo { id: string; name: string; installed: boolean; models: string[]; defaultModel: string; kind: string }
type ToolStatus = 'approval' | 'running' | 'done' | 'denied' | 'error' | 'cancelled';
export type Item =
  | { kind: 'user'; text: string }
  | TextResult
  | { kind: 'note'; text: string; error?: boolean }
  | { kind: 'latexAudit'; text: string }
  | { kind: 'tool'; reqId: string; name: string; args: Record<string, unknown>; status: ToolStatus; output: string; open: boolean; danger?: string; papers?: Paper[]; document?: DocRef };

interface Usage { input: number; cached: number; output: number; cost: number; turns: number }

export interface Chat extends LatexChatState {
  id: string;
  pane: Pane;
  provider: string;
  items: Item[];
  busy: boolean;
  autoRead: boolean;
  autoWrite: boolean;
  /** Terminal the AI tools act on (T1 = pane, or one the AI opened). */
  work: Pane;
  /** T1, T2, … — the chat's own terminal first, then those opened by the AI. */
  terminals: Pane[];
  usage: Usage;
  lastCost: number;
  /** Antigravity: the reply message chunks are being appended to. */
  stream?: Extract<Item, { kind: 'text' }> | null;
  /** Document selected when the current message was sent. */
  document?: DocRef;
  /** PDF shown when the current message was sent. */
  pdf?: OpenPdf;
  excluded?: unknown;
  pendingAction?: QuickAction;
  message?: string;
  /** Id of the AI conversation that was given the LaTeX rules. */
  latexRulesId?: string;
  stopVersion: number;
  badgePane?: Pane;
  off: (() => void)[];
}


/** Tools that only look; everything else changes something. Both need permission. */
const READ_TOOLS = new Set(['read_screen', 'wait_for_screen', 'list_dir', 'read_file', 'open_file', 'use_terminal', 'get_document', 'list_documents']);
const LOCAL_ONLY = 'This chat is about a local document; there is no server. Only the document tools are available.';
const TOOL_LABEL: Record<string, string> = {
  latex_project: 'Proyek LaTeX', latex_build: 'Kompilasi LaTeX', search_papers: 'Cari referensi',
  get_document: 'Membaca dokumen', list_documents: 'Melihat daftar dokumen', edit_document: 'Mengedit dokumen', propose_edits: 'Mengusulkan perubahan', write_document: 'Menulis dokumen',
  read_screen: 'Membaca layar', run_command: 'Menjalankan perintah di terminal', send_keys: 'Mengetik ke layar',
  run_background: 'Menjalankan perintah (latar belakang)',
  wait_for_screen: 'Memantau layar', list_dir: 'Melihat folder', read_file: 'Membaca file', write_file: 'Menulis file',
  open_file: 'Membuka file di editor', edit_file: 'Mengedit file', open_terminal: 'Membuka terminal baru', use_terminal: 'Berpindah terminal',
};
const toolLabel = (name: string) => TOOL_LABEL[name] ? t(TOOL_LABEL[name]) : name;
const SHELLS = new Set(['bash', 'sh', 'dash', 'zsh', 'fish', 'ksh', 'tcsh', 'csh', 'ash', '-bash', '-sh', '-zsh']);

let chatSeq = 0;

export class AIPanel {
  el: HTMLElement;
  private providers: ProviderInfo[] = [];
  private chats = new Map<Pane, Chat>();
  private byId = new Map<string, Chat>();
  private pane: Pane | null = null;
  private providerSel: HTMLSelectElement;
  private modelSel: HTMLSelectElement;
  private list: HTMLElement;
  private input: HTMLTextAreaElement;
  private sendBtn: HTMLButtonElement;
  private agentChk: HTMLInputElement;
  private approvals = new Map<string, (ok: boolean | 'all') => void>();
  private documents: DocumentChrome;
  private resultEditor: EditorView | null = null;
  private shownPdf: PdfText | null = null;
  private localChat: Chat | null = null;
  private latex = new LatexChat({
    currentChat: () => this.chat(),
    activeDocument: () => this.activeDocument(),
    alive: chat => this.byId.has(chat.id),
    refresh: chat => this.refresh(chat),
    provider: () => this.provider(),
    send: (chat, doc, action, language, prompt) => this.sendQuick(chat, doc, action, language, prompt),
  });

  constructor() {
    this.providerSel = h('select', { class: 'ai-select', title: t('Penyedia AI') });
    this.modelSel = h('select', { class: 'ai-select', title: 'Model' });
    this.providerSel.addEventListener('change', () => this.onProviderChange());
    this.modelSel.addEventListener('change', () => this.onModelChange());
    this.list = h('div', { class: 'ai-list' });
    this.input = h('textarea', { class: 'ai-input', rows: 3, placeholder: t('Tanya apa saja, atau minta bantuan di server…  (Enter kirim · Shift+Enter baris baru)') });
    this.documents = new DocumentChrome(this.input, action => { void this.quickAction(action); }, () => this.updateDocumentChrome());
    this.input.addEventListener('keydown', e => {
      if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); this.send(); }
    });
    this.sendBtn = h('button', { class: 'btn primary ai-send', onclick: () => this.busy() ? this.stop() : this.send() }, t('Kirim'));
    this.agentChk = h('input', { type: 'checkbox' });
    this.agentChk.addEventListener('change', () => {
      store.settings.aiAgentMode = this.agentChk.checked;
      saveSettingsSoon();
      toast(this.agentChk.checked
        ? t('Mode Agen aktif: AI mengerjakan tugas langsung di layar dan tindakan disetujui otomatis (kecuali yang berbahaya).')
        : t('Mode Agen mati: AI kembali minta izin dan tidak menyentuh layar tanpa diminta.'), 'success');
      this.render();
    });
    const newBtn = h('button', { class: 'icon-btn', title: t('Mulai percakapan baru'), html: '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>', onclick: () => this.newChat() });
    const closeBtn = h('button', { class: 'icon-btn', html: '&times;', onclick: () => this.toggle(false) });
    const paintClose = () => { closeBtn.title = t('Tutup panel AI ({0})', keyLabel('toggle_ai')); };
    paintClose();
    window.addEventListener('rt:keys', paintClose);
    const resizer = h('div', { class: 'ai-resizer' });
    this.el = h('div', { class: 'ai-panel' },
      resizer,
      h('div', { class: 'ai-head' },
        h('span', { class: 'ai-title' }, 'AI'), this.providerSel, this.modelSel, h('span', { class: 'ai-spacer' }),
        h('button', { class: 'icon-btn', title: t('Kelola provider AI (OpenAI-compatible: URL + API key)'), html: '&#9881;', onclick: () => this.manageProviders() }),
        newBtn, closeBtn),
      this.installHint, this.list,
      h('div', { class: 'ai-foot' },
        this.documents.context, this.documents.actions,
        this.input,
        h('div', { class: 'ai-foot-row' },
          h('div', { class: 'ai-autos' },
            h('label', { class: 'ai-auto ai-agent', title: t('Mode Agen: AI mengerjakan tugas langsung di layar utama (mencari, membuka & mengedit file, menguji sampai bebas error, lalu melapor). Tindakan disetujui otomatis, kecuali yang berbahaya (hapus data, restart service, firewall, dll.).') }, this.agentChk, t('Mode Agen'))),
          this.sendBtn)));
    this.el.addEventListener('focusin', () => this.updateDocumentChrome());
    this.el.addEventListener('keyup', () => this.updateDocumentChrome());
    this.setupResize(resizer);
    this.applyVisibility();
    window.addEventListener('pagehide', () => {
      this.documents.stopWatching();
      closeContextMenuWithin(this.list);
    }, { once: true });

    EventsOn('ai:tool', (ev: { reqId: string; chatId: string; name: string; args: unknown }) => this.onTool(ev));
    EventsOn('ai:toolCancel', (reqId: string) => this.onToolCancel(reqId));
    this.init();
  }

  /** Reloads providers after programs were installed or providers edited. */
  reloadProviders() { this.init(); }

  private async init() {
    this.providers = (await AIProviders()) as unknown as ProviderInfo[];
    invalidateCompanionProviders();
    const s = store.settings;
    s.aiModels = s.aiModels || {};
    const opt = (p: ProviderInfo) => h('option', { value: p.id, disabled: !p.installed }, p.name + (p.installed ? '' : t(' (tidak terpasang)')));
    const cli = this.providers.filter(p => p.kind !== 'openai');
    const api = this.providers.filter(p => p.kind === 'openai');
    this.providerSel.replaceChildren(...cli.map(opt),
      ...(api.length ? [h('optgroup', { label: 'OpenAI-compatible' }, ...api.map(opt))] : []));
    const usable = this.providers.find(p => p.id === s.aiProvider && p.installed) || this.providers.find(p => p.installed);
    if (usable) this.providerSel.value = usable.id;
    const missing = cli.filter(p => !p.installed);
    this.installHint.replaceChildren(...(missing.length ? [
      h('span', {}, t('{0} belum terpasang. ', missing.map(p => p.name).join(' & '))),
      h('button', { class: 'link', onclick: () => hooks.showSetup(missing[0].id) }, t('Pasang…'))] : []));
    this.installHint.classList.toggle('hidden', !missing.length);
    this.fillModels();
    this.render();
  }
  private installHint = h('div', { class: 'ai-install-hint hidden' });

  /** Dialog to add/edit/delete OpenAI-compatible providers (URL + API key). */
  private async manageProviders() {
    const listEl = h('div', { class: 'prov-list' });
    const refresh = async () => {
      const provs = await ListAIProviders();
      listEl.replaceChildren(...(provs.length ? provs.map(p => h('div', { class: 'prov-row' },
        h('div', { class: 'prov-text' }, h('b', {}, p.name), h('small', {}, p.baseUrl + (p.hasKey ? t(' · API key tersimpan') : t(' · tanpa API key')))),
        h('button', { class: 'btn small', onclick: async () => { if (await editProvider(p)) { await refresh(); } } }, 'Edit'),
        h('button', { class: 'btn small danger', onclick: async () => {
          if (await confirmDialog(t('Hapus provider'), t('Hapus "{0}"?', p.name), t('Hapus'), true)) { await DeleteAIProvider(p.id); await refresh(); }
        } }, t('Hapus')))) : [h('div', { class: 'muted' }, t('Belum ada provider tambahan.'))]));
    };
    await refresh();
    const body = h('div', { class: 'form' },
      h('div', { class: 'modal-text' }, t('Tambahkan layanan AI yang memakai API OpenAI (chat/completions): OpenAI, OpenRouter, Groq, DeepSeek, Together, Mistral, Ollama/LM Studio lokal, dll. Modelnya akan muncul di pilihan model panel AI.')),
      listEl,
      h('button', { class: 'btn', onclick: async () => { if (await editProvider(null)) await refresh(); } }, t('+ Tambah provider')));
    await openModal(t('Provider AI'), body, [{ label: t('Tutup'), value: 'close', primary: true }]);
    await this.init();
  }

  // ---------- panel chrome ----------
  applyVisibility() {
    const visible = store.settings.aiVisible;
    this.el.classList.toggle('hidden', !visible);
    this.el.style.width = (store.settings.aiWidth || 400) + 'px';
    this.documents.watch(visible);
    if (!visible) closeContextMenuWithin(this.list);
  }

  toggle(show = !store.settings.aiVisible) {
    store.settings.aiVisible = show;
    this.applyVisibility();
    saveSettingsSoon();
    setTimeout(() => hooks.allPanes().forEach(p => p.refit()), 0);
    if (show) setTimeout(() => this.input.focus(), 0);
    else hooks.activePane()?.focus();
  }

  private setupResize(handle: HTMLElement) {
    handle.addEventListener('mousedown', e => {
      e.preventDefault();
      const startX = e.clientX, startW = this.el.offsetWidth;
      const move = (ev: MouseEvent) => {
        store.settings.aiWidth = Math.max(280, Math.min(900, startW - (ev.clientX - startX)));
        this.el.style.width = store.settings.aiWidth + 'px';
      };
      const up = () => {
        window.removeEventListener('mousemove', move);
        window.removeEventListener('mouseup', up);
        document.body.classList.remove('resizing');
        saveSettingsSoon();
        hooks.allPanes().forEach(p => p.refit());
      };
      document.body.classList.add('resizing');
      window.addEventListener('mousemove', move);
      window.addEventListener('mouseup', up);
    });
  }

  private provider(): string { return this.providerSel.value || 'claude'; }

  private fillModels() {
    const p = this.providers.find(x => x.id === this.provider());
    if (!p) return;
    const chosen = store.settings.aiModels[p.id] || p.defaultModel;
    const models = [...p.models];
    if (chosen && !models.includes(chosen)) models.unshift(chosen);
    this.modelSel.replaceChildren(
      ...models.map(m => h('option', { value: m }, m || '(default)')),
      h('option', { value: '__custom' }, t('Model lain…')));
    this.modelSel.value = chosen;
  }

  private onProviderChange() {
    store.settings.aiProvider = this.provider();
    saveSettingsSoon();
    this.fillModels();
    const c = this.chat();
    if (c && c.items.length && c.provider !== this.provider()) {
      this.note(c, t('Penyedia diganti ke {0}. Percakapan baru dimulai untuk penyedia ini.', this.providerName()));
    }
    this.render();
  }

  private async onModelChange() {
    let m = this.modelSel.value;
    if (m === '__custom') {
      const v = await promptText(t('Model lain'), t('Nama model untuk {0}', this.providerName()));
      if (!v) { this.fillModels(); return; }
      m = v;
    }
    store.settings.aiModels[this.provider()] = m;
    saveSettingsSoon();
    this.fillModels();
  }

  private providerName() { return this.providers.find(p => p.id === this.provider())?.name || this.provider(); }

  // ---------- chats ----------
  /** Called when the focused pane changes. */
  bind(p: Pane) {
    const changed = this.pane !== p;
    this.pane = p;
    if (changed) this.documents.takeExclusion();
    this.updateDocumentChrome();
    this.render();
  }

  private activeDocument(): OpenDocument | null {
    return activeDocument(this.chat()?.pane ?? this.pane);
  }

  private activePdf(): OpenPdf | null {
    return activePdf(this.chat()?.pane ?? this.pane);
  }

  private updateDocumentChrome() {
    const doc = store.settings.aiVisible ? this.activeDocument() : null;
    const open = store.settings.aiVisible ? this.activePdf() : null;
    this.documents.update(doc, !!this.pane?.local, open);
    const editor = doc?.editor ?? null;
    const pdf = open?.pdf ?? null;
    if (editor !== this.resultEditor || pdf !== this.shownPdf) {
      this.resultEditor = editor;
      this.shownPdf = pdf;
      this.render();
    }
    if (editor) updateInsertLabels(this.list, editor);
  }

  async quickAction(action: QuickAction) {
    if (this.busy()) {
      toast(t('AI masih bekerja; tunggu atau tekan Stop'));
      return;
    }
    await shownDocumentReady();
    const pdf = this.activePdf();
    if (pdf) {
      await this.pdfAction(pdf, action);
      return;
    }
    const doc = this.activeDocument();
    if (!doc) {
      toast(docT('Buka dokumen teks terlebih dahulu'));
      return;
    }
    this.toggle(true);
    let targetLanguage = '';
    if (action === 'translate') {
      const target = await promptTranslation();
      if (!target) return;
      targetLanguage = target;
    }
    const live = this.activeDocument();
    if (!live || live.editor !== doc.editor || (action.startsWith('latex') && !isLatex(live.editor.language))) {
      toast(docT('Dokumen aktif berubah; coba lagi'), 'error');
      return;
    }
    const chat = this.chat(true);
    if (!chat || chat.busy) {
      toast(t('AI masih bekerja; tunggu atau tekan Stop'));
      return;
    }
    const snapshot = captureDocument(live);
    if (await this.latex.quickAction(chat, snapshot, action, targetLanguage)) return;
    if (chat.busy || this.chat() !== chat || this.activeDocument()?.editor !== live.editor) return;
    await this.sendQuick(chat, snapshot, action, targetLanguage);
  }

  private async pdfAction(open: OpenPdf, action: QuickAction) {
    const language = action === 'translate' ? await promptTranslation() : '';
    if (language === null) return;
    const prompt = pdfQuickPrompt(open, action, language);
    if (!prompt) return;
    if (this.activePdf()?.pdf !== open.pdf) {
      toast(docT('Dokumen aktif berubah; coba lagi'), 'error');
      return;
    }
    this.toggle(true);
    const chat = this.chat(true);
    if (!chat || chat.busy) return;
    this.documents.takeExclusion();
    chat.document = undefined;
    chat.pendingAction = undefined;
    chat.excluded = undefined;
    chat.pdf = open;
    this.updateDocumentChrome();
    await this.sendMessage(chat, prompt, `${actionLabels()[action]}: ${open.pdf.fileName}`);
  }

  private async sendQuick(chat: Chat, doc: DocRef, action: QuickAction, language: string, prompt?: string) {
    chat.document = doc;
    chat.pdf = undefined;
    chat.pendingAction = action;
    chat.excluded = undefined;
    this.documents.takeExclusion();
    this.updateDocumentChrome();
    await this.sendMessage(chat, prompt ?? quickMessage(doc, action, language), quickLabel(doc, action));
  }

  private chat(create = false): Chat | null {
    const p = this.pane;
    if (!p) return null;
    let c = p.local ? this.localChat : this.chats.get(p);
    if (!c && create) {
      c = { id: `c${++chatSeq}`, pane: p, work: p, terminals: [p], provider: this.provider(), items: [], busy: false, autoRead: false, autoWrite: false,
        usage: { input: 0, cached: 0, output: 0, cost: 0, turns: 0 }, lastCost: 0, stopVersion: 0, off: [] };
      this.chats.set(p, c);
      if (p.local) this.localChat = c;
      this.byId.set(c.id, c);
      this.listen(c);
    }
    return c ?? null;
  }

  private listen(c: Chat) {
    c.off.push(EventsOn('ai:line:' + c.id, (line: string) => this.onLine(c, line)));
    c.off.push(EventsOn('ai:state:' + c.id, (st: { running: boolean; error?: string; stopped?: boolean }) => {
      if (!st.running) {
        if (st.error) this.note(c, t('AI berhenti: ') + st.error, true);
        if (st.stopped) this.note(c, t('Dihentikan.'));
        if (!c.busy) return;
        const completed = (c.provider === 'codex' || c.sectionTurnCompleted === true) && !st.error && !st.stopped;
        c.sectionTurnCompleted = undefined;
        this.setBusy(c, false, completed);
      }
    }));
  }

  private busy() { return !!this.chat()?.busy; }

  private setBusy(c: Chat, busy: boolean, completed = false) {
    c.busy = busy;
    c.pane.el.classList.toggle('ai-active', busy);
    if (!busy) {
      if (completed && c.paperSent) c.paperGiven = c.paperSent;
      c.paperSent = undefined;
      if (completed && c.pendingAction && c.document) {
        attachQuickResult(c.items, c.document, c.pendingAction);
      }
      const action = c.pendingAction;
      c.pendingAction = undefined;
      c.stream = null;
      if (this.latex.nextSection(c, action, completed)) return;
      if (completed && action && c.document && isLatex(c.document.editor.language)) void this.applyLatex(c, c.document);
    }
    if (!busy) this.paneStatus(c, '');
    else this.paneStatus(c, t('AI sedang bekerja…'));
    hooks.paneChanged(c.pane);
    if (c === this.chat()) this.render();
  }

  private async applyLatex(c: Chat, doc: DocRef) {
    await doc.editor.whenReady();
    if (c.busy || !this.byId.has(c.id) || !documentPanes(c.pane).includes(doc.pane)) return;
    try {
      if (applyLatexResults(c.items, doc)) toast(docT('Diterapkan di editor; belum disimpan'), 'success');
    } catch (error) {
      toast(errMsg(error), 'error');
    }
    this.refresh(c);
  }

  newChat() {
    const c = this.chat();
    if (!c) return;
    AIReset(c.id);
    this.forget(c);
    if (this.localChat === c) this.localChat = null;
    c.pane.el.classList.remove('ai-active');
    this.render();
    this.input.focus();
  }

  private forget(c: Chat) {
    for (const it of c.items) if (it.kind === 'tool') this.approvals.get(it.reqId)?.(false);
    c.off.forEach(off => off());
    this.paneStatus(c, '');
    c.pane.el.classList.remove('ai-active');
    for (const [k, v] of this.chats) if (v === c) this.chats.delete(k);
    this.byId.delete(c.id);
  }

  /** Forget the chat of a pane that is being closed. */
  disposePane(p: Pane) {
    const c = this.chats.get(p);
    if (!c) return;
    if (p !== c.pane) {
      // A terminal the AI opened: the chat goes on in the user's terminal.
      this.chats.delete(p);
      c.terminals = c.terminals.filter(t => t !== p);
      if (c.work === p) c.work = c.pane;
      return;
    }
    AIReset(c.id);
    this.forget(c);
  }

  private async send() {
    if (!this.input.value.trim()) return;
    await shownDocumentReady();
    const text = this.input.value.trim();
    if (!text) return;
    const p = this.pane;
    if (!p) return;
    const c = this.chat(true);
    if (!c) return;
    if (c.busy && (c.document || c.pdf || c.pendingAction || this.activeDocument() || this.activePdf() || c.provider !== 'claude' || this.provider() !== 'claude')) { toast(t('AI masih bekerja; tunggu atau tekan Stop')); return; }
    this.input.value = '';
    const shown = this.activeDocument();
    const shownPdf = this.activePdf();
    const excluded = this.documents.takeExclusion();
    const active = excluded ? null : shown;
    c.excluded = excluded ? shown?.editor ?? shownPdf?.pdf : undefined;
    c.pdf = excluded ? undefined : shownPdf ?? undefined;
    this.updateDocumentChrome();
    c.pendingAction = undefined;
    if (active) {
      const doc = captureDocument(active);
      c.document = doc;
      const selectionNote = doc.selection && doc.selection.text.length > 30000
        ? '[Selection omitted because it exceeds 30000 characters; use get_document.]\n' : '';
      const inPlace = isLatex(doc.editor.language) ? LATEX_IN_PLACE : '';
      await this.sendMessage(c, docPrefix(doc) + inPlace + selectionNote + text, text);
    } else {
      c.document = undefined;
      await this.sendMessage(c, c.pdf ? pdfPrefix(c.pdf) + text : text, text);
    }
  }

  private async sendMessage(c: Chat, text: string, shown: string) {
    c.message = shown;
    c.document?.editor.suggestions?.setScope(c.document.offsets);
    const p = c.pane;
    if (c.provider !== this.provider()) {
      const oldId = c.id;
      c.off.forEach(off => off());
      c.off = [];
      this.byId.delete(oldId);
      c.id = `c${++chatSeq}`;
      c.provider = this.provider();
      this.byId.set(c.id, c);
      this.listen(c);
      void AIReset(oldId);
    }
    if (c.busy && this.provider() !== 'claude') { toast(t('AI masih bekerja; tunggu atau tekan Stop')); return; }
    c.items.push({ kind: 'user', text: shown });
    this.setBusy(c, true);
    const stopVersion = c.stopVersion;
    // Chat works without a server; the context just tells the AI what is available.
    const prof = p.profile;
    const context = p.local
      ? 'The user is editing local documents in the built-in text editor; no server is connected. Only the document tools work.'
      : prof?.type === 'desktop'
      ? `The user is viewing a graphical remote desktop (${prof.name}), not a terminal. Document tools work on open editors without the terminal.`
      : prof
      ? `The user's terminal is an SSH session to server "${prof.name}" (${prof.user}@${prof.host}:${prof.port}). Document tools get_document, list_documents, edit_document and write_document work on open editors without the terminal.`
      : `The user's terminal is not connected to any server yet, so the terminal tools are unavailable; document tools still work on open editors.`;
    let live = '';
    const w = c.work.connected ? c.work : p;
    if (!p.local && w.connected && !w.desk) {
      try {
        const info = await Info(w.sessionId);
        const name = `T${c.terminals.indexOf(w) + 1 || 1}`;
        live = `[Working terminal ${name}: ${info.tmux ? `tmux session "${info.tmux}"` : 'plain shell'}, foreground program: ${info.cmd || '?'}, directory: ${info.cwd || '?'}` +
          (c.terminals.length > 1 ? `; terminals: ${c.terminals.map((t, i) => `T${i + 1}${t === c.work ? ' (working)' : ''}`).join(', ')}` : '') + ']\n';
      } catch { /* not critical */ }
    } else if (!p.local && prof && !w.desk) {
      live = '[Terminal currently disconnected]\n';
    }
    if (store.settings.aiAgentMode && prof && prof.type !== 'desktop') live = '[AGENT MODE]\n' + live;
    try {
      if (!this.byId.has(c.id) || stopVersion !== c.stopVersion || !c.busy) return;
      let rules = '';
      if (c.document && isLatex(c.document.editor.language) && c.latexRulesId !== c.id) {
        const { document: doc } = c;
        rules = latexContext(doc.original, latexView(doc)?.mainFile || doc.editor.path, doc.section ? undefined : doc.selection?.text) + '\n';
        c.latexRulesId = c.id;
      }
      await AISend(c.id, c.provider, store.settings.aiModels[c.provider] || this.modelSel.value || '', live + rules + text, context);
    } catch (e) {
      this.note(c, t('Gagal mengirim: ') + String(e), true);
      this.setBusy(c, false);
    }
  }

  private async stop() {
    const c = this.chat();
    if (!c) return;
    c.pendingAction = undefined;
    c.sectionQueue = undefined;
    c.sectionTurnCompleted = undefined;
    const version = ++c.stopVersion;
    const count = c.items.length;
    for (const [reqId, resolve] of this.approvals) {
      const item = this.findTool(reqId);
      if (item && item.chat === c) resolve(false);
    }
    await AIStop(c.id);
    if (this.byId.has(c.id) && c.stopVersion === version && c.items.length === count && c.busy) this.setBusy(c, false);
  }

  private note(c: Chat, text: string, error = false) {
    c.items.push({ kind: 'note', text, error });
    if (c === this.chat()) this.render();
  }

  private addText(c: Chat, text: string): Extract<Item, { kind: 'text' }> {
    const item: Extract<Item, { kind: 'text' }> = { kind: 'text', text };
    c.items.push(item);
    return item;
  }

  // ---------- CLI output ----------
  private onLine(c: Chat, line: string) {
    let ev: any;
    try { ev = JSON.parse(line); } catch { return; }
    if (c.provider === 'claude') this.onClaude(c, ev);
    else if (c.provider === 'codex') this.onCodex(c, ev);
    else if (c.provider === 'antigravity') this.onAntigravity(c, ev);
    else this.onOpenAI(c, ev);
    if (c === this.chat()) this.render();
  }

  private onClaude(c: Chat, ev: any) {
    switch (ev.type) {
      case 'assistant':
        for (const part of ev.message?.content || []) {
          if (part.type === 'text' && typeof part.text === 'string' && part.text.trim()) this.addText(c, part.text);
        }
        break;
      case 'result': {
        const u = ev.usage || {};
        c.usage.input += (u.input_tokens || 0) + (u.cache_creation_input_tokens || 0);
        c.usage.cached += u.cache_read_input_tokens || 0;
        c.usage.output += u.output_tokens || 0;
        c.usage.turns++;
        const cost = Number(ev.total_cost_usd || 0);
        // total_cost_usd may be cumulative for the running process; count only the increase.
        c.usage.cost += cost >= c.lastCost ? cost - c.lastCost : cost;
        c.lastCost = cost;
        if (ev.is_error && ev.result) this.note(c, String(ev.result), true);
        this.setBusy(c, false, !ev.is_error);
        break;
      }
    }
  }

  private onOpenAI(c: Chat, ev: any) {
    switch (ev.type) {
      case 'oa.text': this.addText(c, String(ev.text ?? '')); break;
      case 'oa.usage': {
        const u = ev.usage || {};
        const cached = u.prompt_tokens_details?.cached_tokens || 0;
        c.usage.input += Math.max(0, (u.prompt_tokens || 0) - cached);
        c.usage.cached += cached;
        c.usage.output += u.completion_tokens || 0;
        c.usage.turns++;
        break;
      }
      case 'oa.done':
        if (c.sectionQueue) c.sectionTurnCompleted = true;
        else this.setBusy(c, false, true);
        break;
    }
  }

  /** Antigravity (agy over ACP): the reply streams in small chunks. */
  private onAntigravity(c: Chat, ev: any) {
    switch (ev.type) {
      case 'agy.update': {
        const u = ev.update || {};
        if (u.sessionUpdate === 'agent_message_chunk' && u.content?.type === 'text' && u.content.text) {
          const last = c.items[c.items.length - 1];
          if (last && last.kind === 'text' && last === c.stream) last.text += u.content.text;
          else { c.stream = this.addText(c, u.content.text); }
        } else if (u.sessionUpdate === 'tool_call') {
          c.stream = null; // text after a tool call is a new message
        }
        break;
      }
      case 'agy.blocked':
        c.stream = null;
        this.note(c, t('Antigravity mencoba memakai alat di komputer lokal (bukan server) dan ditolak: {0}', ev.title), true);
        break;
      case 'agy.done': {
        c.stream = null;
        const u = ev.result?.usage || {};
        c.usage.input += Math.max(0, (u.inputTokens || 0) - (u.cachedReadTokens || 0));
        c.usage.cached += u.cachedReadTokens || 0;
        c.usage.output += (u.outputTokens || 0) + (u.thoughtTokens || 0);
        c.usage.turns++;
        if (ev.result?.stopReason === 'refusal') this.note(c, t('Model menolak menjawab permintaan ini.'), true);
        else if (ev.result?.stopReason === 'max_tokens' || ev.result?.stopReason === 'max_turn_requests') this.note(c, t('Jawaban terpotong karena batas model.'), true);
        const completed = !['refusal', 'max_tokens', 'max_turn_requests', 'cancelled'].includes(ev.result?.stopReason);
        if (c.sectionQueue) c.sectionTurnCompleted = completed;
        else this.setBusy(c, false, completed);
        break;
      }
    }
  }

  private onCodex(c: Chat, ev: any) {
    switch (ev.type) {
      case 'item.completed': {
        const it = ev.item || {};
        if (it.type === 'agent_message' && it.text) this.addText(c, String(it.text));
        else if (it.type === 'command_execution') this.note(c, t('Codex menjalankan perintah di komputer lokal (bukan server): {0}', it.command), true);
        else if (it.type === 'mcp_tool_call' && it.status === 'failed' && it.error?.message) this.note(c, t('Alat gagal: ') + it.error.message, true);
        else if (it.type === 'error' && it.message) this.note(c, it.message, true);
        break;
      }
      case 'turn.completed': {
        const u = ev.usage || {};
        c.usage.input += Math.max(0, (u.input_tokens || 0) - (u.cached_input_tokens || 0));
        c.usage.cached += u.cached_input_tokens || 0;
        c.usage.output += (u.output_tokens || 0);
        c.usage.turns++;
        break;
      }
      case 'turn.failed':
      case 'error':
        this.note(c, ev.error?.message || ev.message || 'Codex error', true);
        break;
    }
  }

  // ---------- tool calls ----------
  private findTool(reqId: string): { chat: Chat; item: Extract<Item, { kind: 'tool' }> } | null {
    for (const c of this.byId.values()) {
      for (const it of c.items) if (it.kind === 'tool' && it.reqId === reqId) return { chat: c, item: it };
    }
    return null;
  }

  private onToolCancel(reqId: string) {
    this.approvals.get(reqId)?.(false);
    const f = this.findTool(reqId);
    if (f && (f.item.status === 'running' || f.item.status === 'approval')) {
      f.item.status = 'cancelled';
      this.paneStatus(f.chat, f.chat.busy ? t('AI sedang bekerja…') : '');
      if (f.chat === this.chat()) this.render();
    }
  }

  private async onTool(ev: { reqId: string; chatId: string; name: string; args: unknown }) {
    const c = this.byId.get(ev.chatId);
    const reply = (text: string, isError = false) => AIToolResult(ev.reqId, isError, text);
    if (!c) { reply(t('Chat tidak ditemukan'), true); return; }
    let raw: unknown;
    try { raw = typeof ev.args === 'string' ? JSON.parse(ev.args || '{}') : (ev.args || {}); }
    catch { reply('Invalid tool arguments: expected JSON.', true); return; }
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) { reply('Invalid tool arguments: expected object.', true); return; }
    const args = raw as Record<string, unknown>;
    if (LATEX_TOOLS.has(ev.name)) {
      const item: Extract<Item, { kind: 'tool' }> = { kind: 'tool', reqId: ev.reqId, name: ev.name, args, status: 'running', output: '', open: false, document: c.document };
      c.items.push(item);
      this.refresh(c);
      try {
        item.output = await this.latex.tool(c, item);
        if (!this.byId.has(c.id) || item.status !== 'running') return;
        item.status = 'done';
        reply(item.output);
      } catch (error) {
        if (!this.byId.has(c.id) || item.status !== 'running') return;
        item.status = 'error';
        item.output = errMsg(error);
        reply(item.output, true);
      }
      this.refresh(c);
      return;
    }
    const newDocument = ev.name === 'write_document' && args.mode === 'new';
    const refusal = latexToolRefusal(c, ev.name, args);
    if (refusal) {
      reply(refusal, true);
      return;
    }
    if (c.pane.local && !DOC_TOOLS.has(ev.name)) {
      c.items.push({ kind: 'tool', reqId: ev.reqId, name: ev.name, args, status: 'error', output: LOCAL_ONLY, open: false });
      this.refresh(c);
      reply(LOCAL_ONLY, true);
      return;
    }
    const item: Extract<Item, { kind: 'tool' }> = { kind: 'tool', reqId: ev.reqId, name: ev.name, args, status: 'running', output: '', open: false };
    c.items.push(item);
    if (c.pendingAction && !['get_document', 'list_documents', 'propose_edits'].includes(ev.name)) {
      item.status = 'denied';
      item.output = 'This writing action returns its result in chat. Use only document read tools.';
      this.refresh(c);
      reply(item.output, true);
      return;
    }
    if (!c.work.connected && c.work !== c.pane && !DOC_TOOLS.has(ev.name)) c.work = c.pane;
    const p = DOC_TOOLS.has(ev.name) ? c.pane : c.work;
    if (!DOC_TOOLS.has(ev.name) && (!p.connected || !p.term)) {
      item.status = 'error'; item.output = t('Terminal tidak terhubung');
      this.refresh(c);
      reply('The terminal is not connected to the server right now.', true);
      return;
    }
    let doc: OpenDocument | undefined;
    let pdf: PdfText | undefined;
    if (DOC_TOOLS.has(ev.name) && ev.name !== 'list_documents' && !newDocument) {
      try {
        pdf = findPdf(c, args.document);
        if (pdf && ev.name !== 'get_document') throw new Error('A PDF is read-only. Put the text in the chat or in a new document (write_document, mode new).');
        if (!pdf) {
          await shownDocumentReady();
          doc = findDocument(c, args);
        }
      }
      catch (e) {
        item.status = 'error'; item.output = errMsg(e);
        this.refresh(c);
        reply(item.output, true);
        return;
      }
    }
    let guarded: ReturnType<typeof guardLatexEdit>;
    try {
      guarded = guardLatexEdit(doc, ev.name, args);
    } catch (error) {
      item.status = 'error';
      item.output = errMsg(error);
      this.refresh(c);
      reply(item.output, true);
      return;
    }
    const isRead = READ_TOOLS.has(ev.name);
    const agent = store.settings.aiAgentMode;
    const danger = guarded?.approval || (agent ? dangerReason(ev.name, args) : '');
    const needsApproval = !agent && ev.name !== 'propose_edits' && (isRead ? !c.autoRead : !c.autoWrite);
    if (danger || needsApproval) {
      item.status = 'approval';
      this.refresh(c);
      if (!store.settings.aiVisible) this.toggle(true);
      const decision = await this.askApproval(c, item, danger);
      if (!this.byId.has(c.id)) return;
      if ((item.status as ToolStatus) === 'cancelled') return; // CLI gave up meanwhile
      if (decision === false) {
        item.status = 'denied';
        this.paneStatus(c, c.busy ? t('AI sedang bekerja…') : '');
        this.refresh(c);
        reply('The user denied this action. Do not retry it; ask the user how to proceed.', true);
        return;
      }
      if (decision === 'all') {
        if (isRead) c.autoRead = true; else c.autoWrite = true;
        this.render();
      }
      item.status = 'running';
    }
    this.paneStatus(c, `AI: ${toolLabel(ev.name)}${ev.name === 'run_command' ? ' — ' + String(args.command).slice(0, 80) : ''}`, DOC_TOOLS.has(ev.name));
    this.refresh(c);
    try {
      if (guarded && doc?.editor.text() !== guarded.before) {
        throw new Error(t('Dokumen berubah saat menunggu izin; minta perubahan lagi'));
      }
      if (agent && ['read_screen', 'run_command', 'send_keys', 'wait_for_screen'].includes(ev.name)) hooks.revealPane(p);
      let out: string;
      if (pdf) out = await readPdf(pdf, args);
      else if (DOC_TOOLS.has(ev.name)) out = await documentTool(c, ev.name, args, doc);
      else out = await this.execTool(c, p, ev.name, args);
      item.status = 'done';
      item.output = out;
      reply(out || '(no output)');
    } catch (e) {
      item.status = 'error';
      item.output = errMsg(e);
      reply(item.output, true);
    }
    if (!this.byId.has(c.id)) return;
    this.paneStatus(c, c.busy ? t('AI sedang bekerja…') : '', DOC_TOOLS.has(ev.name));
    this.refresh(c);
  }

  private refresh(c: Chat) { if (c === this.chat()) this.render(); }


  /** Approval shown in the panel; outside agent mode also on the terminal itself.
   *  In agent mode the main screen is for actions only. */
  private askApproval(c: Chat, item: Extract<Item, { kind: 'tool' }>, danger = ''): Promise<boolean | 'all'> {
    return new Promise(resolve => {
      const bar = h('div', { class: 'ai-approve-bar' + (danger ? ' danger' : '') },
        h('div', { class: 'ai-approve-title' }, danger ? t('⚠ Tindakan berisiko ({0}). Izinkan?', danger) : t('AI meminta izin: {0}', toolLabel(item.name))),
        h('pre', { class: 'ai-approve-cmd' }, summarize(item.name, item.args, 600)),
        h('div', { class: 'ai-approve-btns' },
          h('button', { class: 'btn', onclick: () => done(false) }, t('Tolak')),
          danger ? null : h('button', { class: 'btn', onclick: () => done('all') }, READ_TOOLS.has(item.name) ? t('Izinkan semua baca') : t('Izinkan semua perubahan')),
          h('button', { class: 'btn primary' + (danger ? ' danger' : ''), onclick: () => done(true) }, t('Izinkan'))));
      const agent = store.settings.aiAgentMode;
      if (!agent) {
        const target = this.approvalPane(c, item.name);
        if (danger && !DOC_TOOLS.has(item.name)) hooks.revealPane(target);
        target.el.append(bar);
        this.paneStatus(c, t('AI menunggu izin Anda'), DOC_TOOLS.has(item.name));
      }
      const done = (v: boolean | 'all') => {
        this.approvals.delete(item.reqId);
        bar.remove();
        resolve(v);
      };
      this.approvals.set(item.reqId, done);
      item.danger = danger;
      this.refresh(c);
      if (agent) this.list.querySelector('.ai-tool.approval')?.scrollIntoView({ block: 'nearest' });
    });
  }

  private approvalPane(c: Chat, name = ''): Pane {
    if (c.pane.local || DOC_TOOLS.has(name)) {
      const active = hooks.activePane();
      if (active?.editorSrc === c.pane && (active.editor?.peekEditor?.() || active.editor?.pdfText?.())) return active;
      if (c.document && documentPanes(c.pane).includes(c.document.pane)) return c.document.pane;
      return c.pane;
    }
    return c.work;
  }

  private paneStatus(c: Chat, text: string, documentTool = false) {
    const target = this.approvalPane(c, documentTool ? 'get_document' : '');
    if (c.badgePane && (c.badgePane !== target || !text)) {
      c.badgePane.el.querySelector('.ai-badge')?.remove();
      if (c.badgePane !== c.pane) c.badgePane.el.classList.remove('ai-active');
      c.badgePane = undefined;
    }
    for (const p of c.terminals) if (p !== target) p.el.querySelector('.ai-badge')?.remove();
    if (c.document && c.document.pane !== target) c.document.pane.el.querySelector('.ai-badge')?.remove();
    let badge = target.el.querySelector<HTMLElement>('.ai-badge');
    if (!text) { badge?.remove(); return; }
    c.badgePane = target;
    if (target !== c.pane) target.el.classList.toggle('ai-active', c.busy);
    if (!badge) { badge = h('div', { class: 'ai-badge' }); target.el.append(badge); }
    badge.textContent = text;
  }

  private termName(c: Chat, p: Pane) { return `T${c.terminals.indexOf(p) + 1}`; }

  private termList(c: Chat): string {
    return c.terminals.map((t, i) => `T${i + 1}${i === 0 ? ' (user\'s terminal)' : ' (opened by you)'}: ${t.title}${t.connected ? '' : ' — disconnected'}${t === c.work ? '  ← working terminal' : ''}`).join('\n');
  }

  /** A terminal at a shell prompt to type a command in: the working one if it
   *  is free, else another one of this chat, else a new tab. The AI's working
   *  terminal does not change. */
  private async shellPane(c: Chat, p: Pane): Promise<Pane> {
    for (const term of new Set([p, ...c.terminals])) {
      if (!term.connected || !term.term) continue;
      const fg = await foreground(term);
      if (!fg || SHELLS.has(fg)) { hooks.revealPane(term); return term; }
    }
    let dir = '';
    try { dir = (await Info(p.sessionId)).cwd || ''; } catch { /* home */ }
    const term = await hooks.openAITerminal(c.pane, dir);
    c.terminals.push(term);
    this.chats.set(term, c);
    this.render();
    await sleep(1200); // let the shell print its prompt
    return term;
  }

  /** Shows on the main screen what a file tool is looking at. The result comes
   *  from the tool itself, so a failure here is not an error. */
  private async showCommand(c: Chat, p: Pane, command: string) {
    try { await runCommand(await this.shellPane(c, p), command, 15); } catch { /* display only */ }
  }

  /** Opens path in a visible editor tab and returns its code editor. */
  private async editorFor(c: Chat, path: string) {
    const pane = await hooks.openEditor(c.pane, path);
    const view = pane?.editor;
    if (!view) throw new Error(`Could not open ${path} in the editor (missing, binary, larger than 5 MB, or no permission).`);
    const ed = view.codeEditor?.();
    if (!ed) throw new Error(`${path} is not a text file; it cannot be edited in the editor.`);
    return ed;
  }

  private async execTool(c: Chat, p: Pane, name: string, a: Record<string, unknown>): Promise<string> {
    switch (name) {
      case 'open_terminal': {
        let dir = String(a.directory || '');
        if (!dir) { try { dir = (await Info(c.pane.sessionId)).cwd || ''; } catch { /* home */ } }
        const t = await hooks.openAITerminal(c.pane, dir);
        c.terminals.push(t);
        this.chats.set(t, c);
        c.work = t;
        this.render();
        await sleep(1200); // let the shell print its prompt
        return `Opened ${this.termName(c, t)} in a new tab; it is now your working terminal. Use use_terminal("T1") to go back to the user's terminal.\nTerminals:\n${this.termList(c)}\n\nScreen of ${this.termName(c, t)}:\n${await readScreen(t, 0)}`;
      }
      case 'use_terminal': {
        const n = Number(String(a.terminal || '').replace(/^T/i, ''));
        const t = c.terminals[n - 1];
        if (!t) throw new Error(`No terminal "${a.terminal}". Terminals:\n${this.termList(c)}`);
        if (!t.connected) throw new Error(`${a.terminal} is not connected.`);
        c.work = t;
        hooks.revealPane(t);
        this.render();
        return `Working terminal is now ${this.termName(c, t)}.\nTerminals:\n${this.termList(c)}\n\nScreen:\n${await readScreen(t, 0)}`;
      }
      case 'open_file': {
        const open = openDocumentAt(c.pane, a.path);
        if (open && isLatex(open.editor.language)) return documentTool(c, 'get_document', {}, open);
        const ed = await this.editorFor(c, String(a.path || ''));
        await ed.aiReload();
        return `Opened ${a.path} in an editor tab${ed.dirty ? ' (it has unsaved changes by the user)' : ''}. Content (line numbers are not part of the file):\n${ed.numbered()}`;
      }
      case 'edit_file': {
        const path = String(a.path || '');
        const edits = Array.isArray(a.edits) ? a.edits : [];
        if (!edits.length) throw new Error('edits is empty');
        const ed = await this.editorFor(c, path);
        if (ed.dirty) throw new Error(`The user has unsaved changes to ${path} in the editor; nothing was changed. Ask the user to save or discard them first.`);
        await ed.aiReload();
        const where = ed.aiApplyEdits(edits);
        await ed.aiSave();
        hooks.filesChanged();
        return `Edited and saved ${path}: changed ${where}. Now verify the change (syntax check / tests).`;
      }
      case 'read_screen': return readScreen(p, clamp(Number(a.history_lines) || 0, 0, 2000));
      case 'run_command': {
        // Typing a shell command into e.g. opencode or vim would do damage: refuse.
        const fg = await foreground(p);
        if (fg && !SHELLS.has(fg)) {
          throw new Error(`"${fg}" is running in the foreground of the terminal, not the shell prompt, so the command was NOT typed. ` +
            (store.settings.aiAgentMode
              ? `Do not disturb ${fg}: call open_terminal to get a new tab with a shell prompt and run it there (or hand the task to ${fg} with send_keys if it is an AI coding agent and the task is large).`
              : `Use run_background to run it without touching the user's screen. Only type into ${fg} if the user explicitly asked you to.`));
        }
        return runCommand(p, String(a.command || ''), clamp(Number(a.timeout_seconds) || 60, 5, 600));
      }
      case 'send_keys': {
        p.send(parseKeys(String(a.keys || ''), !!p.term?.modes.applicationCursorKeysMode));
        await sleep(clamp(Number(a.wait_ms) || 800, 100, 10000));
        return 'Keys sent. Screen now:\n' + await readScreen(p, 0);
      }
      case 'run_background': {
        const command = String(a.command || '').trim();
        const timeout = clamp(Number(a.timeout_seconds) || 60, 5, 600);
        if (!store.settings.aiAgentMode) return RunHidden(p.sessionId, command, timeout);
        // Agent mode has no hidden commands. A subshell (or bash -c for scripts
        // and comments) keeps cd/exit away from the user's shell.
        const term = await this.shellPane(c, p);
        let dir = '';
        if (term !== p) { try { dir = (await Info(p.sessionId)).cwd || ''; } catch { /* keep the shell's folder */ } }
        const sub = /[\n#]/.test(command) ? `bash -c ${ansiQuote(command)}` : `( ${command} )`;
        return runCommand(term, (dir ? `cd ${quotePath(dir)} && ` : '') + sub, timeout);
      }
      case 'wait_for_screen':
        return waitForScreen(p, String(a.until_text || ''), clamp(Number(a.seconds) || 30, 1, 300), clamp(Number(a.stable_ms) || 2000, 500, 30000));
      case 'list_dir': {
        const res = await ListDir(p.sessionId, String(a.path || '~'));
        const rows = (res.entries || []).map(e =>
          `${e.isDir ? 'd' : '-'} ${e.mode} ${String(e.isDir ? '' : fmtSize(e.size)).padStart(8)}  ${new Date(e.modTime * 1000).toISOString().slice(0, 16)}  ${e.name}${e.isDir ? '/' : ''}`);
        if (store.settings.aiAgentMode) await this.showCommand(c, p, `ls -la -- ${quotePath(res.path)}`);
        return `${res.path}\n${rows.join('\n') || '(kosong)'}`;
      }
      case 'read_file': {
        const path = String(a.path);
        const text = await ReadFileText(p.sessionId, path, Number(a.max_bytes) || 200000);
        // Only after it was read as text: a binary file would garble the terminal.
        if (store.settings.aiAgentMode) await this.showCommand(c, p, `${text.length > 20000 ? 'head -n 200' : 'cat'} -- ${quotePath(path)}`);
        return text;
      }
      case 'write_file': {
        await WriteFileText(p.sessionId, String(a.path), String(a.content ?? ''));
        hooks.filesChanged();
        if (store.settings.aiAgentMode) {
          // Show the file the AI just wrote.
          try { await (await this.editorFor(c, String(a.path))).aiReload(); } catch { /* still written */ }
        }
        return `Wrote ${String(a.content ?? '').length} characters to ${a.path}`;
      }
    }
    throw new Error('Unknown tool ' + name);
  }

  // ---------- rendering ----------
  render() {
    const c = this.chat();
    this.agentChk.checked = !!store.settings.aiAgentMode;
    this.el.classList.toggle('agent-mode', !!store.settings.aiAgentMode);
    this.sendBtn.textContent = c?.busy ? 'Stop' : t('Kirim');
    this.sendBtn.classList.toggle('danger', !!c?.busy);

    const nodes: HTMLElement[] = [];
    if (!c || c.items.length === 0) {
      const documentHelp = documentEmptyState(this.activeDocument(), !!this.pane?.local, this.activePdf());
      nodes.push(documentHelp ?? h('div', { class: 'ai-empty', html: t(`
        <b>Asisten AI</b><br>
        Tanyakan apa saja seperti chat biasa. Jika permintaan Anda butuh server, AI akan <b>meminta izin</b> dulu sebelum
        membaca layar/file, menjalankan perintah (terlihat langsung di terminal), menulis file, atau mengetik ke aplikasi
        yang sedang berjalan (misalnya opencode di tmux).<br><br>
        Contoh:<br>
        • <i>"jelaskan beda nginx dan apache"</i> (chat saja)<br>
        • <i>"kenapa service nginx di server ini gagal start?"</i><br>
        • <i>"jelaskan error yang ada di layar"</i><br>
        • <i>"minta opencode memperbaiki test yang gagal, lalu pantau hasilnya"</i><br><br>
        <b>Mode Agen</b> (centang di bawah): AI mengerjakan tugas sendiri langsung di layar sampai selesai —
        mencari & membuka file, mengedit (perubahan disorot di editor), menguji sampai bebas error, lalu melapor.
        Tindakan disetujui otomatis kecuali yang berisiko (hapus data, restart service, firewall…). Jika layar sedang
        dipakai program lain, AI membuka terminal baru di tab baru.<br>
        • <i>"ubah fungsi login di app.php supaya mencatat IP pengguna"</i>`) }));
    } else {
      const results = c.items.filter((item): item is TextResult => item.kind === 'text');
      for (const it of c.items) nodes.push(this.renderItem(it, results));
      if (c.busy) nodes.push(h('div', { class: 'ai-thinking' }, h('span', { class: 'ai-dots' }), t('AI sedang bekerja…')));
    }
    const atBottom = this.list.scrollHeight - this.list.scrollTop - this.list.clientHeight < 40;
    closeContextMenuWithin(this.list);
    this.list.replaceChildren(...nodes);
    if (atBottom || c?.busy) this.list.scrollTop = this.list.scrollHeight;
  }

  private renderItem(it: Item, results: TextResult[]): HTMLElement {
    switch (it.kind) {
      case 'user': return h('div', { class: 'ai-msg user' }, it.text);
      case 'text': return renderTextResult(it, {
        activeDocument: () => this.activeDocument(),
        busy: this.busy(),
        render: () => this.render(),
        results,
      });
      case 'note': return h('div', { class: 'ai-note' + (it.error ? ' error' : '') }, it.text);
      case 'latexAudit': return h('pre', { class: 'ai-msg bot ai-latex-audit' }, it.text);
      case 'tool': {
        const statusText: Record<ToolStatus, string> = {
          approval: t('menunggu izin'), running: t('berjalan…'), done: t('selesai'), denied: t('ditolak'), error: t('gagal'), cancelled: t('dibatalkan'),
        };
        const head = h('div', { class: 'ai-tool-head' },
          h('span', { class: 'ai-tool-name' }, toolLabel(it.name)),
          h('span', { class: 'ai-tool-status ' + it.status }, statusText[it.status]));
        const box = h('div', { class: 'ai-tool ' + it.status }, head,
          it.status === 'approval' && it.danger ? h('div', { class: 'ai-approve-title' }, t('⚠ Tindakan berisiko ({0}). Izinkan?', it.danger)) : null,
          h('pre', { class: 'ai-tool-args' }, summarize(it.name, it.args, it.status === 'approval' ? 600 : 300)));
        if (it.status === 'approval') {
          const resolve = this.approvals.get(it.reqId);
          box.append(h('div', { class: 'ai-approve-btns' },
            h('button', { class: 'btn', onclick: () => resolve?.(false) }, t('Tolak')),
            it.danger ? null : h('button', { class: 'btn', onclick: () => resolve?.('all') }, READ_TOOLS.has(it.name) ? t('Izinkan semua baca') : t('Izinkan semua perubahan')),
            h('button', { class: 'btn primary', onclick: () => resolve?.(true) }, t('Izinkan'))));
        }
        if (it.output) {
          const out = h('pre', { class: 'ai-tool-out' + (it.open ? '' : ' collapsed') }, it.output.length > 20000 ? it.output.slice(-20000) : it.output);
          const toggle = h('button', { class: 'link' }, it.open ? t('Sembunyikan hasil') : t('Lihat hasil'));
          toggle.onclick = () => { it.open = !it.open; this.render(); };
          box.append(toggle, out);
        }
        box.append(...this.latex.paperCards(it));
        return box;
      }
    }
  }
}

// ---------- terminal helpers ----------

const sleep = (ms: number) => new Promise(r => setTimeout(r, ms));
const clamp = (n: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, n));

function summarize(name: string, a: Record<string, unknown>, max: number): string {
  if (DOC_TOOLS.has(name)) return summarizeDocumentTool(name, a, max);
  let s: string;
  switch (name) {
    case 'run_command': case 'run_background': s = String(a.command ?? ''); break;
    case 'send_keys': s = String(a.keys ?? ''); break;
    case 'write_file': s = `${a.path}\n────\n${String(a.content ?? '')}`; break;
    case 'read_file': case 'list_dir': s = String(a.path ?? ''); break;
    case 'read_screen': s = a.history_lines ? t('layar + {0} baris riwayat', String(a.history_lines)) : t('layar saat ini'); break;
    case 'wait_for_screen': s = a.until_text ? t('tunggu sampai muncul "{0}" (maks {1} dtk)', String(a.until_text), String(a.seconds || 30)) : t('tunggu layar berhenti berubah (maks {0} dtk)', String(a.seconds || 30)); break;
    default: s = JSON.stringify(a);
  }
  return s.length > max ? s.slice(0, max) + '…' : s;
}

/** Quotes a path for the shell, leaving a leading ~ to expand. */
function quotePath(path: string): string {
  const m = /^(~\/?)(.*)$/.exec(path);
  const q = (s: string) => `'${s.replace(/'/g, `'\\''`)}'`;
  return m ? m[1] + (m[2] ? q(m[2]) : '') : q(path);
}

/** A whole script as one typed line: $'…' (bash, zsh, ksh). */
const ansiQuote = (s: string) => `$'${s.replace(/\\/g, '\\\\').replace(/'/g, "\\'").replace(/\r?\n/g, '\\n').replace(/\t/g, '\\t')}'`;

/** Logical lines (wrapped rows joined) of the terminal buffer from row `from`. */
function bufferLines(p: Pane, from: number, to: number): string[] {
  const buf = p.term!.buffer.active;
  const out: string[] = [];
  for (let y = Math.max(0, from); y < Math.min(to, buf.length); y++) {
    const line = buf.getLine(y);
    if (!line) continue;
    const text = line.translateToString(true);
    if (line.isWrapped && out.length) out[out.length - 1] += text;
    else out.push(text);
  }
  return out;
}

async function inTmux(p: Pane): Promise<boolean> {
  try { return !!(await Info(p.sessionId)).tmux; } catch { return false; }
}

async function readScreen(p: Pane, history: number): Promise<string> {
  const term = p.term!;
  const buf = term.buffer.active;
  if (history > 0 && await inTmux(p)) {
    try {
      const all = (await CaptureTmux(p.sessionId, history + term.rows)).replace(/\n+$/, '');
      return all.split('\n').slice(-(history + term.rows)).join('\n');
    } catch { /* fall back to local buffer */ }
  }
  const start = buf.viewportY - history;
  const lines = bufferLines(p, start, buf.viewportY + term.rows);
  while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
  const fg = await foreground(p);
  return (fg ? `[foreground program: ${fg}]\n` : '') + lines.join('\n') +
    `\n[cursor at row ${buf.cursorY + 1}, col ${buf.cursorX + 1}; ${term.cols}x${term.rows}]`;
}

/**
 * Types the command into the visible terminal followed by a marker that prints
 * the exit code, waits for the marker and returns the output in between.
 */
async function runCommand(p: Pane, command: string, timeoutSec: number): Promise<string> {
  command = command.replace(/\s+$/, '');
  if (!command) throw new Error('empty command');
  if (command.includes('\n')) throw new Error('run_command takes a single line; join commands with && or ; (or write a script with write_file).');
  const id = Math.random().toString(36).slice(2, 8);
  const done = new RegExp(`__RTDONE_${id}_(\\d+)`);
  const echoTag = `'DONE_${id}'`;
  p.send(`${command}; printf '\\n%s%s_%s\\n' '__RT' ${echoTag} "$?"\r`);
  const deadline = Date.now() + timeoutSec * 1000;
  const term = p.term!;
  let code: string | null = null;
  while (Date.now() < deadline) {
    await sleep(250);
    if (!p.term) throw new Error('terminal closed');
    const buf = term.buffer.active;
    const lines = bufferLines(p, buf.baseY + buf.cursorY - term.rows - 5, buf.baseY + term.rows + 1);
    for (const l of lines) { const m = done.exec(l); if (m) code = m[1]; }
    if (code !== null) break;
  }
  if (code === null) {
    return `Command still running after ${timeoutSec}s (it keeps running in the user's terminal). Current screen:\n` + await readScreen(p, 0);
  }
  // Collect output: tmux history is complete; otherwise use the local scrollback.
  let lines: string[] = [];
  if (await inTmux(p)) {
    try { lines = (await CaptureTmux(p.sessionId, 3000)).split('\n'); } catch { /* ignore */ }
  }
  if (!lines.some(l => done.test(l))) {
    const buf = term.buffer.active;
    lines = bufferLines(p, 0, buf.length);
  }
  let end = -1;
  for (let i = lines.length - 1; i >= 0; i--) if (done.test(lines[i])) { end = i; break; }
  let start = -1;
  for (let i = end - 1; i >= 0; i--) if (lines[i].includes(echoTag)) { start = i; break; }
  let output = lines.slice(start + 1, end).join('\n').replace(/\n+$/, '');
  if (output.length > 30000) output = '[... output awal dipotong]\n' + output.slice(-30000);
  return `exit code: ${code}\n${output || '(no output)'}`;
}

const KEYMAP: Record<string, string> = {
  enter: '\r', return: '\r', cr: '\r', tab: '\t', esc: '\x1b', escape: '\x1b', backspace: '\x7f', bs: '\x7f', space: ' ',
  home: '\x1b[H', end: '\x1b[F', pageup: '\x1b[5~', pagedown: '\x1b[6~', pgup: '\x1b[5~', pgdn: '\x1b[6~',
  delete: '\x1b[3~', del: '\x1b[3~', insert: '\x1b[2~', 's-tab': '\x1b[Z', 'shift-tab': '\x1b[Z', backtab: '\x1b[Z',
  f1: '\x1bOP', f2: '\x1bOQ', f3: '\x1bOR', f4: '\x1bOS', f5: '\x1b[15~', f6: '\x1b[17~', f7: '\x1b[18~',
  f8: '\x1b[19~', f9: '\x1b[20~', f10: '\x1b[21~', f11: '\x1b[23~', f12: '\x1b[24~',
  'c-space': '\x00', 'ctrl-space': '\x00',
};
const ARROWS: Record<string, string> = { up: 'A', down: 'B', right: 'C', left: 'D' };

/**
 * Converts "text<Enter><C-c><M-x><F5>" into terminal bytes. appCursor follows the
 * terminal's cursor-key mode (TUIs such as vim/opencode switch it on).
 */
export function parseKeys(s: string, appCursor = false): string {
  return s.replace(/<([^<>\s][^<>]*)>/g, (whole, name: string) => {
    const k = name.trim().toLowerCase();
    if (ARROWS[k]) return (appCursor ? '\x1bO' : '\x1b[') + ARROWS[k];
    if (KEYMAP[k] !== undefined) return KEYMAP[k];
    const ctrl = /^(?:ctrl|c)-([a-z@\[\\\]^_])$/.exec(k);
    if (ctrl) return String.fromCharCode(ctrl[1].toUpperCase().charCodeAt(0) & 0x1f);
    const alt = /^(?:alt|m|meta)-(.)$/i.exec(name.trim());
    if (alt) return '\x1b' + alt[1];
    return whole;
  });
}

/** Program in the foreground of the terminal ("bash" when idle), or '' if unknown. */
async function foreground(p: Pane): Promise<string> {
  try { return (await Info(p.sessionId)).cmd || ''; } catch { return ''; }
}

function screenSnapshot(p: Pane): string {
  const term = p.term!;
  const buf = term.buffer.active;
  return bufferLines(p, buf.viewportY, buf.viewportY + term.rows).join('\n');
}

/** Waits until text appears or the screen stops changing, then returns it. */
async function waitForScreen(p: Pane, until: string, seconds: number, stableMs: number): Promise<string> {
  const deadline = Date.now() + seconds * 1000;
  let last = '', lastChange = Date.now();
  while (Date.now() < deadline) {
    if (!p.term) throw new Error('terminal closed');
    const snap = screenSnapshot(p);
    if (until && snap.includes(until)) return `Found "${until}". Screen:\n` + await readScreen(p, 0);
    if (snap !== last) { last = snap; lastChange = Date.now(); }
    else if (!until && Date.now() - lastChange >= stableMs) return 'Screen is stable. Screen:\n' + await readScreen(p, 0);
    await sleep(300);
  }
  return `Waited ${seconds}s${until ? ` but "${until}" did not appear` : ' (screen kept changing)'}. Screen:\n` + await readScreen(p, 0);
}

/** Form for one OpenAI-compatible provider. Resolves true when saved. */
async function editProvider(p: { id: string; name: string; baseUrl: string; hasKey: boolean; models: string[] } | null): Promise<boolean> {
  const name = h('input', { type: 'text', value: p?.name ?? '', placeholder: t('contoh: OpenRouter') });
  const url = h('input', { type: 'text', value: p?.baseUrl ?? '', placeholder: 'https://openrouter.ai/api/v1', spellcheck: 'false' });
  const key = h('input', { type: 'password', placeholder: p?.hasKey ? t('(tersimpan — kosongkan agar tidak berubah)') : t('sk-…  (kosongkan untuk server lokal tanpa key)') });
  const models = h('input', { type: 'text', value: (p?.models ?? []).join(', '), placeholder: t('kosong = ambil otomatis dari /models'), spellcheck: 'false' });
  const info = h('div', { class: 'form-hint' });
  const err = h('div', { class: 'form-error' });
  const input = () => main.AIProviderInput.createFrom({
    id: p?.id ?? '', name: name.value, baseUrl: url.value, apiKey: key.value,
    keepKey: !!p?.hasKey && key.value === '', models: models.value,
  });
  const test = h('button', { class: 'btn small', onclick: async () => {
    info.textContent = t('Menguji…'); err.textContent = '';
    try {
      const list = await TestAIProvider(input());
      info.textContent = t('Berhasil: {0} model ditemukan{1}.', list.length, list.length ? t(' (mis. {0})', list.slice(0, 4).join(', ')) : '');
    } catch (e) { info.textContent = ''; err.textContent = t('Gagal: ') + errMsg(e); }
  } }, t('Tes koneksi'));
  const body = h('div', { class: 'form' },
    h('label', {}, t('Nama'), name),
    h('label', {}, 'Base URL (OpenAI-compatible)', url,
      h('small', {}, t('Contoh: https://api.openai.com/v1 · https://openrouter.ai/api/v1 · https://api.groq.com/openai/v1 · http://localhost:11434/v1 (Ollama)'))),
    h('label', {}, t('API key (disimpan terenkripsi)'), key),
    h('label', {}, t('Model (opsional, pisahkan dengan koma)'), models),
    h('div', { class: 'input-row' }, test, info),
    err);
  const r = await openModal(p ? t('Edit provider') : t('Tambah provider'), body,
    [{ label: t('Batal'), value: 'cancel' }, { label: t('Simpan'), value: 'ok', primary: true }],
    async v => {
      if (v !== 'ok') return true;
      try { await SaveAIProvider(input()); return true; } catch (e) { err.textContent = errMsg(e); return false; }
    });
  if (r === 'ok') toast(t('Provider AI disimpan'), 'success');
  return r === 'ok';
}
