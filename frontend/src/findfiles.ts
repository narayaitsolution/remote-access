import { CancelFind, FindInFiles, PickFolder } from '../wailsjs/go/main/App';
import type { main } from '../wailsjs/go/models';
import type { EditorView } from './editor';
import type { OpenDocument, OpenSearchReply, OpenSearchRequest, OpenSearchResult } from './findopen.worker';
import { hooks } from './state';
import type { Pane } from './pane';
import { t } from './i18n';
import { errMsg, h, openModal } from './ui';

const WORKER_TIMEOUT_MS = 2500;
const MAX_BACKEND_MATCHES = 2000;
const SEARCH_TIMEOUT = 'Waktu pencarian habis. Coba pola yang lebih sederhana.';

interface Result {
  path: string;
  matches: main.FindMatch[];
  pane?: Pane;
  editor?: EditorView;
}

interface SearchResults {
  groups: Map<string, Result>;
  notes: string[];
}

interface Selection {
  result: Result;
  match: main.FindMatch;
}

let requestId = 0;

function initialFolder(editor: EditorView | undefined, origin: Pane | null, source: Pane) {
  if (!editor || editor.untitled) return origin?.explorer?.path ?? source.sb.path;
  return editor.path.slice(0, editor.path.lastIndexOf('/')) || '/';
}

function checkBox(label: string, box: HTMLInputElement) {
  return h('label', { class: 'check' }, box, t(label));
}

function searchForm(editor: EditorView | undefined, origin: Pane | null, source: Pane) {
  const input = h('input', { type: 'text', value: editor?.selectedText() ?? '', spellcheck: 'false' });
  const dir = h('input', { type: 'text', value: initialFolder(editor, origin, source), spellcheck: 'false' });
  const glob = h('input', { type: 'text', placeholder: '*.txt;*.md', spellcheck: 'false' });
  const scope = h('select', {}, h('option', { value: 'folder' }, t('Folder')), h('option', { value: 'open' }, t('Semua dokumen terbuka')));
  const regex = h('input', { type: 'checkbox' });
  const matchCase = h('input', { type: 'checkbox' });
  const wholeWord = h('input', { type: 'checkbox' });
  const recursive = h('input', { type: 'checkbox', checked: true });
  const results = h('div', { class: 'ed-find-results' });
  const status = h('div', { role: 'status' });
  const browse = h('button', { class: 'btn', onclick: async () => {
    try {
      const path: unknown = await PickFolder();
      if (typeof path === 'string' && path && dir.isConnected) dir.value = path;
    } catch (error) {
      if (status.isConnected) status.textContent = errMsg(error);
    }
  } }, t('Pilih…'));
  const folder = h('label', {}, t('Folder'), h('div', { class: 'input-row' }, dir, source.local ? browse : null));
  const options = h('div', { class: 'ed-find-options' },
    checkBox('Regex', regex),
    checkBox('Peka huruf besar/kecil', matchCase),
    checkBox('Kata utuh', wholeWord),
    checkBox('Termasuk subfolder', recursive),
  );
  const body = h('div', { class: 'form' },
    h('label', {}, t('Pola pencarian'), input),
    h('label', {}, t('Lingkup'), scope),
    folder,
    h('label', {}, t('Filter file'), glob),
    options, status, results);
  const query = (reqId: string): main.FindQuery => ({
    reqId,
    dir: dir.value,
    pattern: input.value,
    glob: glob.value,
    regex: regex.checked,
    matchCase: matchCase.checked,
    wholeWord: wholeWord.checked,
    recursive: recursive.checked,
  });
  return { body, input, scope, folder, recursive, status, results, query };
}

function addMatch(groups: Map<string, Result>, key: string, match: main.FindMatch, document?: { pane: Pane; editor: EditorView }) {
  const group = groups.get(key);
  if (group) group.matches.push(match);
  else groups.set(key, { path: match.path, matches: [match], ...document });
}

function isMatch(value: unknown): value is main.FindMatch {
  if (typeof value !== 'object' || value === null) return false;
  const match = value as Record<string, unknown>;
  return typeof match.path === 'string' && typeof match.text === 'string'
    && positiveInteger(match.line) && positiveInteger(match.col)
    && typeof match.length === 'number' && Number.isSafeInteger(match.length) && match.length >= 0;
}

function positiveInteger(value: unknown) {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0;
}

async function searchFolder(source: Pane, query: main.FindQuery): Promise<SearchResults> {
  const response: unknown = await FindInFiles(source.sessionId, query);
  if (typeof response !== 'object' || response === null) throw new Error(t('Hasil pencarian tidak valid.'));
  const { matches, truncated } = response as Record<string, unknown>;
  const rows: unknown = matches ?? [];
  if ((truncated !== undefined && typeof truncated !== 'boolean') || !Array.isArray(rows) || rows.length > MAX_BACKEND_MATCHES || !rows.every(isMatch)) {
    throw new Error(t('Hasil pencarian tidak valid.'));
  }
  const groups = new Map<string, Result>();
  for (const match of rows) addMatch(groups, match.path, match);
  return { groups, notes: truncated ? [t('Hasil dipotong')] : [] };
}

function runOpenSearch(request: OpenSearchRequest, signal: AbortSignal): Promise<OpenSearchResult> {
  return new Promise((resolve, reject) => {
    const worker = new Worker(new URL('./findopen.worker.ts', import.meta.url), { type: 'module' });
    const stop = () => {
      clearTimeout(timer);
      signal.removeEventListener('abort', abort);
      worker.terminate();
    };
    const fail = (message: string) => {
      stop();
      reject(new Error(message));
    };
    const abort = () => fail(t('Pencarian dibatalkan'));
    const timer = window.setTimeout(() => fail(t(SEARCH_TIMEOUT)), WORKER_TIMEOUT_MS);
    signal.addEventListener('abort', abort, { once: true });
    worker.onmessage = (event: MessageEvent<OpenSearchReply>) => {
      stop();
      if ('patternTooLong' in event.data) reject(new Error(t('Pola pencarian atau filter file terlalu panjang.')));
      else if ('error' in event.data) reject(new Error(event.data.error));
      else resolve(event.data.result);
    };
    worker.onerror = event => fail(event.message || t('Pencarian dokumen gagal.'));
    try {
      worker.postMessage(request);
    } catch (error) {
      fail(errMsg(error));
    }
  });
}

async function searchOpenDocuments(query: main.FindQuery, signal: AbortSignal): Promise<SearchResults> {
  const openEditors: { pane: Pane; editor: EditorView }[] = [];
  const documents: OpenDocument[] = [];
  for (const pane of hooks.allPanes()) {
    const editor = pane.editor?.peekEditor?.();
    if (!editor) continue;
    openEditors.push({ pane, editor });
    documents.push({ path: editor.path, name: editor.fileName, text: editor.text() });
  }
  const response = await runOpenSearch({ query, documents }, signal);
  const groups = new Map<string, Result>();
  for (const { documentIndex, match } of response.matches) {
    const document = openEditors[documentIndex];
    addMatch(groups, String(document.pane.id), match, document);
  }
  const notes = [];
  if (response.truncated) notes.push(t('Hasil dipotong'));
  if (response.skippedLineLimit) notes.push(t('Baris lebih dari {0} karakter dilewati.', response.skippedLineLimit));
  if (response.timedOut) notes.push(t(SEARCH_TIMEOUT));
  return { groups, notes };
}

function renderResults(container: HTMLElement, results: SearchResults, select: (item: Selection) => void) {
  for (const result of results.groups.values()) {
    const path = h('strong', {});
    path.textContent = result.path;
    const section = h('section', {}, path);
    for (const match of result.matches) {
      const button = h('button', { class: 'btn small ghost', onclick: () => select({ result, match }) });
      button.textContent = match.line + ':' + match.col + '  ' + match.text;
      section.append(button);
    }
    container.append(section);
  }
}

async function revealResult(source: Pane, { result, match }: Selection) {
  const pane = result.pane ?? await hooks.openEditor(source, match.path);
  if (!pane || !hooks.allPanes().includes(pane)) return;
  if (result.editor && pane.editor?.peekEditor?.() !== result.editor) return;
  hooks.focusPane(pane);
  pane.editor?.codeEditor?.().selectMatch(match.line, match.col, match.length);
}

function searchController(form: ReturnType<typeof searchForm>, source: Pane, select: (item: Selection) => void) {
  let current: { id: string; controller: AbortController; folder: boolean } | undefined;
  const stop = () => {
    if (!current) return;
    const { id, controller, folder } = current;
    current = undefined;
    controller.abort();
    if (folder) {
      void CancelFind(id).catch(error => console.warn('Could not cancel file search:', errMsg(error)));
    }
    form.status.textContent = t('Pencarian dibatalkan');
  };
  const search = async () => {
    stop();
    if (!form.input.value) {
      form.input.focus();
      return;
    }
    const id = 'editor-' + ++requestId;
    const controller = new AbortController();
    const folder = form.scope.value === 'folder';
    current = { id, controller, folder };
    form.results.replaceChildren();
    form.status.textContent = t('Mencari…');
    const query = form.query(id);
    try {
      const results = folder ? await searchFolder(source, query) : await searchOpenDocuments(query, controller.signal);
      if (current?.id !== id || !form.body.isConnected) return;
      renderResults(form.results, results, select);
      form.status.textContent = [t('{0} file ditemukan', results.groups.size), ...results.notes].join(' · ');
    } catch (error) {
      if (current?.id === id && form.body.isConnected) form.status.textContent = errMsg(error);
    } finally {
      if (current?.id === id) current = undefined;
    }
  };
  return { search, stop };
}

export async function findFiles(editor?: EditorView) {
  const origin = hooks.activePane();
  const source = origin?.editorSrc ?? hooks.localPane();
  const form = searchForm(editor, origin, source);
  const picked: { selection?: Selection } = {};
  const controller = searchController(form, source, selection => {
    picked.selection = selection;
    form.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  });
  const scopeChanged = () => {
    controller.stop();
    const open = form.scope.value === 'open';
    form.folder.hidden = open;
    form.recursive.disabled = open;
  };
  form.scope.addEventListener('change', scopeChanged);
  try {
    await openModal(t('Cari dalam file…'), form.body, [
      { label: t('Tutup'), value: 'close' },
      { label: t('Batalkan pencarian'), value: 'cancel' },
      { label: t('Cari'), value: 'search', primary: true },
    ], value => {
      if (value === 'search') void controller.search();
      if (value === 'cancel') controller.stop();
      return value === 'close';
    }, 'wide');
  } finally {
    form.scope.removeEventListener('change', scopeChanged);
    controller.stop();
  }
  if (picked.selection) await revealResult(source, picked.selection);
}
