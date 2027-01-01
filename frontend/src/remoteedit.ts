import { FinishLocalEdit, ListLocalEdits, ReopenLocalEdit, ResolveLocalEdit } from '../wailsjs/go/main/App';
import type { main } from '../wailsjs/go/models';
import { EventsOn } from '../wailsjs/runtime/runtime';
import { t } from './i18n';
import { errMsg, fmtDate, fmtSize, h, isModalOpen, openModal, toast, type ModalButton } from './ui';

type Edit = main.LocalEdit;
type Action = 'upload' | 'overwrite' | 'copy' | 'discard';

export class RemoteEdits {
  private cards = new Map<string, HTMLElement>();
  private edits = new Map<string, Edit>();
  private revisions = new Map<string, number>();
  private pending = new Set<string>();
  private requests = new Set<string>();
  private lastUpload = new Map<string, Action>();
  private active = false;

  constructor(private box: HTMLElement, private uploaded: (path: string) => void) {
    EventsOn('localEdit', (edit: Edit) => this.update(edit));
    this.refresh();
    setInterval(() => this.refresh(), 10_000);
  }

  private refresh() {
    void ListLocalEdits().then(edits => {
      edits.forEach(edit => this.update(edit));
      void this.nextDialog();
    }).catch(this.showError);
  }

  private update(edit: Edit) {
    if ((this.revisions.get(edit.id) ?? 0) >= edit.revision) return;
    this.revisions.set(edit.id, edit.revision);
    if (edit.state === 'closed') {
      this.cards.get(edit.id)?.remove();
      this.cards.delete(edit.id);
      this.edits.delete(edit.id);
      this.pending.delete(edit.id);
      this.lastUpload.delete(edit.id);
      if (edit.uploaded) {
        toast(t('{0} tersimpan ke server', edit.uploaded), 'success');
        this.uploaded(edit.uploaded);
      }
      return;
    }
    this.edits.set(edit.id, edit);
    this.render(edit);
    if (edit.state === 'asking' || (edit.state === 'error' && edit.error.startsWith('conflict:'))) {
      this.pending.add(edit.id);
      void this.nextDialog();
    } else {
      this.pending.delete(edit.id);
    }
  }

  private render(edit: Edit) {
    let card = this.cards.get(edit.id);
    if (!card) {
      card = h('div', { class: 'xfer local' });
      this.cards.set(edit.id, card);
      this.box.prepend(card);
    }
    const waiting = ['asking', 'leftover', 'error'].includes(edit.state);
    const status = this.status(edit);
    const title = edit.server + ' · ' + edit.remote;
    card.classList.toggle('error', edit.state === 'error');
    card.replaceChildren(
      h('div', { class: 'xfer-head' }, h('span', { class: 'xfer-name', title }, edit.name),
        edit.state === 'editing' ? this.button(t('Selesai'), () => this.run(edit.id, () => FinishLocalEdit(edit.id))) : null),
      h('div', { class: 'xfer-status', title: status }, status),
    );
    if (waiting) card.append(h('div', {},
      this.button(edit.state === 'error' ? t('Coba lagi') : 'Upload', () => void this.upload(edit)),
      edit.state !== 'asking' ? this.button(t('Buka lagi'), () => this.run(edit.id, () => ReopenLocalEdit(edit.id))) : null,
      this.button(t('Buang'), () => void this.resolve(edit.id, 'discard'))));
  }

  private status(edit: Edit) {
    switch (edit.state) {
      case 'downloading': return t('Sedang diunduh…');
      case 'editing': return t('Sedang dibuka di {0}. Setelah ditutup, perubahan akan ditanyakan.', edit.app);
      case 'uploading': return t('Mengupload perubahan…');
      case 'error': return this.errorText(edit.error);
      default: return edit.error ? this.errorText(edit.error) : t('Hasil edit belum di-upload');
    }
  }

  private button(label: string, onclick: () => void) {
    return h('button', { class: 'btn small', onclick }, label);
  }

  private async upload(edit: Edit) {
    const last = this.lastUpload.get(edit.id);
    if (edit.state === 'leftover' || (edit.state === 'error' && last && !edit.conflict && !edit.error.startsWith('conflict:'))) {
      await this.resolve(edit.id, last === 'copy' ? 'copy' : 'upload');
      return;
    }
    this.pending.add(edit.id);
    await this.nextDialog();
  }

  private async nextDialog() {
    if (this.active || isModalOpen()) return;
    for (const id of this.pending) {
      this.pending.delete(id);
      const edit = this.edits.get(id);
      if (!edit) continue;
      this.active = true;
      try {
        const action = await this.prompt(edit);
        if (action === 'upload' || action === 'overwrite' || action === 'copy' || action === 'discard') {
          await this.resolve(id, action);
        }
      } finally {
        this.active = false;
      }
      if (isModalOpen()) return;
    }
  }

  private prompt(edit: Edit) {
    const conflict = edit.conflict || edit.error.startsWith('conflict:');
    const message = conflict ? t('File di server sudah berubah sejak diunduh.')
      : edit.current ? t('{0} diubah di komputer ini dan lebih baru dari file di server. Upload ke server?', edit.name)
      : t('Hasil edit belum di-upload');
    const current = edit.current
      ? t('File di server: {0}, {1}', fmtDate(edit.current.time), fmtSize(edit.current.size))
      : conflict ? t('File di server sudah tidak ada.') : t('Versi server belum tersedia.');
    const body = h('div', { class: 'modal-text' },
      h('p', {}, message),
      h('div', {}, t('Server: {0}', edit.server)),
      h('div', {}, t('Path: {0}', edit.remote)),
      h('div', {}, t('Komputer ini: {0}, {1}', fmtDate(edit.local.time), fmtSize(edit.local.size))),
      h('div', {}, current));
    const buttons: ModalButton[] = [{ label: t('Tidak, buang perubahan'), value: 'discard' }];
    if (conflict) {
      buttons.push({ label: t('Timpa versi server'), value: 'overwrite', danger: true },
        { label: t('Simpan sebagai salinan di server'), value: 'copy', primary: true });
    } else {
      buttons.push({ label: t('Ya, upload'), value: 'upload', primary: true });
    }
    return openModal(t('Hasil edit belum di-upload'), body, buttons);
  }

  private async resolve(id: string, action: Action) {
    if (action !== 'discard') this.lastUpload.set(id, action);
    await this.run(id, () => ResolveLocalEdit(id, action));
  }

  private async run(id: string, operation: () => Promise<void>) {
    if (this.requests.has(id)) return;
    this.requests.add(id);
    try {
      await operation();
    } catch (error) {
      if (!errMsg(error).startsWith('conflict:')) this.showError(error);
    } finally {
      this.requests.delete(id);
    }
  }

  private errorText(message: string) {
    return message.startsWith('conflict:') ? message.slice('conflict:'.length).trim() : message;
  }

  private showError = (error: unknown) => toast(this.errorText(errMsg(error)), 'error');
}
