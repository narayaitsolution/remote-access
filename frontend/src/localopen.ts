import { LocalFileKind, OpenLocalFile } from '../wailsjs/go/main/App';
import { icons } from './icons';
import { t } from './i18n';
import { hooks, store } from './state';
import { confirmDialog, h, openModal, toast, type MenuItem } from './ui';

const runLabel = 'Jalankan / buka dengan aplikasi bawaan';
const scriptExtension = /\.(bat|cmd|ps1|psm1|psd1|vbs|js|wsf|hta|reg|ahk|ahk2|au3|sh|bash|zsh|fish|ksh|csh|py|pyw|pl|rb|lua|command)$/i;

export function nativeLocalPath(path: string): string {
  if (store.os !== 'windows') return path;
  if (path.startsWith('/UNC/')) return '\\\\' + path.slice('/UNC/'.length).replace(/\//g, '\\');
  const drive = path.match(/^\/([a-zA-Z]:)(\/.*)?$/);
  if (!drive) return path;
  return drive[1] + (drive[2] || '/').replace(/\//g, '\\');
}

/** Folder part as shown above a document, with its last separator. */
export function shownFolder(sessionId: string, path: string): string {
  const shown = sessionId === 'local' ? nativeLocalPath(path) : path;
  return shown.slice(0, Math.max(shown.lastIndexOf('/'), shown.lastIndexOf('\\')) + 1);
}

async function getLocalFileKind(path: string) {
  const kind: unknown = await LocalFileKind(path);
  if (kind === 'viewer' || kind === 'text' || kind === 'office' || kind === 'app' || kind === 'program') return kind;
  throw new Error(t('Jenis file lokal tidak valid.'));
}

function openError(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

async function confirmLocalProgram(path: string): Promise<boolean> {
  const body = h('div', { class: 'modal-text' },
    h('p', {}, t('Jalankan atau buka file ini?')),
    h('code', { style: 'overflow-wrap: anywhere; white-space: pre-wrap' }, path));
  const answer = await openModal(t(runLabel), body, [
    { label: t('Batal'), value: 'cancel', primary: true },
    { label: t('Buka'), value: 'open', danger: true },
  ]);
  return answer === 'open';
}

export async function openLocalFile(path: string, name: string, current = () => true) {
  if (!current()) return;
  try {
    const kind = await getLocalFileKind(path);
    if (!current()) return;
    if (kind === 'text' || kind === 'viewer') await hooks.openEditor(hooks.localPane(), path);
    else await openLocalWithDefault(path, name, current);
  } catch (err) {
    if (current()) toast(t('Tidak bisa membuka {0}: {1}', name, openError(err)), 'error');
  }
}

async function openLocalWithDefault(path: string, name: string, current: () => boolean) {
  if (!current()) return;
  try {
    try {
      await OpenLocalFile(path, false);
    } catch (err) {
      const message = openError(err);
      if (!current()) return;
      if (!message.startsWith('confirm:')) throw err;
      const ok = await confirmLocalProgram(message.slice('confirm:'.length));
      if (ok && current()) await OpenLocalFile(path, true);
    }
  } catch (err) {
    if (!current()) return;
    const message = openError(err);
    if (message.startsWith('noapp:')) {
      const ok = await confirmDialog(t('Aplikasi Office belum ada'), t('{0}. Pasang LibreOffice (gratis) sekarang?', message.slice('noapp:'.length)), t('Pasang…'));
      if (ok && current()) hooks.showSetup('office');
      return;
    }
    toast(t('Tidak bisa membuka {0}: {1}', name, message), 'error');
  }
}

export async function localFileMenu(path: string, name: string, current: () => boolean): Promise<MenuItem[]> {
  const kind = await getLocalFileKind(path).catch(err => {
    if (current()) toast(t('Tidak bisa membuka {0}: {1}', name, openError(err)), 'error');
    return undefined;
  });
  const items: MenuItem[] = [
    { label: t('Buka'), icon: icons.file, hint: 'Enter', action: () => { void openLocalFile(path, name, current); } },
  ];
  if (kind && kind !== 'text') items.push({ label: t('Buka sebagai teks di editor'), icon: icons.file, action: () => {
    if (current()) void hooks.openEditor(hooks.localPane(), path, true);
  } });
  const filename = store.os === 'windows' ? name.replace(/[. ]+$/, '') : name;
  items.push({
    label: t(kind === 'program' || scriptExtension.test(filename) ? runLabel : 'Buka dengan aplikasi bawaan'),
    icon: icons.file, action: () => { void openLocalWithDefault(path, name, current); },
  });
  return items;
}
