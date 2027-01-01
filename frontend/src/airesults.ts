import { ClipboardSetText } from '../wailsjs/runtime/runtime';
import { docT, documentMenu, type DocRef, type OpenDocument } from './aidocuments';
import { diffLines, fenceSpans, parseFences, type QuickAction } from './docai';
import type { EditorView } from './editor';
import { t } from './i18n';
import { isWritingAction } from './latexwriting';
import { hooks } from './state';
import { confirmDialog, errMsg, esc, h, toast } from './ui';
import { checkLatex, isLatex, latexLosses } from './latexai';

interface PendingResult {
  doc: DocRef;
  action: QuickAction;
}

export interface TextResult {
  kind: 'text';
  text: string;
  pending?: PendingResult;
  previewOpen?: boolean;
  appliedPreview?: { before: string; after: string };
  warningConfirmed?: boolean;
}

interface ResultView {
  activeDocument: () => OpenDocument | null;
  busy: boolean;
  render: () => void;
  results: TextResult[];
}

const DIFF_PREFIX = { same: '  ', add: '+ ', remove: '− ' };

export function attachQuickResult(items: (TextResult | { kind: 'user' | 'note' | 'tool' | 'latexAudit' })[], doc: DocRef, action: QuickAction) {
  if (isWritingAction(action)) return;
  if (['review', 'summarize', 'explain', 'latexReview', 'latexSearch', 'latexConsistency'].includes(action)) return;
  for (let index = items.length - 1; index >= 0; index--) {
    const item = items[index];
    if (item.kind === 'user') return;
    if (item.kind !== 'text' || parseFences(item.text).length !== 1) continue;
    item.pending = { doc, action };
    item.previewOpen = true;
    return;
  }
}

function markdownProse(text: string): string {
  return esc(text)
    .replace(/`([^`\n]+)`/g, '<code>$1</code>')
    .replace(/\*\*([^*\n]+)\*\*/g, '<b>$1</b>')
    .replace(/^#{1,6} (.+)$/gm, '<b>$1</b>')
    .replace(/^\s*[-*] (.+)$/gm, '• $1')
    .replace(/\n/g, '<br>');
}

export function markdown(src: string): string {
  let html = '';
  let offset = 0;
  for (const block of fenceSpans(src)) {
    html += markdownProse(src.slice(offset, block.start));
    html += `<pre class="ai-code">${esc(block.text)}</pre>`;
    offset = block.end;
  }
  return html + markdownProse(src.slice(offset));
}

function insertLabel(editor: EditorView): string {
  return editor.selectionInfo() ? docT('Ganti seleksi') : docT('Sisipkan di kursor');
}

export function updateInsertLabels(list: HTMLElement, editor: EditorView) {
  const label = insertLabel(editor);
  for (const button of list.querySelectorAll<HTMLButtonElement>('.ai-insert-result')) {
    if (button.textContent !== label) button.textContent = label;
  }
}

function insertResult(view: ResultView, target: OpenDocument, text: string, mode: 'insert' | 'append') {
  const current = view.activeDocument();
  if (current?.editor !== target.editor) {
    toast(docT('Dokumen aktif berubah; hasil tidak diterapkan'), 'error');
    return;
  }
  if (mode === 'append') current.editor.appendText(text);
  else current.editor.insertOrReplace(text);
  toast(docT('Diterapkan di editor; belum disimpan'), 'success');
}

function guardedInsert(view: ResultView, target: OpenDocument, text: string, mode: 'insert' | 'append') {
  const editor = target.editor;
  const before = editor.text();
  const offsets = editor.cursorOffsets();
  const after = mode === 'insert' && offsets
    ? before.slice(0, offsets.start) + text + before.slice(offsets.end)
    : before + text;
  const warnings = isLatex(editor.language) ? checkLatex(before, after) : [];
  if (!warnings.length) {
    insertResult(view, target, text, mode);
    return;
  }
  const message = warnings.flatMap(warning => warningLabels(warning)).join('\n');
  void confirmDialog(t('Tetap terapkan'), message, t('Tetap terapkan')).then(confirmed => {
    const current = view.activeDocument();
    if (!confirmed || current?.editor !== editor || editor.text() !== before ||
      JSON.stringify(editor.cursorOffsets()) !== JSON.stringify(offsets)) return;
    insertResult(view, target, text, mode);
  });
}

async function newResultDocument(text: string, source: OpenDocument | null) {
  try {
    await hooks.newDocument(text, undefined, source?.editor.language);
    toast(docT('Dokumen baru dibuat; belum disimpan'), 'success');
  } catch (error) {
    toast(errMsg(error), 'error');
  }
}

async function copyResult(text: string) {
  try {
    const copied = await ClipboardSetText(text);
    if (copied === false) {
      toast(docT('Gagal menyalin ke clipboard'), 'error');
      return;
    }
    toast(t('Copy berhasil'), 'success');
  } catch (error) {
    toast(docT('Gagal menyalin ke clipboard') + ': ' + errMsg(error), 'error');
  }
}

function renderDiff(before: string, after: string): HTMLElement {
  const diff = diffLines(before, after);
  if (!diff) return h('div', { class: 'muted' }, docT('Diff terlalu besar; periksa teks hasil di atas.'));
  const box = h('div', { class: 'ai-code ai-doc-diff' });
  for (const line of diff) {
    box.append(h('div', { class: 'ai-doc-diff-' + line.kind }, DIFF_PREFIX[line.kind] + line.text));
  }
  return box;
}

export function applyDocumentResult(pending: PendingResult, editor: EditorView, text: string): void {
  if (pending.doc.section && pending.doc.offsets) return applySection(pending.doc, editor, text);
  if (editor.text() !== pending.doc.original) {
    throw new Error(docT('Dokumen berubah sejak jawaban dibuat; Terapkan dibatalkan'));
  }
  const continuing = pending.action === 'continue';
  if (isLatex(editor.language) && !pending.doc.selection && (continuing || pending.action === 'latexAbstract')) {
    const position = latexInsertionOffset(pending);
    editor.replaceOffsets(position, position, latexInsertionText(pending, text));
    return;
  }
  if (!pending.doc.selection) {
    if (continuing) editor.appendText(text);
    else editor.replaceAll(text);
    return;
  }
  const offsets = pending.doc.offsets;
  if (!offsets) throw new Error(docT('Penggantian rentang belum tersedia'));
  editor.replaceOffsets(continuing ? offsets.end : offsets.start, offsets.end, text);
}

function applySection(doc: DocRef, editor: EditorView, text: string): void {
  const { original, offsets, section } = doc;
  if (!offsets || !section) throw new Error(docT('Penggantian rentang belum tersedia'));
  if (editor.text() === original) section.clear();
  let expected = original;
  let shift = 0;
  let offset = 0;
  for (const [start, applied] of [...section].sort(([left], [right]) => left - right)) {
    expected = expected.slice(0, start + shift) + applied.text + expected.slice(applied.end + shift);
    shift += applied.text.length - (applied.end - start);
    if (start < offsets.start) offset = shift;
  }
  if (expected !== editor.text() || section.has(offsets.start)) throw new Error(docT('Dokumen berubah sejak jawaban dibuat; Terapkan dibatalkan'));
  const eol = original.includes('\r\n') ? '\r\n' : '\n';
  const normalized = text.replace(/\r?\n/g, eol);
  editor.replaceOffsets(offsets.start + offset, offsets.end + offset, normalized);
  section.set(offsets.start, { end: offsets.end, text: normalized });
}

function applyQuickResult(view: ResultView, item: TextResult, text: string) {
  const pending = item.pending;
  if (!pending) return;
  if (!item.previewOpen) {
    item.previewOpen = true;
    view.render();
    return;
  }
  const current = view.activeDocument();
  if (current?.editor !== pending.doc.editor) {
    toast(docT('Dokumen asli tidak aktif; hasil tidak diterapkan'), 'error');
    return;
  }
  text = sectionText(pending, text);
  if (resultWarnings(pending, text).length && !pending.doc.section && !item.warningConfirmed) {
    item.warningConfirmed = true;
    view.render();
    return;
  }
  try {
    applyDocumentResult(pending, current.editor, text);
  } catch (error) {
    toast(errMsg(error), 'error');
    return;
  }
  markApplied(item, pending, text);
  toast(docT('Diterapkan di editor; belum disimpan'), 'success');
  view.render();
}

function markApplied(item: TextResult, pending: PendingResult, text: string) {
  item.appliedPreview = resultPreview(pending, text);
  item.pending = undefined;
}

function cleanSections(view: ResultView, pending: PendingResult) {
  return view.results.flatMap(item => {
    const result = item.pending;
    if (!result || result.doc.section !== pending.doc.section || !result.doc.offsets) return [];
    const block = parseFences(item.text)[0];
    if (!block || resultWarnings(result, block.text).length) return [];
    return [{ item, result, text: sectionText(result, block.text), start: result.doc.offsets.start }];
  }).sort((left, right) => left.start - right.start);
}

function applyAllSections(view: ResultView, pending: PendingResult) {
  const target = view.activeDocument();
  if (target?.editor !== pending.doc.editor || target.editor.busy) return;
  try {
    for (const section of cleanSections(view, pending)) {
      applyDocumentResult(section.result, target.editor, section.text);
      markApplied(section.item, section.result, section.text);
    }
    toast(docT('Diterapkan di editor; belum disimpan'), 'success');
  } catch (error) {
    toast(errMsg(error), 'error');
  }
  view.render();
}

/** Puts finished LaTeX results in the open document; results that lose content wait for the user. */
export function applyLatexResults(items: { kind: string }[], doc: DocRef): number {
  const results = items.filter((item): item is TextResult => item.kind === 'text');
  let applied = 0;
  for (const item of results) {
    const { pending } = item;
    const block = pending && parseFences(item.text)[0];
    if (!pending || !block || pending.doc.editor !== doc.editor || pending.doc.original !== doc.original) continue;
    const { before, after } = resultPreview(pending, block.text);
    if (latexLosses(before, after).length) continue;
    const text = sectionText(pending, block.text);
    applyDocumentResult(pending, doc.editor, text);
    markApplied(item, pending, text);
    applied++;
  }
  return applied;
}

function quickControls(view: ResultView, item: TextResult, text: string): HTMLElement {
  const pending = item.pending;
  const warnings = pending ? resultWarnings(pending, text) : [];
  const batch = pending?.doc.section && (pending.doc.sectionCount ?? 0) > 1 &&
    view.results.find(result => result.pending?.doc.section === pending.doc.section) === item &&
    cleanSections(view, pending).length > 0;
  return h('div', {},
    ...warnings.map(warning => h('div', { class: 'ai-latex-warning', role: 'alert' }, warning)),
    h('div', { class: 'ai-doc-result-row' },
    h('button', { class: 'btn small primary', onclick: () => applyQuickResult(view, item, text) },
      item.warningConfirmed || (pending?.doc.section && warnings.length) ? t('Tetap terapkan') : docT('Terapkan')),
    batch ? h('button', { class: 'btn small', onclick: () => applyAllSections(view, pending) }, t('Terapkan semua')) : null,
    h('button', {
      class: 'btn small',
      onclick: () => {
        item.previewOpen = !item.previewOpen;
        view.render();
      },
    }, item.previewOpen ? docT('Sembunyikan diff') : docT('Lihat perubahan'))));
}

export function warningLabel(kind: ReturnType<typeof checkLatex>[number]['kind'], missing: string[]): string {
  const labels = {
    citation: t('Sitasi hilang: {0}'), label: t('Label hilang: {0}'),
    reference: t('Referensi hilang: {0}'), math: t('Rumus berubah atau hilang: {0}'),
    environment: t('Lingkungan berubah atau hilang: {0}'), braces: t('Kurung kurawal tidak seimbang'),
  };
  return labels[kind].replace('{0}', missing.join(', '));
}

function warningLabels(warning: ReturnType<typeof checkLatex>[number]): string[] {
  const labels: string[] = [];
  if (warning.missing.length || warning.kind === 'braces') labels.push(warningLabel(warning.kind, warning.missing));
  if (warning.added?.length) {
    const additions = {
      citation: t('Sitasi baru: {0}'), label: t('Label baru: {0}'), reference: t('Rujukan baru: {0}'),
      math: t('Rumus baru: {0}'), environment: t('Lingkungan baru: {0}'), braces: '',
    };
    labels.push(additions[warning.kind].replace('{0}', warning.added.join(', ')));
  }
  return labels;
}

function resultWarnings(pending: PendingResult, text: string): string[] {
  if (!isLatex(pending.doc.editor.language)) return [];
  const { original, offsets } = pending.doc;
  const preview = resultPreview(pending, text);
  const eol = original.includes('\r\n') ? '\r\n' : '\n';
  const replacement = preview.after.replace(/\r\n|\r|\n/g, eol);
  const after = offsets ? original.slice(0, offsets.start) + replacement + original.slice(offsets.end) : replacement;
  return checkLatex(original, after).flatMap(warningLabels);
}

function blockControls(view: ResultView, target: OpenDocument | null, text: string, label: string): HTMLElement {
  const row = h('div', { class: 'ai-doc-result-row' });
  if (label) row.append(h('span', { class: 'muted' }, label));
  if (target) {
    row.append(
      h('button', { class: 'btn small ai-insert-result', onclick: () => guardedInsert(view, target, text, 'insert') }, insertLabel(target.editor)),
      h('button', { class: 'btn small', onclick: () => guardedInsert(view, target, text, 'append') }, docT('Tambahkan di akhir')));
  }
  row.append(
    h('button', { class: 'btn small', onclick: () => newResultDocument(text, target) }, docT('Dokumen baru')),
    h('button', { class: 'btn small', onclick: () => copyResult(text) }, docT('Salin')));
  return row;
}

function wholeMessageMenu(view: ResultView, target: OpenDocument, text: string): HTMLElement {
  const label = docT('Seluruh pesan');
  return h('div', { class: 'ai-doc-result-row' }, documentMenu(label, () => [
    { label: insertLabel(target.editor), action: () => guardedInsert(view, target, text, 'insert') },
    { label: docT('Tambahkan di akhir'), action: () => guardedInsert(view, target, text, 'append') },
    { label: docT('Dokumen baru'), action: () => newResultDocument(text, target) },
    { label: docT('Salin'), action: () => copyResult(text) },
  ], label + ' ⋯'));
}

function resultPreview(pending: PendingResult, text: string) {
  const before = pending.doc.selection?.text ?? pending.doc.original;
  text = sectionText(pending, text);
  let after = pending.action === 'continue' ? before + text : text;
  if (isLatex(pending.doc.editor.language) && !pending.doc.selection &&
      (pending.action === 'continue' || pending.action === 'latexAbstract')) {
    const position = latexInsertionOffset(pending);
    after = before.slice(0, position) + latexInsertionText(pending, text) + before.slice(position);
  }
  return { before, after };
}

function sectionText(pending: PendingResult, text: string): string {
  if (!pending.doc.section) return text;
  const ending = pending.doc.selection?.text.match(/(?:\r?\n)+$/)?.[0] ?? '';
  return text.replace(/(?:\r?\n)+$/, '') + ending;
}

function latexInsertionOffset(pending: PendingResult): number {
  const text = pending.doc.original;
  if (pending.action === 'latexAbstract') {
    const title = /\\maketitle\b/.exec(text) ?? /\\begin\{document\}/.exec(text);
    return title ? title.index + title[0].length : 0;
  }
  const end = text.lastIndexOf('\\end{document}');
  return end < 0 ? text.length : end;
}

function latexInsertionText(pending: PendingResult, text: string): string {
  if (pending.action === 'latexAbstract' && !text.includes('\\begin{abstract}')) {
    return '\n\\begin{abstract}\n' + text + '\n\\end{abstract}\n';
  }
  return '\n' + text + '\n';
}

export function renderTextResult(item: TextResult, view: ResultView): HTMLElement {
  const message = h('div', { class: 'ai-msg bot', html: markdown(item.text) });
  const blocks = parseFences(item.text);
  const target = view.activeDocument();
  if (!blocks.length && !target) return message;
  const box = h('div', { class: 'ai-doc-result' }, message);
  const pending = target && !view.busy && blocks.length === 1 ? item.pending : undefined;
  if (pending) box.append(quickControls(view, item, blocks[0].text));
  if (item.appliedPreview) {
    box.append(h('div', { class: 'muted' }, t('Sudah diterapkan di dokumen ini; belum disimpan. Ctrl+Z untuk membatalkan.')));
    if (item.previewOpen && !view.busy) box.append(renderDiff(item.appliedPreview.before, item.appliedPreview.after));
    return box;
  }
  for (const [index, block] of blocks.entries()) {
    if (pending && target && isLatex(target.editor.language)) continue;
    const label = blocks.length > 1 ? docT('Blok {0}', index + 1) : '';
    box.append(blockControls(view, target, block.text, label));
  }
  if (target && !(pending && isLatex(target.editor.language))) box.append(wholeMessageMenu(view, target, item.text));
  if (item.previewOpen && !view.busy) {
    const preview = pending && resultPreview(pending, blocks[0].text);
    if (preview) box.append(renderDiff(preview.before, preview.after));
  }
  return box;
}
