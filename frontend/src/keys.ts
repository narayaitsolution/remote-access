// Shortcuts: what can be remapped, matching a key event against a spec such as
// "Ctrl+Shift+T" or "Ctrl+K M", and the Keymap dialog. The values live in
// settings.keys (config.toml, [settings.keys]); '' means no shortcut.
import { GetDefaultKeys } from '../wailsjs/go/main/App';
import { hooks, saveSettingsSoon, store } from './state';
import { h, openModal } from './ui';
import { t } from './i18n';
import type * as Monaco from 'monaco-editor';

/** Where a shortcut works. 'global' ones are seen first, everywhere. */
type Scope = 'global' | 'terminal' | 'editor' | 'picker' | 'files';
interface Action { id: string; scope: Scope; label: () => string; chord?: boolean }

const act = (id: string, scope: Scope, label: () => string, chord = false): Action => ({ id, scope, label, chord });

const GROUPS: { title: () => string; actions: Action[] }[] = [
  { title: () => t('Tab dan panel'), actions: [
    act('new_tab', 'global', () => t('Tab baru')),
    act('next_tab', 'global', () => t('Tab berikutnya')),
    act('prev_tab', 'global', () => t('Tab sebelumnya')),
    ...[1, 2, 3, 4, 5, 6, 7, 8, 9].map(n => act('tab_' + n, 'global', () => t('Pindah ke tab {0}', n))),
    act('split_vertical', 'global', () => t('Bagi panel secara vertikal')),
    act('split_horizontal', 'global', () => t('Bagi panel secara horizontal')),
    act('close_pane', 'global', () => t('Tutup split / tab')),
    act('focus_left', 'global', () => t('Pindah ke panel kiri')),
    act('focus_right', 'global', () => t('Pindah ke panel kanan')),
    act('focus_up', 'global', () => t('Pindah ke panel atas')),
    act('focus_down', 'global', () => t('Pindah ke panel bawah')),
  ] },
  { title: () => t('Tampilan'), actions: [
    act('toggle_sidebar', 'global', () => t('Tampilkan/sembunyikan sidebar SFTP')),
    act('toggle_ai', 'global', () => t('Tampilkan/sembunyikan AI Sidebar')),
    act('fullscreen', 'global', () => t('Layar penuh')),
    act('zoom_reset', 'global', () => t('Ukuran huruf bawaan')),
  ] },
  { title: () => t('Terminal'), actions: [
    act('copy', 'global', () => t('Salin')),
    act('paste', 'global', () => t('Tempel')),
    act('paste_alt', 'terminal', () => t('Tempel (tombol kedua)')),
  ] },
  { title: () => t('Editor kode'), actions: [
    act('editor_new', 'editor', () => t('Dokumen baru')),
    act('editor_open', 'editor', () => t('Buka file…')),
    act('editor_save', 'editor', () => t('Simpan file')),
    act('editor_save_as', 'editor', () => t('Simpan sebagai…')),
    act('editor_save_all', 'editor', () => t('Simpan semua')),
    act('find_in_files', 'editor', () => t('Cari dalam file…')),
    act('editor_bookmark', 'editor', () => t('Alihkan penanda')),
    act('editor_bookmark_next', 'editor', () => t('Penanda berikutnya')),
    act('editor_bookmark_prev', 'editor', () => t('Penanda sebelumnya')),
    act('editor_wrap', 'editor', () => t('Bungkus baris panjang')),
    act('editor_language', 'editor', () => t('Ganti bahasa sintaks'), true),
    act('editor_suggest', 'editor', () => t('AI Companion: Minta Saran')),
    act('latex_build', 'editor', () => t('Kompilasi LaTeX')),
    act('latex_sync', 'editor', () => t('Sinkronkan PDF')),
  ] },
  { title: () => t('Daftar server'), actions: [
    act('server_new', 'picker', () => t('Server baru')),
    act('server_edit', 'picker', () => t('Edit server')),
    act('server_delete', 'picker', () => t('Hapus server')),
  ] },
  { title: () => t('Daftar file (sidebar SFTP)'), actions: [
    act('file_up', 'files', () => t('Naik satu folder')),
    act('file_rename', 'files', () => t('Ganti nama')),
    act('file_delete', 'files', () => t('Hapus file')),
    act('file_refresh', 'files', () => t('Muat ulang daftar')),
    act('file_select_all', 'files', () => t('Pilih semua')),
  ] },
];
const ACTIONS = GROUPS.flatMap(g => g.actions);

/** The shortcut of an action, '' when it has none. */
const latexDefaults: Record<string, string> = { latex_build: 'Ctrl+Alt+B', latex_sync: 'Ctrl+Alt+J' };
export const keyOf = (id: string): string => store.settings.keys?.[id] ?? latexDefaults[id] ?? '';
/** For tooltips and hints. */
export const keyLabel = (id: string): string => keyOf(id) || '—';

const ALIASES: Record<string, string> = {
  left: 'arrowleft', right: 'arrowright', up: 'arrowup', down: 'arrowdown',
  plus: '+', minus: '-', space: ' ', esc: 'escape', del: 'delete',
};
/** Physical keys, used because e.key changes with Shift (e.g. "!" for 1). */
const CODES: Record<string, string> = {
  '\\': 'backslash', '/': 'slash', '.': 'period', ',': 'comma', ';': 'semicolon', "'": 'quote',
  '[': 'bracketleft', ']': 'bracketright', '-': 'minus', '=': 'equal', '`': 'backquote',
};

const MONACO_PUNCT: Record<string, string> = {
  '\\': 'Backslash', '/': 'Slash', '.': 'Period', ',': 'Comma', ';': 'Semicolon', "'": 'Quote',
  '[': 'BracketLeft', ']': 'BracketRight', '-': 'Minus', '=': 'Equal', '`': 'Backquote',
};

/** Matches one stroke such as "Ctrl+Shift+T", "Alt+Left" or "F11". */
export function matchKey(e: KeyboardEvent, spec: string | undefined): boolean {
  if (!spec) return false;
  const parts = spec.split('+').map(s => s.trim().toLowerCase());
  const key = parts.pop()!;
  const want = { ctrl: parts.includes('ctrl'), shift: parts.includes('shift'), alt: parts.includes('alt') };
  if (e.ctrlKey !== want.ctrl || e.shiftKey !== want.shift || e.altKey !== want.alt) return false;
  const k = ALIASES[key] ?? key;
  if (e.key.toLowerCase() === k) return true;
  const code = e.code.toLowerCase();
  if (/^[a-z]$/.test(k)) return code === 'key' + k;
  if (/^[0-9]$/.test(k)) return code === 'digit' + k;
  return code === CODES[k];
}

/** A spec as Monaco keybindings (empty when it has none or Monaco lacks the key). */
export function monacoKeys(monaco: typeof Monaco, spec: string): number[] {
  const codes = monaco.KeyCode as unknown as Record<string, number>;
  const strokes = spec.split(' ').filter(Boolean).map(stroke => {
    const parts = stroke.split('+');
    const key = parts.pop()!;
    const name = /^[A-Z]$/i.test(key) ? 'Key' + key.toUpperCase()
      : /^[0-9]$/.test(key) ? 'Digit' + key
        : /^(Left|Right|Up|Down)$/.test(key) ? key + 'Arrow'
          : key === 'Plus' ? 'Equal'
            : MONACO_PUNCT[key] ?? key;
    let n = codes[name] ?? 0;
    if (!n) return 0;
    if (parts.includes('Ctrl')) n |= monaco.KeyMod.CtrlCmd;
    if (parts.includes('Shift')) n |= monaco.KeyMod.Shift;
    if (parts.includes('Alt')) n |= monaco.KeyMod.Alt;
    return n;
  });
  if (!strokes.length || strokes.includes(0)) return [];
  return [strokes.length > 1 ? monaco.KeyMod.chord(strokes[0], strokes[1]) : strokes[0]];
}

/** The spec of a pressed key, or '' while only modifiers are down. */
function specOf(e: KeyboardEvent): string {
  if (['Control', 'Shift', 'Alt', 'Meta', 'AltGraph', 'CapsLock', 'Dead'].includes(e.key)) return '';
  let key = e.key;
  const phys = Object.keys(CODES).find(c => CODES[c] === e.code.toLowerCase());
  if (/^[a-z]$/i.test(key)) key = key.toUpperCase();
  else if (/^Key[A-Z]$/.test(e.code)) key = e.code.slice(3);
  else if (/^Digit[0-9]$/.test(e.code)) key = e.code.slice(5);
  else if (phys) key = phys;
  else if (key === '+') key = 'Plus';
  else if (key === ' ') key = 'Space';
  else if (key.startsWith('Arrow')) key = key.slice(5);
  return (e.ctrlKey ? 'Ctrl+' : '') + (e.altKey ? 'Alt+' : '') + (e.shiftKey ? 'Shift+' : '') + key;
}

/** Keys that would get in the way of typing or of moving around a list. */
function allowed(spec: string, scope: Scope): boolean {
  if (/(Ctrl|Alt)\+/.test(spec) || /(^|\+)F\d{1,2}$/.test(spec)) return true;
  if (spec === 'Shift+Insert' || spec === 'Shift+Delete') return true;
  return (scope === 'picker' || scope === 'files') && /^(Delete|Insert|Backspace|Home|End|PageUp|PageDown)$/.test(spec);
}

const overlaps = (a: Scope, b: Scope) => a === b || a === 'global' || b === 'global';
/** "Ctrl+K M" and "Ctrl+K" clash too: the first stroke would win. */
function clashes(a: string, b: string): boolean {
  const x = a.toLowerCase(), y = b.toLowerCase();
  return x === y || x.startsWith(y + ' ') || y.startsWith(x + ' ');
}

export async function showKeymap() {
  const defaults: Record<string, string> = { ...latexDefaults, ...await GetDefaultKeys() };
  const buttons = new Map<string, HTMLButtonElement>();
  const note = h('div', { class: 'key-note' });
  const recorder: { stop?: () => void } = {};

  const paint = () => {
    for (const a of ACTIONS) {
      const b = buttons.get(a.id)!;
      b.textContent = keyOf(a.id) || t('(kosong)');
      b.classList.toggle('changed', keyOf(a.id) !== (defaults[a.id] ?? ''));
    }
  };

  const apply = (list: [Action, string][]) => {
    const moved: string[] = [];
    for (const [a, spec] of list) {
      if (spec) {
        for (const other of ACTIONS) {
          if (other !== a && overlaps(a.scope, other.scope) && keyOf(other.id) && clashes(spec, keyOf(other.id))) {
            store.settings.keys[other.id] = '';
            moved.push(other.label());
          }
        }
      }
      store.settings.keys[a.id] = spec;
    }
    note.textContent = moved.length ? t('Shortcut ini tadinya dipakai oleh "{0}", yang sekarang kosong.', moved.join('", "')) : '';
    paint();
    saveSettingsSoon();
    hooks.keysChanged();
  };

  const record = (a: Action) => {
    recorder.stop?.();
    const b = buttons.get(a.id)!;
    let first = '';
    b.classList.add('recording');
    b.textContent = t('Tekan tombol…');
    note.textContent = a.chord
      ? t('Tekan kombinasi baru. Untuk dua langkah, lanjutkan dengan tombol kedua; Enter = cukup satu. Esc = batal.')
      : t('Tekan kombinasi baru. Esc = batal.');
    const finish = (spec: string | null) => {
      recorder.stop?.();
      if (spec === null) { note.textContent = ''; paint(); } else apply([[a, spec]]);
    };
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (e.key === 'Escape') { finish(null); return; }
      if (first && e.key === 'Enter') { finish(first); return; }
      const spec = specOf(e);
      if (!spec) return;
      if (first) { finish(first + ' ' + spec); return; }
      if (!allowed(spec, a.scope)) {
        note.textContent = t('{0} tidak bisa dipakai. Gunakan Ctrl, Alt, atau tombol F1–F12.', spec);
        return;
      }
      if (a.chord && /(Ctrl|Alt)\+/.test(spec)) { first = spec; b.textContent = spec + ' …'; return; }
      finish(spec);
    };
    window.addEventListener('keydown', onKey, true);
    recorder.stop = () => {
      window.removeEventListener('keydown', onKey, true);
      b.classList.remove('recording');
      recorder.stop = undefined;
    };
  };

  const list = h('div', { class: 'key-list' });
  for (const g of GROUPS) {
    list.append(h('div', { class: 'key-group' }, g.title()));
    for (const a of g.actions) {
      const b = h('button', { class: 'btn small key-combo', title: t('Klik untuk mengubah'), onclick: () => record(a) });
      buttons.set(a.id, b);
      list.append(h('div', { class: 'key-row' },
        h('span', { class: 'key-label' }, a.label()),
        b,
        h('button', { class: 'btn small ghost', title: t('Hapus shortcut'), onclick: () => { recorder.stop?.(); apply([[a, '']]); } }, '✕'),
        h('button', { class: 'btn small ghost', title: t('Kembalikan ke bawaan'), onclick: () => { recorder.stop?.(); apply([[a, defaults[a.id] ?? '']]); } }, '↺')));
    }
  }
  list.append(h('div', { class: 'key-group' }, t('Tetap (tidak bisa diubah)')));
  for (const [label, key] of [
    [t('Perbesar/perkecil huruf'), 'Ctrl+Wheel'],
    [t('Pilih dan buka item di daftar'), '↑ ↓ Enter'],
    [t('Tutup dialog'), 'Esc'],
    [t('Format dokumen'), 'Shift+Alt+F'],
    [t('Palet perintah editor'), 'F1'],
    [t('Terima saran / autocomplete'), 'Tab'],
  ]) {
    list.append(h('div', { class: 'key-row' }, h('span', { class: 'key-label' }, label), h('span', { class: 'key-fixed' }, key)));
  }
  paint();

  const body = h('div', { class: 'form' },
    h('div', { class: 'modal-text' }, t('Klik sebuah shortcut lalu tekan tombol yang baru. Perubahan langsung dipakai dan disimpan.')),
    list, note);
  await openModal(t('Keymap'), body, [
    { label: t('Semua ke bawaan'), value: 'reset' },
    { label: t('Tutup'), value: 'close', primary: true },
  ], v => {
    recorder.stop?.();
    if (v !== 'reset') return true;
    apply(ACTIONS.map(a => [a, ''] as [Action, string]));
    apply(ACTIONS.map(a => [a, defaults[a.id] ?? ''] as [Action, string]));
    note.textContent = '';
    return false;
  }, 'wide');
  recorder.stop?.();
}
