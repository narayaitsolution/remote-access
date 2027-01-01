import type { EditorView } from './editor';
import { hooks, store } from './state';
import { errMsg, h, toast, type MenuItem } from './ui';
import { t } from './i18n';
import { keyOf } from './keys';
import { textOps } from './textops';
import { newLatexDocument } from './latextemplates';
import { isLatex, LATEX_ACTIONS } from './latexai';

const aiActions = [
  ['review', 'Review'], ['proofread', 'Perbaiki ejaan'], ['improve', 'Perbagus'], ['shorten', 'Persingkat'],
  ['continue', 'Lanjutkan'], ['summarize', 'Ringkas'], ['translate', 'Terjemahkan…'], ['explain', 'Jelaskan'],
];

export const aiActionsFor = (language: string) => isLatex(language) ? LATEX_ACTIONS : aiActions;

interface EditorMenuActions {
  showMenu: (event: MouseEvent, items: MenuItem[]) => void;
  runAction: (id: string) => void;
  editLines: (operation: (text: string, size: number) => string) => void;
  hasSelection: () => boolean;
  toggleDisplay: (key: 'editorMinimap' | 'editorWhitespace') => void;
  zoom: (delta: number) => void;
  format: () => Promise<void>;
  toggleWrap: () => void;
  encodingItems: () => MenuItem[];
  eolItems: () => MenuItem[];
  pickLanguage: () => Promise<void>;
}

function action(label: string, run: () => void, key?: string): MenuItem {
  return { label: t(label), action: run, hint: key ? keyOf(key) : undefined };
}

function commandItem(actions: EditorMenuActions, label: string, id: string) {
  return action(label, () => actions.runAction(id));
}

function fileItems(editor: EditorView): MenuItem[] {
  return [
    action('Dokumen baru', () => void hooks.newDocument(), 'editor_new'),
    action('Dokumen LaTeX baru…', () => void newLatexDocument()),
    action('Buka file…', () => void hooks.openDocuments(), 'editor_open'),
    action('Buka folder…', () => void hooks.openFolder()),
    action('Simpan', () => void editor.save(), 'editor_save'),
    action('Simpan sebagai…', () => void editor.saveAs(), 'editor_save_as'),
    action('Simpan semua', () => void hooks.saveAll(), 'editor_save_all'),
    { ...action('Muat ulang dari disk', () => void editor.reload(true).catch(e => toast(errMsg(e), 'error'))), disabled: editor.untitled },
    ...(store.settings.recentFiles?.length ? [{ sep: true }, { label: t('File terbaru'), disabled: true }] : []),
    ...(store.settings.recentFiles ?? []).map(path => ({ label: path, action: () => void hooks.openEditor(hooks.localPane(), path) })),
  ];
}

function editItems(editor: EditorView, actions: EditorMenuActions): MenuItem[] {
  const command = (label: string, id: string) => commandItem(actions, label, id);
  const edit = (label: string, operation: (text: string, size: number) => string) => action(label, () => actions.editLines(operation));
  return [
    command('Urungkan', 'undo'),
    command('Ulangi', 'redo'),
    command('Duplikat baris', 'editor.action.copyLinesDownAction'),
    command('Pindah baris ke atas', 'editor.action.moveLinesUpAction'),
    command('Pindah baris ke bawah', 'editor.action.moveLinesDownAction'),
    command('Hapus baris', 'editor.action.deleteLines'),
    action('Gabung baris', () => {
      if (actions.hasSelection()) actions.editLines(textOps.join);
      else actions.runAction('editor.action.joinLines');
    }),
    command('Alihkan komentar', 'editor.action.commentLine'),
    command('Huruf besar', 'editor.action.transformToUppercase'),
    command('Huruf kecil', 'editor.action.transformToLowercase'),
    command('Kapitalisasi judul', 'editor.action.transformToTitlecase'),
    edit('Urutkan A–Z', textOps.sort),
    edit('Urutkan Z–A', textOps.reverseSort),
    edit('Hapus baris duplikat', textOps.unique),
    edit('Hapus baris kosong', textOps.compact),
    edit('Hapus spasi di akhir baris', textOps.trim),
    edit('Tab menjadi spasi', textOps.expand),
    edit('Spasi menjadi tab', textOps.compress),
    action('Sisipkan tanggal dan waktu', () => editor.insertOrReplace(new Date().toLocaleString(document.documentElement.lang))),
    action('Pilihan kolom dan banyak kursor', () => toast(t('Gunakan Shift+Alt+seret untuk memilih kolom, atau Alt+klik untuk menambah kursor.'))),
    action('Format dokumen', () => void actions.format()),
  ];
}

function findItems(editor: EditorView, actions: EditorMenuActions): MenuItem[] {
  const command = (label: string, id: string) => commandItem(actions, label, id);
  return [
    command('Cari', 'actions.find'),
    command('Ganti', 'editor.action.startFindReplaceAction'),
    command('Hasil berikutnya', 'editor.action.nextMatchFindAction'),
    command('Hasil sebelumnya', 'editor.action.previousMatchFindAction'),
    action('Cari dalam file…', () => void editor.findFiles(), 'find_in_files'),
    command('Ke baris…', 'editor.action.gotoLine'),
    action('Alihkan penanda', () => editor.bookmark('toggle'), 'editor_bookmark'),
    action('Penanda berikutnya', () => editor.bookmark('next'), 'editor_bookmark_next'),
    action('Penanda sebelumnya', () => editor.bookmark('prev'), 'editor_bookmark_prev'),
    action('Hapus semua penanda', () => editor.bookmark('clear')),
    command('Ke pasangan kurung', 'editor.action.jumpToBracket'),
  ];
}

function viewItems(actions: EditorMenuActions): MenuItem[] {
  const command = (label: string, id: string) => commandItem(actions, label, id);
  return [
    action('Bungkus baris panjang', () => actions.toggleWrap(), 'editor_wrap'),
    action('Alihkan minimap', () => actions.toggleDisplay('editorMinimap')),
    action('Alihkan spasi dan karakter kontrol', () => actions.toggleDisplay('editorWhitespace')),
    command('Lipat semua', 'editor.foldAll'),
    command('Buka semua lipatan', 'editor.unfoldAll'),
    action('Perbesar', () => actions.zoom(1)),
    action('Perkecil', () => actions.zoom(-1)),
    command('Palet perintah editor', 'editor.action.quickCommand'),
  ];
}

export function editorMenuButtons(editor: EditorView, actions: EditorMenuActions) {
  const menus: [string, () => MenuItem[]][] = [
    ['File', () => fileItems(editor)],
    ['Edit', () => editItems(editor, actions)],
    ['Cari', () => findItems(editor, actions)],
    ['Tampilan', () => viewItems(actions)],
    ['Encoding', () => [...actions.encodingItems(), { sep: true }, ...actions.eolItems()]],
    ['Bahasa', () => [action('Pilih bahasa', () => void actions.pickLanguage(), 'editor_language')]],
    ['AI', () => aiActionsFor(editor.language).map(([id, label]) => action(label, () => hooks.aiAction(id)))],
  ];
  const buttons = menus.map(([label, items]) => h('button', {
    class: 'ed-st-btn',
    'aria-haspopup': 'menu',
    onclick: (event: MouseEvent) => actions.showMenu(event, items()),
  }, t(label)));
  return h('nav', { class: 'ed-menus', 'aria-label': t('Menu editor') }, ...buttons);
}
