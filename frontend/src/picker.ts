// Server picker shown in every new tab / split, plus profile editor and password prompt.
import { DeleteProfile, FindDesktops, ListMACs, MoveProfile, PickKeyFile, SaveProfile } from '../wailsjs/go/main/App';
import { main } from '../wailsjs/go/models';
import { icons } from './icons';
import { hooks, refreshState, store, type ProfileView } from './state';
import { confirmDialog, errMsg, h, openModal, toast } from './ui';
import { t } from './i18n';
import { keyLabel, keyOf, matchKey } from './keys';

/** rdesk.DefaultPort */
const DESK_PORT = 47620;

export class Picker {
  el: HTMLElement;
  private search: HTMLInputElement;
  private list: HTMLElement;
  private hint = h('div', { class: 'picker-hint' });
  private sel = 0;
  private shown: (ProfileView | null)[] = [];
  private recent = h('div', { class: 'picker-recent' });
  private unsub: () => void;

  constructor(private onConnect: (p: ProfileView) => void) {
    this.search = h('input', { class: 'picker-search', type: 'text', placeholder: t('Cari server…'), spellcheck: 'false' });
    this.list = h('div', { class: 'picker-list', tabindex: '-1' });
    const newBtn = h('button', { class: 'btn primary', html: icons.plus + `<span>${t('Server baru')}</span>`, onclick: () => this.edit(null) });
    this.keysChanged();
    this.el = h('div', { class: 'picker' },
      h('div', { class: 'picker-card' },
        h('div', { class: 'picker-head' }, h('div', { class: 'picker-title' }, t('Pilih server')), newBtn),
        this.search,
        this.list,
        this.hint,
        h('section', { class: 'picker-documents', 'aria-label': t('Dokumen') },
          h('button', { class: 'btn small', onclick: () => hooks.newDocument() }, t('Dokumen baru')),
          h('button', { class: 'btn small', onclick: () => hooks.openDocuments() }, t('Buka file…')),
          h('button', { class: 'btn small', onclick: () => hooks.openFolder() }, t('Buka folder…')),
          this.recent)));
    this.search.addEventListener('input', () => { this.sel = 0; this.render(); });
    this.el.addEventListener('keydown', e => this.onKey(e));
    const f = () => this.render();
    store.listeners.add(f);
    this.unsub = () => store.listeners.delete(f);
    this.render();
  }

  focus() { this.search.focus(); }
  dispose() { this.unsub(); this.el.remove(); }

  keysChanged() {
    this.hint.textContent = t('↑↓ pilih · Enter konek · {0} server baru · {1} edit · {2} hapus', keyLabel('server_new'), keyLabel('server_edit'), keyLabel('server_delete'));
  }

  private onKey(e: KeyboardEvent) {
    const selected = this.shown[this.sel];
    if (e.target === this.search && e.key === 'ArrowDown') { this.sel = Math.max(0, Math.min(this.sel + 1, this.shown.length - 1)); this.render(); e.preventDefault(); }
    else if (e.target === this.search && e.key === 'ArrowUp') { this.sel = Math.max(this.sel - 1, 0); this.render(); e.preventDefault(); }
    else if (e.target === this.search && e.key === 'Enter' && selected !== undefined) {
      e.preventDefault();
      if (selected) this.onConnect(selected);
      else void hooks.openExplorer();
    }
    else if (matchKey(e, keyOf('server_new'))) { e.preventDefault(); this.edit(null); }
    else if (matchKey(e, keyOf('server_edit')) && selected) { e.preventDefault(); this.edit(selected); }
    else if (matchKey(e, keyOf('server_delete')) && selected && (this.search.value === '' || e.ctrlKey || e.altKey)) { e.preventDefault(); this.remove(selected); }
  }

  render() {
    const q = this.search.value.trim().toLowerCase();
    this.shown = store.profiles.filter(p => !q ||
      `${p.name} ${p.user}@${p.host}`.toLowerCase().includes(q));
    if (!q || (t('Komputer ini') + ' ' + t('File dan folder di komputer ini')).toLowerCase().includes(q)) this.shown.unshift(null);
    const recent = (store.settings.recentFiles ?? []).slice(0, 5);
    this.recent.replaceChildren(...(recent.length ? [
      h('span', {}, t('File terbaru')),
      ...recent.map(path => h('button', { class: 'btn small ghost', title: path, onclick: () => hooks.openEditor(hooks.localPane(), path) }, path.split('/').pop() || path)),
    ] : []));
    if (this.sel >= this.shown.length) this.sel = Math.max(0, this.shown.length - 1);
    this.list.innerHTML = '';
    if (this.shown.length === 0) {
      this.list.append(h('div', { class: 'picker-empty' }, t('Tidak ada yang cocok.')));
      return;
    }
    this.shown.forEach((p, i) => {
      if (!p) {
        this.list.append(h('button', { class: 'picker-row picker-local' + (i === this.sel ? ' sel' : ''), onclick: () => hooks.openExplorer() },
          h('span', { class: 'picker-icon', html: icons.folder }),
          h('span', { class: 'picker-text' }, h('span', { class: 'picker-name' }, t('Komputer ini')),
            h('span', { class: 'picker-sub' }, t('File dan folder di komputer ini')))));
        return;
      }
      const act = (icon: string, title: string, fn: () => void) =>
        h('button', { class: 'icon-btn', title, html: icon, onclick: (e: MouseEvent) => { e.stopPropagation(); fn(); } });
      const row = h('div', { class: 'picker-row' + (i === this.sel ? ' sel' : '') },
        h('span', { class: 'picker-icon', html: p.type === 'desktop' ? icons.monitor : icons.terminal }),
        h('div', { class: 'picker-text' },
          h('div', { class: 'picker-name' }, p.name),
          h('div', { class: 'picker-sub' }, p.type === 'desktop' ? `Remote Desktop · ${p.host}${p.port !== DESK_PORT ? ':' + p.port : ''}` + (p.hasPassword ? '' : t('  · password ditanya'))
            : `${p.user}@${p.host}${p.port !== 22 ? ':' + p.port : ''}` +
            (p.tmuxSession ? `  · tmux: ${p.tmuxSession}` : '') + (p.authType === 'key' ? `  · key: ${p.keyPath.split(/[\\/]/).pop()}` : p.hasPassword ? '' : t('  · password ditanya')))),
        h('div', { class: 'picker-actions' },
          act(icons.arrowUp, t('Pindah ke atas'), () => MoveProfile(p.id, -1).then(refreshState)),
          act(icons.arrowDown, t('Pindah ke bawah'), () => MoveProfile(p.id, 1).then(refreshState)),
          act(icons.edit, 'Edit', () => this.edit(p)),
          act(icons.copy, t('Duplikat'), () => this.edit({ ...p, id: '', name: p.name + t(' (salinan)'), hasPassword: false })),
          act(icons.del, t('Hapus'), () => this.remove(p))));
      row.addEventListener('click', () => { this.sel = i; this.render(); this.search.focus(); });
      row.addEventListener('dblclick', () => this.onConnect(p));
      this.list.append(row);
    });
    this.list.querySelector('.sel')?.scrollIntoView({ block: 'nearest' });
  }

  private async remove(p: ProfileView) {
    if (await confirmDialog(t('Hapus server'), t('Hapus profil "{0}"?', p.name), t('Hapus'), true)) {
      await DeleteProfile(p.id);
      await refreshState();
    }
  }

  private async edit(p: ProfileView | null) {
    const saved = await editProfile(p);
    if (saved) {
      await refreshState();
      this.sel = Math.max(0, this.shown.findIndex(x => x?.id === saved.id));
      this.render();
    }
    this.search.focus();
  }
}

export async function editProfile(p: ProfileView | null): Promise<ProfileView | null> {
  const isEdit = !!p?.id;
  const f = (label: string | Node, input: HTMLElement, hint?: string) =>
    h('label', {}, label, input, hint ? h('small', {}, hint) : null);
  const name = h('input', { type: 'text', value: p?.name ?? '', placeholder: t('contoh: Server Produksi') });
  const host = h('input', { type: 'text', value: p?.host ?? '', placeholder: t('IP atau hostname'), spellcheck: 'false' });
  const port = h('input', { type: 'number', value: String(p?.port ?? 22), min: '1', max: '65535' });
  const user = h('input', { type: 'text', value: p?.user ?? '', spellcheck: 'false' });

  // Kind of connection: SSH terminal or remote desktop.
  let desk = p?.type === 'desktop';
  const kindBtn = (v: boolean, label: string) =>
    h('button', { type: 'button', class: 'seg-btn', onclick: () => {
      if (desk === v) return;
      if (Number(port.value) === (desk ? DESK_PORT : 22)) port.value = String(v ? DESK_PORT : 22);
      desk = v;
      syncAuth();
      if (desk) void search();
    } }, label);
  const btnSsh = kindBtn(false, t('Terminal (SSH)')), btnDesk = kindBtn(true, 'Remote Desktop');
  const found = h('div', { class: 'desk-found' });
  let searching = false;
  const search = async () => {
    if (searching) return;
    searching = true;
    found.replaceChildren(h('span', { class: 'muted' }, t('Mencari komputer di jaringan…')));
    const list = await FindDesktops().catch(() => []);
    searching = false;
    found.replaceChildren(
      ...(list ?? []).map(d => h('button', { type: 'button', class: 'btn small', onclick: () => {
        host.value = d.host; port.value = String(d.port);
        if (!name.value.trim()) name.value = d.name;
        pass.focus();
      } }, `${d.name} · ${d.host} (${{ windows: 'Windows', darwin: 'macOS', linux: 'Linux' }[d.os] ?? d.os})`)),
      list?.length ? '' : h('span', { class: 'muted' }, t('Tidak ada yang ditemukan. Aktifkan Remote Desktop di komputer tujuan (ikon monitor di atas), atau isi alamat IP-nya. ')),
      h('button', { type: 'button', class: 'link', onclick: () => search() }, t('Cari lagi')));
  };
  const deskRow = h('div', { class: 'desk-found-row' }, t('Komputer di jaringan ini'), found);

  // Login method: password or SSH key.
  const origAuth = p?.authType === 'key' ? 'key' : 'password';
  let auth: 'password' | 'key' = origAuth;
  const authBtn = (v: 'password' | 'key', label: string) =>
    h('button', { type: 'button', class: 'seg-btn', onclick: () => { auth = v; syncAuth(); } }, label);
  const btnPw = authBtn('password', 'Password'), btnKey = authBtn('key', 'SSH key');
  const keyPath = h('input', { type: 'text', value: p?.keyPath ?? '', placeholder: 'C:\Users\…\.ssh\id_ed25519', spellcheck: 'false' });
  const browse = h('button', { type: 'button', class: 'btn', onclick: async () => {
    const f = await PickKeyFile().catch(() => '');
    if (f) keyPath.value = f;
  } }, t('Pilih…'));
  const keyRow = h('label', {}, t('File private key'), h('div', { class: 'input-row' }, keyPath, browse),
    h('small', {}, t('Format OpenSSH/PEM (id_rsa, id_ed25519, …). File .ppk perlu di-export ke OpenSSH dulu lewat PuTTYgen.')));
  const passLabel = h('span', {});
  const pass = h('input', { type: 'password' });
  const save = h('input', { type: 'checkbox', checked: store.os === 'windows' && (p ? p.hasPassword : true) });
  const saveLabel = h('span', {});
  const saveRow = h('label', { class: 'check' }, save, saveLabel);
  const syncAuth = () => {
    btnPw.classList.toggle('on', auth === 'password');
    btnKey.classList.toggle('on', auth === 'key');
    btnSsh.classList.toggle('on', !desk);
    btnDesk.classList.toggle('on', desk);
    if (desk) auth = 'password';
    deskRow.classList.toggle('hidden', !desk);
    for (const el of sshOnly) el.classList.toggle('hidden', desk);
    keyRow.classList.toggle('hidden', auth !== 'key');
    saveRow.classList.toggle('hidden', store.os !== 'windows'); // needs Windows DPAPI
    const stored = p?.hasPassword && auth === origAuth;
    if (auth === 'key') {
      passLabel.textContent = t('Passphrase key (kosongkan jika key tidak dipassword)');
      saveLabel.textContent = t('Simpan passphrase (terenkripsi untuk user Windows ini)');
    } else {
      passLabel.textContent = desk ? t('Password akses (diatur di komputer tujuan)') : 'Password';
      saveLabel.textContent = t('Simpan password (terenkripsi untuk user Windows ini)');
    }
    pass.placeholder = stored ? t('(tersimpan — kosongkan agar tidak berubah)') : '';
  };

  const tmux = h('input', { type: 'text', value: p?.tmuxSession ?? '', placeholder: t('kosong = shell biasa'), spellcheck: 'false' });
  // MAC is optional: the first choice leaves it to the negotiation with the server.
  const macs: string[] = await ListMACs().catch(() => []);
  if (p?.mac && !macs.includes(p.mac)) macs.push(p.mac);
  const mac = h('select', {},
    h('option', { value: '' }, t('Tidak ditentukan (otomatis)')),
    ...macs.map(m => h('option', { value: m }, m)));
  mac.value = p?.mac ?? '';
  const err = h('div', { class: 'form-error' });
  const sshOnly = [
    f('User', user),
    h('label', {}, t('Metode login'), h('div', { class: 'seg' }, btnPw, btnKey)),
    f(t('MAC SSH (opsional)'), mac, t('Jika dipilih, koneksi hanya memakai MAC ini (dengan cipher AES-CTR). Server juga harus mendukungnya.')),
    f(t('Sesi tmux otomatis (opsional)'), tmux, t('Jika diisi, saat konek langsung masuk/membuat sesi tmux dengan nama ini.')),
  ];
  syncAuth();
  if (desk && !isEdit) void search();
  const body = h('div', { class: 'form' },
    h('label', {}, t('Jenis koneksi'), h('div', { class: 'seg' }, btnSsh, btnDesk)),
    deskRow,
    f(t('Nama'), name),
    h('div', { class: 'form-row' }, f('Host', host), f('Port', port)),
    sshOnly[0], sshOnly[1],
    keyRow,
    f(passLabel, pass),
    saveRow,
    sshOnly[2], sshOnly[3],
    err);
  let result: ProfileView | null = null;
  const r = await openModal(isEdit ? t('Edit server') : t('Server baru'), body,
    [{ label: t('Batal'), value: 'cancel' }, { label: t('Simpan'), value: 'ok', primary: true }],
    async v => {
      if (v !== 'ok') return true;
      try {
        const keep = isEdit && p!.hasPassword && auth === origAuth && save.checked && pass.value === '';
        result = await SaveProfile(main.ProfileInput.createFrom({
          id: isEdit ? p!.id : '', type: desk ? 'desktop' : '', name: name.value, host: host.value, port: Number(port.value) || 0,
          user: desk ? '' : user.value, password: pass.value, savePassword: save.checked, keepPassword: keep,
          authType: auth, keyPath: keyPath.value, tmuxSession: tmux.value, mac: mac.value,
        })) as unknown as ProfileView;
        return true;
      } catch (e) {
        err.textContent = errMsg(e);
        return false;
      }
    });
  if (r === 'ok' && result) toast(t('Server disimpan'), 'success');
  return r === 'ok' ? result : null;
}

/** Asks for the password, or for the key passphrase on SSH-key profiles. */
export async function askPassword(p: ProfileView, error = ''): Promise<{ password: string; save: boolean } | null> {
  const isKey = p.authType === 'key';
  const pass = h('input', { type: 'password' });
  const save = h('input', { type: 'checkbox' });
  const body = h('div', { class: 'form' },
    error ? h('div', { class: 'form-error' }, error) : null,
    h('label', {}, isKey ? t('Passphrase untuk key {0}', p.keyPath.split(/[\/]/).pop() ?? '') : p.type === 'desktop' ? t('Password akses untuk {0}', p.name) : t('Password untuk {0}', `${p.user}@${p.host}`), pass),
    h('label', { class: 'check' + (store.os === 'windows' ? '' : ' hidden') }, save, isKey ? t('Simpan passphrase (terenkripsi)') : t('Simpan password (terenkripsi)')));
  const r = await openModal('Login', body,
    [{ label: t('Batal'), value: 'cancel' }, { label: t('Konek'), value: 'ok', primary: true }]);
  if (r !== 'ok') return null;
  return { password: pass.value, save: save.checked };
}
