// "Remote Desktop to this computer": switch, access password, addresses and
// who is connected.
import { DesktopHostInfo, KickDesktopClient, SetDesktopHost } from '../wailsjs/go/main/App';
import { ClipboardSetText, EventsOn } from '../wailsjs/runtime/runtime';
import type { main } from '../wailsjs/go/models';
import { t } from './i18n';
import { errMsg, h, openModal, toast } from './ui';

/** Keeps the top-bar button up to date and tells when someone connects. */
export function watchHost(btn: HTMLElement) {
  let seen = new Set<string>();
  const update = async () => {
    const s = await DesktopHostInfo();
    btn.classList.toggle('on', s.running);
    btn.classList.toggle('busy', s.clients.length > 0);
    btn.title = s.clients.length ? t('Remote Desktop: {0} sedang terhubung ke komputer ini', s.clients.map(c => c.addr).join(', '))
      : s.running ? t('Remote Desktop: komputer ini bisa di-remote') : t('Remote Desktop: izinkan komputer ini di-remote');
    for (const c of s.clients) if (!seen.has(c.id)) toast(t('{0} terhubung ke komputer ini lewat Remote Desktop', c.addr));
    seen = new Set(s.clients.map(c => c.id));
    if (s.enabled && s.error) toast(s.error, 'error');
  };
  EventsOn('deskhost', update);
  window.addEventListener('rt:host', update);
  void update();
}

export async function showHost() {
  let info: main.DesktopHost = await DesktopHostInfo();
  const on = h('input', { type: 'checkbox', checked: info.enabled });
  const pass = h('input', { type: 'password', autocomplete: 'new-password' });
  // Setting a password means wanting access; the box can still be cleared.
  pass.addEventListener('input', () => { if (pass.value) on.checked = true; }, { once: true });
  const login = h('input', { type: 'checkbox', checked: info.loginScreen });
  login.addEventListener('change', () => { if (login.checked) on.checked = true; });
  on.addEventListener('change', () => { if (!on.checked) login.checked = false; });
  const port = h('input', { type: 'number', value: String(info.port), min: '1', max: '65535' });
  const status = h('div', { class: 'desk-status' });
  const err = h('div', { class: 'form-error' });

  const paint = () => {
    pass.placeholder = info.hasPassword ? t('(tersimpan — kosongkan agar tidak berubah)') : t('minimal 8 karakter');
    status.replaceChildren();
    if (info.publicNetwork) status.append(h('div', { class: 'form-error' }, t('Jaringan ini berstatus Public di Windows, sehingga firewall memblokir koneksi ke service. Ubah ke Private di Settings → Network & Internet → Properties.')));
    if (info.serviceOld && info.serviceOld !== '?') status.append(h('div', { class: 'form-error' }, t('Service layar login (versi {0}) berbeda dari aplikasi ini. Klik Terapkan untuk memperbaruinya.', info.serviceOld)));
    if (!info.running) { if (info.error) status.append(h('div', { class: 'form-error' }, info.error)); return; }
    const addr = info.addrs.map(a => a + (info.port === 47620 ? '' : ':' + info.port));
    status.append(
      h('div', {}, t('Nama: '), h('b', {}, info.name)),
      h('div', {}, t('Alamat: '), ...addr.map(a => h('button', {
        class: 'link', title: t('Klik untuk menyalin'),
        onclick: () => ClipboardSetText(a).then(() => toast(t('Copy berhasil'), 'success')),
      }, a + ' '))),
      h('div', {}, 'Fingerprint: '), h('div', { class: 'fingerprint' }, info.fingerprint),
      ...info.clients.map(c => h('div', { class: 'desk-client' },
        h('span', {}, t('{0} terhubung sejak {1}', c.addr, new Date(c.since * 1000).toLocaleTimeString())),
        h('button', { class: 'btn small danger', onclick: () => KickDesktopClient(c.id) }, t('Putuskan')))));
  };
  paint();
  const unsub = EventsOn('deskhost', async () => { info = await DesktopHostInfo(); paint(); });

  const note = info.os === 'darwin'
    ? t('macOS akan meminta izin Screen Recording dan Accessibility untuk Remote Terminal.')
    : info.os === 'linux' ? t('Di Linux, layar yang bisa di-remote adalah sesi Xorg/X11 (bukan Wayland).')
      : t('Jika Windows Firewall bertanya, izinkan untuk jaringan Private. Jendela yang dibuka sebagai administrator hanya bisa dikendalikan jika Remote Terminal juga dijalankan sebagai administrator, atau jika remote di layar login diaktifkan.');
  const body = h('div', { class: 'form' },
    h('div', { class: 'modal-text' }, t('Komputer lain di jaringan lokal yang memakai Remote Terminal bisa melihat dan mengendalikan layar ini serta mengakses filenya, dengan password di bawah. Koneksi dari internet ditolak.')),
    h('label', { class: 'check' }, on, h('span', {}, t('Izinkan komputer ini di-remote'))),
    info.loginSupported ? h('label', { class: 'check' }, login, h('span', {}, t('Izinkan juga di layar login'))) : '',
    info.loginSupported ? h('div', { class: 'modal-text' }, h('small', {}, t('Layar login, layar kunci, dan permintaan izin administrator ikut bisa dilihat dan dikendalikan, juga setelah komputer di-restart dan saat aplikasi ini ditutup. Memasang service Windows dengan hak akses penuh (SYSTEM), jadi pakai password akses yang kuat. Windows akan meminta izin administrator.'))) : '',
    h('div', { class: 'form-row' },
      h('label', {}, t('Password akses'), pass),
      h('label', {}, 'Port', port)),
    h('div', { class: 'modal-text' }, h('small', {}, note)),
    status, err);
  await openModal(t('Remote Desktop ke komputer ini'), body, [
    { label: t('Tutup'), value: 'close' },
    { label: t('Terapkan'), value: 'ok', primary: true },
  ], async v => {
    if (v !== 'ok') return true;
    err.textContent = '';
    try {
      await SetDesktopHost(on.checked, pass.value, Number(port.value) || 0, login.checked);
      pass.value = '';
      toast(on.checked ? t('Komputer ini sekarang bisa di-remote') : t('Remote Desktop ke komputer ini dimatikan'), 'success');
    } catch (e) { err.textContent = errMsg(e); }
    info = await DesktopHostInfo();
    if (err.textContent) { on.checked = info.enabled; login.checked = info.loginScreen; }
    paint();
    window.dispatchEvent(new Event('rt:host'));
    return !on.checked && !err.textContent;
  });
  unsub();
}
