import type { LatexView } from './latexview';
import { t } from './i18n';
import { errMsg, h, openModal, promptText, toast, type MenuItem } from './ui';
import { texWordCount } from './latexlang';
import { ListDir, RemoveTexAux } from '../wailsjs/go/main/App';
import { record, texPath } from './latexdata';

interface Choice<T> {
  value: T;
  name: string;
  detail?: string;
  level?: number;
}

export async function pickTexItem<T>(title: string, items: Choice<T>[]): Promise<T | null> {
  const filter = h('input', { type: 'search', 'aria-label': t('Saring daftar'), placeholder: t('Saring daftar') });
  const list = h('div', { class: 'latex-picker-list' });
  const body = h('div', { class: 'form' }, filter, list);
  let selected: Choice<T> | undefined;
  const paint = () => {
    const query = filter.value.trim().toLocaleLowerCase();
    const rows = items.filter(item => (item.name + ' ' + (item.detail ?? '')).toLocaleLowerCase().includes(query));
    list.replaceChildren(...rows.map(item => {
      const entry = h('button', { type: 'button', class: 'latex-result', onclick: () => {
        selected = item;
        list.closest('.modal')?.querySelector<HTMLButtonElement>('.modal-buttons .primary')?.click();
      } }, h('span', {}, item.name), h('small', {}, item.detail ?? ''));
      entry.style.paddingInlineStart = 8 + 10 * Math.min(7, item.level ?? 0) + 'px';
      return entry;
    }));
    selected = rows[0];
    if (!rows.length) list.append(h('div', { class: 'modal-text' }, t('Tidak ada hasil.')));
  };
  filter.addEventListener('input', paint);
  body.addEventListener('keydown', event => {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
    const entries = [...list.querySelectorAll('button')];
    const index = entries.findIndex(entry => entry === document.activeElement);
    const target = event.key === 'ArrowDown' ? index + 1 : index - 1;
    (entries[target] ?? filter).focus();
    event.preventDefault();
  });
  paint();
  const result = await openModal(title, body, [
    { label: t('Batal'), value: 'cancel' }, { label: t('Pilih'), value: 'ok', primary: true },
  ], value => value !== 'ok' || !!selected, 'wide');
  return result === 'ok' ? selected?.value ?? null : null;
}

const auxiliaries = ['.aux', '.log', '.out', '.toc', '.lof', '.lot', '.bbl', '.blg', '.bcf', '.run.xml', '.fls',
  '.fdb_latexmk', '.nav', '.snm', '.vrb', '.synctex.gz'];
const figure = '\\begin{figure}\n  \\centering\n  \\includegraphics[width=\\linewidth]{image}\n  \\caption{}\n  \\label{fig:}\n\\end{figure}';

export function latexTable(rows: number, columns: number) {
  const row = '  ' + Array<string>(columns).fill('{}').join(' & ') + ' \\\\';
  return ['\\begin{table}', '  \\centering', '\\begin{tabular}{' + 'l'.repeat(columns) + '}',
    ...Array<string>(rows).fill(row), '\\end{tabular}', '  \\caption{}', '  \\label{tab:}', '\\end{table}'].join('\n');
}

async function table(view: LatexView) {
  const rows = h('input', { type: 'number', min: '1', max: '100', value: '3' });
  const columns = h('input', { type: 'number', min: '1', max: '30', value: '3' });
  const error = h('div', { class: 'modal-text', role: 'status' });
  const body = h('div', { class: 'form' }, h('label', {}, t('Baris'), rows), h('label', {}, t('Kolom'), columns), error);
  const result = await openModal(t('Sisipkan tabel'), body, [
    { label: t('Batal'), value: 'cancel' }, { label: t('Sisipkan'), value: 'ok', primary: true },
  ], value => {
    if (value !== 'ok' || rows.value && columns.value && rows.checkValidity() && columns.checkValidity()) return true;
    error.textContent = t('Masukkan 1–100 baris dan 1–30 kolom.');
    return false;
  });
  if (result === 'ok' && !view.closed) view.editor.insertOrReplace(latexTable(rows.valueAsNumber, columns.valueAsNumber));
}

async function insertKey(view: LatexView, command: 'cite' | 'ref') {
  const project = await view.refreshProject();
  if (!project || view.closed) {
    if (!view.closed) toast(t('Simpan dokumen LaTeX terlebih dahulu.'));
    return;
  }
  const items = command === 'cite'
    ? project.cites.map(cite => ({ name: cite.key, value: cite.key, detail: [cite.title, cite.author, cite.year].filter(Boolean).join(' · ') }))
    : project.labels.map(label => ({ name: label.name, value: label.name, detail: label.file + ':' + label.line }));
  const key = await pickTexItem(command === 'cite' ? t('Sisipkan sitasi') : t('Sisipkan referensi'), items);
  if (key && !/[{}\\\r\n%]/.test(key) && !view.closed) view.editor.insertOrReplace('\\' + command + '{' + key + '}');
}

async function setMain(view: LatexView) {
  const root = /^%[ \t]*!TeX[ \t]+root[ \t]*=[ \t]*([^\r\n]*)(?:\r?\n|$)/im;
  const current = view.editor.text().match(root)?.[1]?.trim() ?? '';
  const path = await promptText(t('Ubah file utama'), t('Path file utama relatif terhadap sumber'), current);
  if (!path || view.closed) return;
  if (path.length > 4096 || /^[\/\\]|[:\\%\x00-\x1f]/.test(path) || !/\.(tex|ltx)$/i.test(path)) {
    toast(t('Masukkan path relatif ke file .tex atau .ltx.'), 'error');
    return;
  }
  const match = root.exec(view.editor.text());
  const start = match?.index ?? 0;
  view.editor.replaceOffsets(start, start + (match?.[0].length ?? 0), '% !TeX root = ' + path + '\n');
}

async function auxiliaryFiles(session: string, main: string) {
  const separator = main.lastIndexOf('/');
  const folder = main.slice(0, separator + 1);
  const name = main.slice(separator + 1);
  if (!/\.(tex|ltx)$/i.test(name)) return [];
  const stem = name.replace(/\.[^.]+$/, '');
  const allowed = new Set(auxiliaries.map(extension => stem + extension));
  const listing = record(await ListDir(session, folder));
  if (!Array.isArray(listing.entries) || listing.entries.length > 100000) throw new Error(t('Daftar file tidak valid.'));
  return listing.entries.flatMap(value => {
    const entry = record(value);
    if (typeof entry.name !== 'string' || !allowed.has(entry.name) || entry.isDir !== false || entry.isLink !== false) return [];
    if (typeof entry.mode !== 'string' || !entry.mode.startsWith('-')) return [];
    return [texPath(folder + entry.name)];
  });
}

async function clean(view: LatexView) {
  const project = await view.refreshProject();
  if (!project || view.closed || view.building) return;
  const main = texPath(project.main);
  const session = view.sessionId;
  const files = await auxiliaryFiles(session, main);
  if (view.closed || view.building) return;
  if (!files.length) { toast(t('Tidak ada file bantu untuk dibersihkan.')); return; }
  const choice = await openModal(t('Bersihkan file bantu'), h('div', {},
    h('p', {}, t('Hapus file hasil kompilasi berikut? PDF dan sumber tidak ikut dihapus.')),
    h('pre', { class: 'latex-log', tabindex: '0' }, files.join('\n'))),
  [{ label: t('Batal'), value: 'cancel' }, { label: t('Hapus'), value: 'delete', primary: true }]);
  if (choice !== 'delete' || view.closed || view.building) return;
  const names = files.map(file => file.slice(file.lastIndexOf('/') + 1));
  await RemoveTexAux(session, main, names);
  toast(t('{0} file bantu dihapus.', names.length), 'success');
}

export function latexMenu(view: LatexView): MenuItem[] {
  const editor = view.editor;
  const item = (label: string, action: () => unknown): MenuItem => ({
    label: t(label), action: () => {
      if (view.closed) return;
      void Promise.resolve().then(action).catch(error => { if (!view.closed) toast(errMsg(error), 'error'); });
    },
  });
  const insert = (label: string, text: string) => item(label, () => editor.insertOrReplace(text));
  const wrap = (label: string, command: string) =>
    item(label, () => editor.insertOrReplace('\\' + command + '{' + editor.selectedText() + '}'));
  return [
    insert('Sisipkan gambar', figure),
    item('Sisipkan tabel', () => table(view)),
    insert('Sisipkan persamaan', '\\begin{equation}\n  \n\\end{equation}'),
    insert('Sisipkan daftar berpoin', '\\begin{itemize}\n  \\item \n\\end{itemize}'),
    insert('Sisipkan daftar bernomor', '\\begin{enumerate}\n  \\item \n\\end{enumerate}'),
    item('Sisipkan sitasi', () => insertKey(view, 'cite')),
    item('Sisipkan referensi', () => insertKey(view, 'ref')),
    { sep: true },
    wrap('Tebal', 'textbf'), wrap('Miring', 'textit'), wrap('Penekanan', 'emph'), wrap('Bagian', 'section'),
    item('Alihkan komentar', () => editor.code?.getAction('editor.action.commentLine')?.run()),
    item('Hitung kata LaTeX', () => toast(t('{0} kata dalam sumber LaTeX', texWordCount(editor.text())))),
    { sep: true },
    { ...item('Bersihkan file bantu', () => clean(view)), disabled: view.building },
    item('Ubah file utama', () => setMain(view)),
  ];
}
