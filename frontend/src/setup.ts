// First-run environment check: lists optional programs, installs missing ones
// with winget after one click, and offers the one-time login for AI CLIs.
import { Autostart, CheckDeps, GetVersion, InstallDep, LoginAI, MarkSetupDone, ResetSettings, RestartApp, SetAutostart } from '../wailsjs/go/main/App';
import { EventsOn } from '../wailsjs/runtime/runtime';
import { cancelSettingsSave, hooks, refreshState, store } from './state';
import { confirmDialog, errMsg, h, openModal, toast } from './ui';
import { t } from './i18n';
import { showKeymap } from './keys';

interface Dep { id: string; name: string; purpose: string; status: string; detail: string; installable: boolean; needsLogin: boolean; manual: string }

let logSink: ((id: string, line: string) => void) | null = null;
EventsOn('dep:log', (ev: { id: string; line: string }) => logSink?.(ev.id, ev.line));

/** Called after something was installed so panels can refresh. */
export const setupHooks = { changed: () => {} };

/** Puts every setting back to its default (servers are kept), then restarts. */
async function resetSettings() {
  // RestartApp starts the replacement process before this one releases the backup.
  const unsaved = hooks.allPanes().filter(p => p.editor?.dirty).length;
  if (unsaved) { toast(t('Simpan dulu {0} file yang belum disimpan.', unsaved), 'error'); return; }
  const ok = await confirmDialog(t('Reset setting'),
    t('Semua setting aplikasi (tampilan, shortcut, bahasa, panel, AI) kembali ke bawaan. Daftar server, password, host key, dan provider AI tidak diubah. Aplikasi akan dibuka ulang dan koneksi terminal yang terbuka akan ditutup.'),
    t('Reset & buka ulang'), true);
  if (!ok) return;
  cancelSettingsSave(); // a pending save would bring the old settings back
  try {
    await ResetSettings();
    await refreshState(); // so that later saves write the new settings
    const unsaved = hooks.allPanes().filter(p => p.editor?.dirty).length;
    if (unsaved) { toast(t('Simpan dulu {0} file yang belum disimpan.', unsaved), 'error'); return; }
    await RestartApp();
  } catch (e) {
    toast(errMsg(e), 'error');
  }
}

/** Shows the environment dialog. `focus` pre-selects one dependency. */
export async function showSetup(firstRun = false, focus = '') {
  const deps = (await CheckDeps()) as Dep[];
  const checks = new Map<string, HTMLInputElement>();
  const rows = h('div', { class: 'dep-list' });
  const log = h('pre', { class: 'dep-log hidden' });
  let installing = false;

  const render = (list: Dep[]) => {
    rows.replaceChildren(...list.map(d => {
      const icon = d.status === 'missing' ? '✗' : '✓';
      const cls = d.status === 'missing' ? 'missing' : 'ok';
      let action: HTMLElement | null = null;
      if (d.status === 'missing' && d.installable) {
        const cb = h('input', { type: 'checkbox', checked: firstRun || d.id === focus || !focus });
        checks.set(d.id, cb);
        action = h('label', { class: 'dep-check' }, cb, t('Pasang'));
      } else if (d.status === 'missing') {
        action = h('span', { class: 'dep-manual' }, d.manual);
      } else if (d.needsLogin) {
        action = h('button', { class: 'btn small', title: t('Buka jendela login (sekali saja)'), onclick: () => LoginAI(d.id).catch(e => toast(errMsg(e), 'error')) }, 'Login');
      }
      return h('div', { class: 'dep-row ' + cls + (d.id === focus ? ' focus' : '') },
        h('span', { class: 'dep-icon' }, icon),
        h('div', { class: 'dep-text' },
          h('b', {}, d.name),
          h('small', {}, d.purpose + (d.status === 'ok' && d.detail ? ` — ${d.detail}` : d.status === 'missing' ? t(' — fitur ini nonaktif sampai dipasang') : ''))),
        action);
    }));
  };
  render(deps);

  const autostart = firstRun ? '' : await Autostart().catch(() => '');
  const auto = h('input', { type: 'checkbox', checked: autostart === 'on', onchange: async () => {
    try {
      await SetAutostart(auto.checked);
      toast(auto.checked ? t('Autostart diaktifkan') : t('Autostart dimatikan'), 'success');
    } catch (e) {
      auto.checked = !auto.checked;
      toast(errMsg(e), 'error');
    }
  } });

  const missing = deps.filter(d => d.status === 'missing' && d.installable);
  const body = h('div', { class: 'form' },
    h('div', { class: 'modal-text' }, firstRun
      ? t('Selamat datang! Aplikasi memeriksa program pendukung. Fitur bawaan langsung bisa dipakai; fitur yang programnya belum ada akan nonaktif sampai dipasang.')
      : t('Status program pendukung. Yang dicentang akan dipasang otomatis memakai winget.')),
    rows, log,
    !autostart ? null : h('div', { class: 'reset-row' },
      h('div', { class: 'reset-text' }, h('b', {}, 'Autostart'),
        h('small', {}, t('Buka aplikasi otomatis (minimize) setelah login ke komputer ini. Tidak menyambung ke server mana pun. Berguna jika komputer ini di-remote: setelah restart bisa di-remote lagi.')
          + (store.os === 'linux' ? ' ' + t('Layar login Linux belum bisa di-remote; aktifkan login otomatis di Linux jika tidak ada yang login di tempat.') : ''))),
      h('label', { class: 'dep-check' }, auto, t('Aktif'))),
    firstRun ? null : h('div', { class: 'reset-row' },
      h('div', { class: 'reset-text' }, h('b', {}, 'Keymap'),
        h('small', {}, t('Lihat dan ubah shortcut keyboard.'))),
      h('button', { class: 'btn', onclick: () => showKeymap() }, 'Keymap')),
    firstRun ? null : h('div', { class: 'reset-row' },
      h('div', { class: 'reset-text' }, h('b', {}, t('Reset setting')),
        h('small', {}, t('Kembalikan setting aplikasi ke bawaan. Konfigurasi server tidak diubah.'))),
      h('button', { class: 'btn danger', onclick: () => { if (!installing) resetSettings(); } }, t('Reset…'))));

  const buttons = [
    { label: firstRun ? t('Lewati') : t('Tutup'), value: 'close' },
    ...(missing.length ? [{ label: t('Pasang yang dicentang'), value: 'install', primary: true }] : [{ label: 'OK', value: 'close', primary: true }]),
  ];
  const version = await GetVersion().catch(() => '');
  await openModal(t('Program pendukung — Remote Terminal {0}', version), body, buttons, async v => {
    if (v !== 'install') return !installing;
    if (installing) return false;
    const todo = [...checks].filter(([, cb]) => cb.checked).map(([id]) => id);
    if (!todo.length) return true;
    installing = true;
    log.classList.remove('hidden');
    log.textContent = '';
    logSink = (id, line) => { log.textContent += `[${id}] ${line}\n`; log.scrollTop = log.scrollHeight; };
    for (const id of todo) {
      log.textContent += `── ${t('Memasang {0} …', deps.find(d => d.id === id)?.name ?? id)}\n`;
      try {
        await InstallDep(id);
        log.textContent += `✓ ${t('{0} terpasang', id)}\n`;
        toast(t('{0} terpasang', deps.find(d => d.id === id)?.name ?? id), 'success');
      } catch (e) {
        log.textContent += `✗ ${id}: ${errMsg(e)}\n`;
        toast(t('Gagal memasang {0}: {1}', id, errMsg(e)), 'error');
      }
    }
    logSink = null;
    installing = false;
    checks.clear();
    const fresh = (await CheckDeps()) as Dep[];
    render(fresh);
    setupHooks.changed();
    const loginNeeded = fresh.filter(d => todo.includes(d.id) && d.status === 'ok' && d.needsLogin);
    if (loginNeeded.length) log.textContent += '\n' + t('Klik "Login" pada {0} untuk login sekali.', loginNeeded.map(d => d.name).join(t(' dan '))) + '\n';
    return false; // keep the dialog open to show results
  });
  if (firstRun && !store.settings.setupDone) {
    store.settings.setupDone = true;
    MarkSetupDone();
  }
  setupHooks.changed();
}
