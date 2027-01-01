import { FileExists, PickSaveFile, SaveEditedFile } from '../wailsjs/go/main/App';
import { hooks } from './state';
import { confirmDialog, errMsg, h, openModal } from './ui';
import { t } from './i18n';

interface SaveTarget {
  id: string;
  path: string;
}

interface SaveDocument {
  encoding: string;
  readText: () => string;
  isDisposed: () => boolean;
}

export async function chooseSaveTarget(fileName: string): Promise<SaveTarget | null> {
  const servers = hooks.allPanes().filter(p => p.connected && !p.local);
  let id = 'local';
  let path = '';
  if (servers.length) {
    const select = h('select', { 'aria-label': t('Lokasi penyimpanan') }, h('option', { value: 'local' }, t('Komputer ini')),
      ...servers.map(p => h('option', { value: p.sessionId }, p.title)));
    const input = h('input', { type: 'text', 'aria-label': t('Path file'), spellcheck: 'false' });
    const change = () => {
      const server = servers.find(p => p.sessionId === select.value);
      input.hidden = !server;
      input.value = (server?.sb.path || '/').replace(/\/$/, '') + '/' + fileName;
    };
    select.addEventListener('change', change);
    change();
    let answer: string | null;
    try {
      answer = await openModal(t('Simpan sebagai…'), h('div', { class: 'form' }, select, input), [
        { label: t('Batal'), value: 'cancel' },
        { label: t('Simpan'), value: 'ok', primary: true },
      ]);
    } finally {
      select.removeEventListener('change', change);
    }
    if (answer !== 'ok') return null;
    id = select.value;
    if (id !== 'local') {
      path = input.value.trim();
      const server = servers.find(p => p.sessionId === id);
      if (!server) return null;
      if (path && !path.startsWith('/')) {
        const folder = (server.sb.path || '/').replace(/\/$/, '');
        path = folder + '/' + path;
      }
    }
  }
  if (id === 'local') {
    const picked: unknown = await PickSaveFile(fileName);
    if (typeof picked !== 'string') return null;
    path = picked;
  }
  if (!path || path.includes('\0')) return null;
  return { id, path };
}

export async function saveToTarget({ id, path }: SaveTarget, document: SaveDocument) {
  if (id !== 'local' && await FileExists(id, path)) {
    if (document.isDisposed()) return null;
    const overwrite = await confirmDialog(t('Simpan sebagai…'), t('File sudah ada. Timpa?'), t('Timpa'));
    if (!overwrite) return null;
  }
  if (document.isDisposed()) return null;
  const { encoding } = document;
  try {
    const stamp = await SaveEditedFile(id, path, document.readText(), encoding, '', true);
    return { stamp, encoding };
  } catch (error) {
    if (document.isDisposed() || !errMsg(error).startsWith('encoding:')) throw error;
    const useUtf8 = await confirmDialog(t('Encoding'), t('Simpan sebagai UTF-8?'), t('Simpan'));
    if (!useUtf8) throw error;
    if (document.isDisposed()) return null;
    const stamp = await SaveEditedFile(id, path, document.readText(), 'utf-8', '', true);
    return { stamp, encoding: 'utf-8' };
  }
}
