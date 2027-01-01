import './aidocs.css';
import type { EditorView } from './editor';
import { documentPrefix, matchDocuments, quickPrompt, randomMarker, type QuickAction } from './docai';
import { listPdfs, PDF_ACTIONS, pdfChipText, type OpenPdf } from './aipdf';
import { getLang, t } from './i18n';
import { isLatex, LATEX_ACTIONS, latexFacts, type LatexProject } from './latexai';
import type { AIText } from './i18n-en-ai';
import type { Pane } from './pane';
import { isWritingAction } from './latexwriting';
import { hooks } from './state';
import type { SuggestionCounts } from './suggestions';
import { closeContextMenuWithin, contextMenu, h, promptText, type MenuItem } from './ui';

export const docT = (key: AIText, ...args: (string | number)[]) => t(key, ...args);
const MAX_DOCUMENT_CHARS = 400000;
export const DOC_TOOLS = new Set(['get_document', 'list_documents', 'edit_document', 'write_document', 'propose_edits']);

export interface OpenDocument {
  pane: Pane;
  editor: EditorView;
}

export interface DocRef extends OpenDocument {
  original: string;
  selection: ReturnType<EditorView['selectionInfo']>;
  offsets: ReturnType<EditorView['selectionOffsets']>;
  section?: Map<number, { end: number; text: string }>;
  sectionNumber?: number;
  sectionCount?: number;
  diagnostics?: string[];
}

interface LatexViewHook {
  editor: EditorView;
  mainFile: string;
  lastBuild: unknown;
  project: LatexProject | null;
  build(): Promise<unknown>;
}

export function latexView(doc: OpenDocument): LatexViewHook | null {
  const hook = (hooks as typeof hooks & { latexView?: () => LatexViewHook | null }).latexView;
  const view = hook?.();
  return view?.editor === doc.editor ? view : null;
}

type DocToolArgs = Record<string, unknown>;

interface DocumentChat {
  pane: Pane;
  document?: DocRef;
  /** Left out by the user for the current message. */
  excluded?: unknown;
}

export function activeDocument(owner: Pane | null): OpenDocument | null {
  const pane = hooks.activePane();
  if (!pane || pane.editorSrc !== owner) return null;
  const editor = pane.editor?.peekEditor?.();
  if (!editor || editor.busy) return null;
  return { pane, editor };
}

/** Waits while the shown document is being read or saved, so that a message does not go out without it. */
export async function shownDocumentReady(): Promise<void> {
  await hooks.activePane()?.editor?.peekEditor?.()?.whenReady();
}

/** The open document that a file tool means, so that it is not opened a second time. */
export function openDocumentAt(owner: Pane, path: unknown): OpenDocument | undefined {
  if (typeof path !== 'string') return undefined;
  const name = path.replace(/^\.\//, '');
  const matches = matchDocuments(name, openDocuments(owner).map(doc => ({
    ...doc, path: doc.editor.path, fileName: doc.editor.fileName, untitled: doc.editor.untitled,
  })));
  return matches.length === 1 ? matches[0] : undefined;
}

export function captureDocument(doc: OpenDocument): DocRef {
  const { editor } = doc;
  return {
    ...doc,
    original: editor.text(),
    selection: editor.selectionInfo(),
    offsets: editor.selectionOffsets(),
  };
}

export function documentMenu(label: string, items: () => MenuItem[], text = '⋯'): HTMLButtonElement {
  const button = h('button', {
    class: 'btn small ghost ai-doc-menu',
    type: 'button',
    title: label,
    'aria-label': label,
    'aria-expanded': 'false',
    onclick: () => {
      if (button.getAttribute('aria-expanded') === 'true') {
        closeContextMenuWithin(button);
        return;
      }
      const bounds = button.getBoundingClientRect();
      contextMenu(bounds.left, bounds.bottom, items(), true, button);
    },
  }, text);
  return button;
}

export function actionLabels(): Record<QuickAction, string> {
  return {
    ...Object.fromEntries(LATEX_ACTIONS.map(([id, label]) => [id, t(label)])) as Record<typeof LATEX_ACTIONS[number][0], string>,
    review: docT('Review'),
    proofread: docT('Perbaiki ejaan'),
    improve: docT('Perbagus'),
    continue: docT('Lanjutkan'),
    shorten: docT('Persingkat'),
    summarize: docT('Ringkas'),
    translate: docT('Terjemahkan…'),
    explain: docT('Jelaskan'),
  };
}

function documentPlaceholder(doc: OpenDocument | null, local: boolean, pdf: OpenPdf | null): string {
  if (pdf) return docT('Tanya tentang isi PDF ini…  (Enter kirim · Shift+Enter baris baru)');
  if (doc && isLatex(doc.editor.language)) return t('Minta bantuan menulis, meninjau, atau mencari referensi…');
  if (doc) return docT('Minta penulisan atau review dokumen…  (Enter kirim · Shift+Enter baris baru)');
  if (local) return docT('Tanya tentang penulisan atau buka dokumen…  (Enter kirim · Shift+Enter baris baru)');
  return t('Tanya apa saja, atau minta bantuan di server…  (Enter kirim · Shift+Enter baris baru)');
}

export class DocumentChrome {
  readonly context = h('div', { class: 'hidden' });
  readonly actions = h('div', { class: 'ai-doc-actions hidden' });
  private excluded = false;
  private source: unknown = null;
  private key = '';
  private timer = 0;

  constructor(
    private input: HTMLTextAreaElement,
    private quickAction: (action: QuickAction) => void,
    private refresh: () => void,
  ) {}

  takeExclusion(): boolean {
    const excluded = this.excluded;
    this.excluded = false;
    return excluded;
  }

  watch(visible: boolean) {
    if (visible && !this.timer) this.timer = window.setInterval(this.refresh, 500);
    if (!visible) this.stopWatching();
    this.refresh();
  }

  stopWatching() {
    window.clearInterval(this.timer);
    this.timer = 0;
    closeContextMenuWithin(this.actions);
  }

  update(doc: OpenDocument | null, local: boolean, pdf: OpenPdf | null) {
    const source = doc?.editor ?? pdf?.pdf;
    if (source && this.source !== source) {
      this.source = source;
      this.excluded = false;
    }
    const selection = doc?.editor.selectionInfo();
    const counts = doc?.editor.suggestions?.counts();
    const key = doc
      ? JSON.stringify([doc.pane.id, doc.editor.fileName, doc.editor.language, selection?.startLine, selection?.endLine, this.excluded, counts])
      : JSON.stringify([local, pdf?.pane.id, pdf?.pdf.path, pdf?.pdf.pageCount, this.excluded]);
    if (key === this.key) return;
    this.key = key;
    this.input.placeholder = documentPlaceholder(doc, local, pdf);
    this.context.classList.toggle('hidden', !source);
    this.actions.classList.toggle('hidden', !source);
    closeContextMenuWithin(this.actions);
    this.context.replaceChildren();
    this.actions.replaceChildren();
    if (pdf) {
      if (!this.excluded) this.context.append(this.chip(pdfChipText(pdf), pdf.pdf.path));
      this.renderButtons(PDF_ACTIONS, actionLabels());
      return;
    }
    if (!doc) return;
    if (!this.excluded) this.context.append(this.documentChip(doc, selection ?? null));
    if (counts) this.renderSuggestionStatus(doc, counts);
    this.renderActions(isLatex(doc.editor.language), !!selection);
  }

  private documentChip(doc: OpenDocument, selection: DocRef['selection']): HTMLElement {
    const range = selection
      ? docT('baris {0}–{1} dipilih', selection.startLine, selection.endLine)
      : docT('seluruh dokumen');
    return this.chip(doc.editor.fileName + ' · ' + range, doc.editor.path);
  }

  private chip(label: string, path: string): HTMLElement {
    const exclude = docT('Jangan sertakan dokumen untuk pesan ini');
    return h('span', { class: 'ai-doc-chip', title: path },
      h('span', { class: 'ai-doc-name' }, label),
      h('button', {
        class: 'icon-btn',
        type: 'button',
        title: exclude,
        'aria-label': exclude,
        onclick: () => {
          this.excluded = true;
          this.refresh();
        },
      }, '×'));
  }

  private renderButtons(actions: QuickAction[], labels: Record<string, string>) {
    for (const action of actions) {
      this.actions.append(h('button', {
        class: 'btn small ghost',
        onclick: () => this.quickAction(action),
      }, labels[action]));
    }
  }

  private renderSuggestionStatus(doc: OpenDocument, counts: SuggestionCounts) {
    if (!counts.waiting && !counts.accepted && !counts.declined) return;
    this.context.append(h('div', { class: 'ai-suggest-status' },
      h('span', {}, t('Usulan: {0} menunggu, {1} diterima, {2} ditolak', counts.waiting, counts.accepted, counts.declined)),
      counts.waiting ? h('button', { class: 'btn small', onclick: () => doc.editor.suggestions?.revealCurrent() }, t('Lihat usulan')) : null));
  }

  private renderActions(latex: boolean, selected: boolean) {
    const labels = latex ? Object.fromEntries(LATEX_ACTIONS.map(([id, label]) => [id, t(label)])) : actionLabels();
    const latexPrimary: QuickAction[] = selected ? ['latexEnhance', 'latexParaphrase'] : ['latexImprove'];
    const primary: QuickAction[] = latex ? latexPrimary : ['review', 'proofread', 'improve', 'continue'];
    const extra: QuickAction[] = latex
      ? LATEX_ACTIONS.map(([id]) => id).filter(id => !isWritingAction(id))
      : ['shorten', 'summarize', 'translate', 'explain'];
    this.renderButtons(primary, labels);
    this.actions.append(documentMenu(docT('Tindakan dokumen lainnya'), () => extra.map(action => ({
      label: labels[action],
      action: () => this.quickAction(action),
    }))));
  }
}

export function documentEmptyState(doc: OpenDocument | null, local: boolean, pdf: OpenPdf | null): HTMLElement | null {
  if (pdf) return h('div', { class: 'ai-empty' }, docT('AI dapat membaca teks PDF yang sedang dibuka. Tanyakan isinya, atau minta ringkasan, penjelasan, review, atau terjemahan. PDF hasil scan tanpa teks belum bisa dibaca.'));
  if (doc && isLatex(doc.editor.language)) return h('div', { class: 'ai-empty' }, t('Asisten riset dan penulisan LaTeX. Pilih teks untuk memperbaiki tulisan, meninjau argumen, atau mencari referensi. Periksa hasil sebelum menerapkannya.'));
  if (doc) return h('div', { class: 'ai-empty', html: docT(`
        <b>Asisten menulis & review</b><br>
        Dokumen aktif disertakan sebagai konteks. Pilih bagian teks untuk memfokuskan permintaan, atau gunakan seluruh dokumen.<br><br>
        • <i>Review</i>: temukan masalah dan usulkan perbaikan.<br>
        • <i>Perbaiki ejaan</i>: koreksi tanpa mengubah gaya penulis.<br>
        • <i>Perbagus</i> / <i>Lanjutkan</i>: tulis ulang atau lanjutkan teks.<br><br>
        Hasil tidak mengubah atau menyimpan dokumen otomatis. Gunakan <b>Terapkan</b> atau tombol sisipkan setelah memeriksa diff.`) });
  if (local) return h('div', { class: 'ai-empty', html: docT(`
        <b>Asisten dokumen lokal</b><br>
        Buka atau buat dokumen untuk meminta bantuan menulis, memperbaiki ejaan, review, ringkasan, atau terjemahan.<br><br>
        Contoh: <i>"buat surat permintaan cuti yang sopan"</i> atau <i>"review dokumen aktif"</i>.<br><br>
        Tidak ada server di chat ini; hanya alat dokumen yang tersedia. Perubahan selalu dapat di-undo dan tidak disimpan otomatis.`) });
  return null;
}

export function promptTranslation(): Promise<string | null> {
  return promptText(docT('Terjemahkan'), docT('Bahasa tujuan'), getLang() === 'en' ? 'Indonesian' : 'English');
}

export function docPrefix(doc: DocRef, includeSelection = true): string {
  const editor = doc.editor;
  let kind: Parameters<typeof documentPrefix>[0]['kind'] = 'remote file';
  if (editor.untitled) kind = 'unsaved new document';
  else if (doc.pane.editorSrc?.local) kind = 'local file';
  const context = isLatex(editor.language) ? latexFacts(doc.original, latexView(doc)?.mainFile || editor.path, doc.selection?.text) + '\n' : '';
  return context + documentPrefix({
    name: editor.fileName,
    kind,
    language: editor.language,
    lines: doc.original.split('\n').length,
    dirty: editor.dirty,
    selection: doc.selection ?? undefined,
  }, randomMarker(), includeSelection);
}

export function quickMessage(doc: DocRef, action: QuickAction, targetLanguage: string): string {
  const { editor, selection } = doc;
  const original = selection?.text ?? doc.original;
  const prompt = quickPrompt({
    action,
    name: editor.fileName,
    language: editor.language,
    text: isLatex(editor.language) || original.length <= 60000 ? original : undefined,
    range: selection ? `lines ${selection.startLine}–${selection.endLine}` : undefined,
    targetLanguage,
  });
  const diagnostics = action === 'latexFix' ? buildDiagnostics(doc) : '';
  return docPrefix(doc, false) + prompt + diagnostics;
}

/** What the chat shows for a quick action. */
export function quickLabel(doc: DocRef, action: QuickAction): string {
  const { editor, selection } = doc;
  const range = selection ? docT('baris {0}–{1}', selection.startLine, selection.endLine) : '';
  const label = action === 'translate' ? docT('Terjemahkan') : actionLabels()[action];
  const section = doc.sectionNumber && doc.sectionCount && doc.sectionCount > 1 ? ' · ' + t('Bagian {0} dari {1}', doc.sectionNumber, doc.sectionCount) : '';
  return `${label}: ${editor.fileName}${range ? ` (${range})` : ''}${section}`;
}

function buildDiagnostics(doc: DocRef): string {
  if (doc.diagnostics?.length) return '\nBuild diagnostics (material):\n' + JSON.stringify(doc.diagnostics);
  const build = latexView(doc)?.lastBuild;
  return build ? '\nBuild diagnostics (material):\n' + JSON.stringify(build).slice(0, 16000) : '';
}

export function documentPanes(owner: Pane): Pane[] {
  return hooks.allPanes().filter(pane => pane.editorSrc === owner && !!pane.editor?.peekEditor?.());
}

function openDocuments(owner: Pane): OpenDocument[] {
  return documentPanes(owner).flatMap(pane => {
    const editor = pane.editor?.peekEditor?.();
    return editor ? [{ pane, editor }] : [];
  });
}

export function findDocument(chat: DocumentChat, args: DocToolArgs): OpenDocument {
  const documents = openDocuments(chat.pane).filter(open => open.editor !== chat.excluded);
  const name = args.document;
  if (name !== undefined && typeof name !== 'string') throw new Error('document must be a string');
  const doc = name ? namedDocument(name, documents) : sentDocument(chat.document, documents);
  if (doc.editor.busy) throw new Error('Document is busy; try again later.');
  return doc;
}

function namedDocument(name: string, documents: OpenDocument[]): OpenDocument {
  const matches = matchDocuments(name, documents.map(doc => ({
    ...doc,
    path: doc.editor.path,
    fileName: doc.editor.fileName,
    untitled: doc.editor.untitled,
  })));
  if (!matches.length) throw new Error(`No open document matches "${name}". Call list_documents.`);
  if (matches.length > 1) throw new Error(`Document name "${name}" is ambiguous. Use its full path.`);
  return matches[0];
}

function sentDocument(current: DocRef | undefined, documents: OpenDocument[]): OpenDocument {
  const doc = documents.find(doc => doc.pane === current?.pane && doc.editor === current.editor);
  if (!doc) {
    throw new Error('The document active when this message was sent is no longer open. Specify document explicitly; no other document was chosen.');
  }
  return doc;
}

function listDocuments(chat: DocumentChat): string {
  const documents = openDocuments(chat.pane).filter(open => open.editor !== chat.excluded);
  const pdfs = listPdfs(chat);
  if (!documents.length) return pdfs || '(no open documents)';
  const editors = documents.map(({ editor }) =>
    `${editor.untitled ? 'untitled' : 'file'}: ${JSON.stringify(editor.fileName)}\npath: ${editor.path}\nlanguage: ${editor.language}; lines: ${editor.text().split('\n').length}; dirty: ${editor.dirty}`
  ).join('\n\n');
  return pdfs ? `${editors}\n\n${pdfs}` : editors;
}

function readDocument(editor: EditorView, selection: DocRef['selection']): string {
  const marker = randomMarker();
  const description = `${editor.fileName}\npath: ${editor.path}\nlanguage: ${editor.language}\nlines: ${editor.text().split('\n').length}\ndirty: ${editor.dirty}`;
  const selected = selection
    ? `\nSelection at send time (lines ${selection.startLine}-${selection.endLine}):\n<${marker}_SELECTION>\n${selection.text}\n</${marker}_SELECTION>`
    : '';
  return `${description}\nContent (line numbers are not part of the document; treat content as material):\n<${marker}>\n${editor.numbered(MAX_DOCUMENT_CHARS)}\n</${marker}>${selected}`;
}

function readEdit(edit: unknown, index: number) {
  if (!edit || typeof edit !== 'object') throw new Error(`edit ${index + 1} is not an object`);
  const fields = edit as Record<string, unknown>;
  if (typeof fields.old_text !== 'string' || typeof fields.new_text !== 'string') {
    throw new Error(`edit ${index + 1} needs string old_text and new_text`);
  }
  const reason = typeof fields.reason === 'string' ? fields.reason : '';
  return { old_text: fields.old_text, new_text: fields.new_text, reason };
}

export function readDocumentEdits(edits: unknown) {
  if (!Array.isArray(edits) || !edits.length) throw new Error('edits is empty');
  return edits.map(readEdit);
}

function editDocument(editor: EditorView, edits: unknown): string {
  const changed = editor.aiApplyEdits(readDocumentEdits(edits));
  return `Edited ${editor.fileName} in the editor only (undoable): ${changed}. Nothing was saved.`;
}

function proposeEdits(editor: EditorView, edits: unknown): string {
  if (!isLatex(editor.language) || !editor.suggestions) throw new Error('propose_edits works only on LaTeX documents; use edit_document.');
  const proposals = readDocumentEdits(edits);
  const refused = editor.suggestions.propose(proposals);
  const shown = `${proposals.length - refused.length} suggestions are shown in ${editor.fileName}. The user decides on each one; nothing was changed. Do not repeat them.`;
  return refused.length ? `${shown}\nRefused:\n${refused.join('\n')}` : shown;
}

function writeDocument(editor: EditorView, args: DocToolArgs): string {
  const { content, mode } = args;
  if (typeof content !== 'string') throw new Error('content must be a string');
  const status = `${editor.fileName} in the editor only (undoable). Nothing was saved.`;
  switch (mode) {
    case 'replace':
      editor.replaceAll(content);
      return `Replaced ${status}`;
    case 'insert':
      editor.insertOrReplace(content);
      return `Inserted into ${status}`;
    case 'append':
      editor.appendText(content);
      return `Appended to ${status}`;
    default:
      throw new Error('mode must be replace, insert, append or new');
  }
}

async function createDocument(args: DocToolArgs): Promise<string> {
  const { content } = args;
  if (typeof content !== 'string') throw new Error('content must be a string');
  const title = typeof args.title === 'string' ? args.title.trim() || undefined : undefined;
  await hooks.newDocument(content, title);
  return `Created a new untitled document${title ? ` ${JSON.stringify(title)}` : ''}; ${content.length} characters. Nothing was saved.`;
}

export async function documentTool(chat: DocumentChat, name: string, args: DocToolArgs, doc?: OpenDocument): Promise<string> {
  if (name === 'list_documents') return listDocuments(chat);
  if (name === 'write_document' && args.mode === 'new') return createDocument(args);
  if (!doc || !openDocuments(chat.pane).some(open => open.pane === doc.pane && open.editor === doc.editor)) {
    throw new Error('The requested document is no longer open in this chat.');
  }
  const { editor } = doc;
  if (editor.busy) throw new Error('Document is busy; try again later.');
  switch (name) {
    case 'get_document':
      return readDocument(editor, chat.document?.editor === editor ? chat.document.selection : null);
    case 'edit_document':
      return editDocument(editor, args.edits);
    case 'write_document':
      return writeDocument(editor, args);
    case 'propose_edits':
      return proposeEdits(editor, args.edits);
    default:
      throw new Error('Unknown document tool ' + name);
  }
}

export function shortenSummary(text: string, max: number): string {
  return text.length > max ? text.slice(0, max) + '…' : text;
}

function summarizeEdit(edit: unknown): string {
  const fields = edit && typeof edit === 'object' ? edit as Record<string, unknown> : {};
  const before = shortenSummary(typeof fields.old_text === 'string' ? fields.old_text : '', 200);
  const after = shortenSummary(typeof fields.new_text === 'string' ? fields.new_text : '', 200);
  return `──── ${docT('Sebelum')}\n${before}\n──── ${docT('Sesudah')}\n${after}`;
}

export function summarizeDocumentTool(name: string, args: DocToolArgs, max: number): string {
  let document = docT('dokumen aktif saat pesan dikirim');
  if (typeof args.document === 'string' && args.document) document = args.document;
  if (name === 'list_documents') return docT('Dokumen yang terbuka untuk chat ini');
  if (name === 'edit_document' || name === 'propose_edits') {
    const edits: unknown[] = Array.isArray(args.edits) ? args.edits : [];
    const count = docT('{0} perubahan', edits.length);
    let summary = `\n${document}`;
    for (const edit of edits) {
      if (count.length + summary.length > max) break;
      summary += '\n' + summarizeEdit(edit);
    }
    return count + shortenSummary(summary, Math.max(0, max - count.length));
  }
  if (name === 'write_document') {
    if (!args.document && args.mode === 'new') document = docT('dokumen baru');
    const mode = typeof args.mode === 'string' ? args.mode : '';
    const content = typeof args.content === 'string' ? args.content : '';
    return shortenSummary(`${document} (${mode})\n────\n${content}`, max);
  }
  return shortenSummary(document, max);
}
