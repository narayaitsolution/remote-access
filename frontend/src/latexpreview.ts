import { ReadFileBase64 } from '../wailsjs/go/main/App';
import type { PDFDocumentLoadingTask, PDFDocumentProxy, RenderTask } from 'pdfjs-dist';
import { h, errMsg, toast } from './ui';
import { t } from './i18n';

export class PdfPreview {
  readonly body = h('div', { class: 'viewer-body', tabindex: '0' });
  readonly controls = h('div', { class: 'latex-pdf-controls' });
  private pages = h('div', { class: 'pdf-pages' });
  private firstSize = { width: 0, height: 0 };
  private pageField = h('input', { type: 'number', min: '1', value: '1', 'aria-label': t('Halaman') });
  private countLabel = h('span', { class: 'ed-meta' });
  private zoomLabel = h('span', { class: 'ed-meta' });
  private doc: PDFDocumentProxy | null = null;
  private task: PDFDocumentLoadingTask | null = null;
  private observer: IntersectionObserver | null = null;
  private renders = new Map<HTMLElement, RenderTask>();
  private stagingRenders = new Set<RenderTask>();
  private renderIds = new WeakMap<HTMLElement, object>();
  private pending = new Set<HTMLElement>();
  private active = 0;
  private renderGeneration = 0;
  private scale = 1.25;
  private revision = 0;
  private disposed = false;
  private highlightTimer = 0;

  constructor(private inverse?: (page: number, x: number, y: number) => void) {
    const button = (label: string, title: string, action: () => void) =>
      h('button', { class: 'btn small', title, 'aria-label': title, onclick: action }, label);
    this.controls.append(
      button('−', t('Perkecil'), () => void this.zoom(this.scale / 1.2)),
      this.zoomLabel, button('+', t('Perbesar'), () => void this.zoom(this.scale * 1.2)),
      button(t('Lebar'), t('Sesuaikan lebar'), () => void this.fitWidth()),
      this.pageField, this.countLabel);
    this.pageField.addEventListener('change', () => this.jump(Number(this.pageField.value)));
    this.body.addEventListener('scroll', () => this.updatePage());
    this.body.append(this.pages);
  }

  async load(sessionId: string, path: string) {
    const revision = ++this.revision;
    for (const render of this.stagingRenders) render.cancel();
    const previous = this.task;
    this.task = null;
    if (previous) await previous.destroy();
    const pdfjs = await import('pdfjs-dist');
    pdfjs.GlobalWorkerOptions.workerSrc = (await import('pdfjs-dist/build/pdf.worker.min.mjs?url')).default;
    const data: unknown = await ReadFileBase64(sessionId, path);
    if (typeof data !== 'string' || data.length > 90000000) throw new Error(t('Ukuran PDF di luar batas.'));
    const binary = atob(data);
    const bytes = new Uint8Array(binary.length);
    for (let index = 0; index < bytes.length; index++) bytes[index] = binary.charCodeAt(index);
    if (revision !== this.revision || this.disposed) return;
    const task = pdfjs.getDocument({ data: bytes, isEvalSupported: false, maxImageSize: 16000000 });
    this.task = task;
    let doc: PDFDocumentProxy;
    try {
      doc = await task.promise;
    } catch (error) {
      await task.destroy();
      if (revision === this.revision && !this.disposed) throw error;
      return;
    } finally {
      if (this.task === task) this.task = null;
    }
    if (revision !== this.revision || this.disposed) { await doc.destroy(); return; }
    const old = this.doc;
    try {
      if (doc.numPages < 1 || doc.numPages > 10000) throw new Error(t('Jumlah halaman PDF di luar batas.'));
      const first = await doc.getPage(1);
      if (revision !== this.revision || this.disposed) { await doc.destroy(); return; }
      const size = first.getViewport({ scale: 1 });
      if (!old && this.body.clientWidth > 48) this.scale = Math.max(0.3, Math.min(5, (this.body.clientWidth - 48) / size.width));
      let scale: number;
      let next: HTMLDivElement;
      do {
        scale = this.scale;
        next = this.makePages(doc.numPages, first.getViewport({ scale }));
        const firstVisible = Math.min(this.currentPage(), doc.numPages);
        const lastVisible = Math.min(firstVisible + 3, this.lastVisiblePage(), doc.numPages);
        for (let number = firstVisible; number <= Math.max(firstVisible, lastVisible); number++) {
          const holder = next.children[number - 1];
          if (!(holder instanceof HTMLElement)) continue;
          try {
            await this.render(doc, holder, scale, true);
          } catch (error) {
            if (scale === this.scale) throw error;
            break;
          }
        }
      } while (scale !== this.scale && revision === this.revision && !this.disposed);
      if (revision !== this.revision || this.disposed) { await doc.destroy(); return; }
      this.replaceDocument(doc, next, size);
    } catch (error) {
      await doc.destroy();
      if (revision === this.revision && !this.disposed) throw error;
      return;
    }
    if (old) await old.destroy();
  }

  get pageCount() { return this.doc?.numPages ?? 0; }

  async pageText(number: number): Promise<string> {
    if (!this.doc) throw new Error(t('PDF belum siap.'));
    const page = await this.doc.getPage(number);
    const { items } = await page.getTextContent();
    return items.map(item => 'str' in item ? item.str + (item.hasEOL ? '\n' : '') : '').join('').trim();
  }

  private replaceDocument(doc: PDFDocumentProxy, next: HTMLDivElement, size: { width: number; height: number }) {
    const top = this.body.scrollTop, left = this.body.scrollLeft;
    this.stopRendering();
    this.doc = doc;
    this.firstSize = size;
    this.pages.replaceWith(next);
    this.pages = next;
    this.body.scrollTop = top;
    this.body.scrollLeft = left;
    this.pageField.max = String(doc.numPages);
    this.countLabel.textContent = '/ ' + doc.numPages;
    this.zoomLabel.textContent = Math.round(this.scale * 100) + '%';
    this.observe();
    this.updatePage();
  }

  private makePages(count: number, viewport: { width: number; height: number }) {
    const pages = h('div', { class: 'pdf-pages' });
    for (let page = 1; page <= count; page++) {
      const holder = h('div', { class: 'pdf-page' });
      holder.dataset.page = String(page);
      holder.style.width = viewport.width + 'px';
      holder.style.height = viewport.height + 'px';
      holder.addEventListener('dblclick', event => {
        const rect = holder.getBoundingClientRect();
        this.inverse?.(page, (event.clientX - rect.left) / this.scale, (event.clientY - rect.top) / this.scale);
      });
      pages.append(holder);
    }
    return pages;
  }

  private stopRendering() {
    ++this.renderGeneration;
    this.observer?.disconnect();
    this.pending.clear();
    for (const task of this.renders.values()) task.cancel();
    this.renders.clear();
  }

  private observe() {
    const doc = this.doc;
    if (!doc) return;
    const generation = this.renderGeneration;
    this.observer = new IntersectionObserver(entries => {
      if (this.disposed || generation !== this.renderGeneration) return;
      for (const entry of entries) {
        const holder = entry.target;
        if (!(holder instanceof HTMLElement)) continue;
        if (entry.isIntersecting) {
          holder.dataset.visible = 'true';
          if (!holder.dataset.rendered) this.pending.add(holder);
        } else {
          delete holder.dataset.visible;
          this.pending.delete(holder);
          this.renderIds.delete(holder);
          this.renders.get(holder)?.cancel();
          holder.querySelector('canvas')?.remove();
          delete holder.dataset.rendered;
        }
      }
      this.renderPending();
    }, { root: this.body, rootMargin: '600px 0px' });
    for (const holder of this.pages.children) this.observer.observe(holder);
  }

  private renderPending() {
    const doc = this.doc;
    if (!doc || this.disposed) return;
    while (this.active < 3 && this.pending.size) {
      const holder = this.pending.values().next().value;
      if (!holder) return;
      this.pending.delete(holder);
      const generation = this.renderGeneration;
      this.active++;
      void this.render(doc, holder, this.scale).catch(error => {
        if (!this.disposed && generation === this.renderGeneration && holder.dataset.visible) toast(errMsg(error), 'error');
      }).finally(() => {
        this.active--;
        this.renderPending();
      });
    }
  }

  private async render(doc: PDFDocumentProxy, holder: HTMLElement, scale: number, staging = false) {
    if (holder.dataset.rendered) return;
    holder.dataset.rendered = 'true';
    const generation = this.renderGeneration;
    const id = {};
    this.renderIds.set(holder, id);
    const valid = () => !this.disposed && this.renderIds.get(holder) === id
      && (staging || generation === this.renderGeneration && holder.isConnected && !!holder.dataset.visible);
    const page = await doc.getPage(Number(holder.dataset.page));
    if (!valid()) return;
    const viewport = page.getViewport({ scale });
    const ratio = Math.min(window.devicePixelRatio || 1, 2, Math.sqrt(16000000 / (viewport.width * viewport.height)),
      8192 / viewport.width, 8192 / viewport.height);
    if (!Number.isFinite(ratio) || ratio <= 0) throw new Error(t('Ukuran halaman PDF tidak valid.'));
    const canvas = h('canvas');
    canvas.width = Math.max(1, Math.floor(viewport.width * ratio));
    canvas.height = Math.max(1, Math.floor(viewport.height * ratio));
    canvas.style.width = holder.style.width = viewport.width + 'px';
    canvas.style.height = holder.style.height = viewport.height + 'px';
    const context = canvas.getContext('2d');
    if (!context) throw new Error(t('Halaman PDF tidak dapat ditampilkan.'));
    const task = page.render({ canvasContext: context, viewport, transform: [ratio, 0, 0, ratio, 0, 0] });
    if (staging) this.stagingRenders.add(task);
    else this.renders.set(holder, task);
    try {
      await task.promise;
      if (valid()) holder.prepend(canvas);
    } finally {
      if (this.renders.get(holder) === task) this.renders.delete(holder);
      this.stagingRenders.delete(task);
    }
  }

  private fitWidth() {
    if (this.doc) this.zoom((this.body.clientWidth - 48) / this.firstSize.width);
  }

  private zoom(scale: number) {
    const doc = this.doc;
    if (!doc || this.disposed) return;
    const current = this.currentPage();
    this.scale = Math.min(5, Math.max(.25, scale));
    this.stopRendering();
    for (const task of this.stagingRenders) task.cancel();
    const pages = this.makePages(doc.numPages, { width: this.firstSize.width * this.scale, height: this.firstSize.height * this.scale });
    this.pages.replaceWith(pages);
    this.pages = pages;
    this.zoomLabel.textContent = Math.round(this.scale * 100) + '%';
    this.observe();
    this.jump(current);
  }

  currentPage() {
    const top = this.body.getBoundingClientRect().top;
    let start = 0, end = this.pages.children.length;
    while (start < end) {
      const middle = (start + end) >>> 1;
      if (this.pages.children[middle].getBoundingClientRect().bottom > top) end = middle;
      else start = middle + 1;
    }
    return Math.min(start + 1, this.doc?.numPages ?? 1);
  }

  private lastVisiblePage() {
    const bottom = this.body.getBoundingClientRect().bottom;
    let start = 0, end = this.pages.children.length;
    while (start < end) {
      const middle = (start + end) >>> 1;
      if (this.pages.children[middle].getBoundingClientRect().top < bottom) start = middle + 1;
      else end = middle;
    }
    return Math.max(1, start);
  }

  private updatePage() { this.pageField.value = String(this.currentPage()); }

  private jump(page: number) {
    if (!this.doc || !Number.isFinite(page)) return;
    const holder = this.pages.children[Math.max(1, Math.min(Math.round(page), this.doc.numPages)) - 1];
    holder?.scrollIntoView({ block: 'start' });
  }

  mark(page: number, x: number, y: number, w: number, height: number) {
    const holder = this.pages.children[page - 1];
    if (!(holder instanceof HTMLElement)) return;
    const mark = h('div', { class: 'latex-sync-mark' });
    mark.style.left = x * this.scale + 'px';
    mark.style.top = y * this.scale + 'px';
    mark.style.width = Math.max(8, w * this.scale) + 'px';
    mark.style.height = Math.max(8, height * this.scale) + 'px';
    this.pages.querySelector('.latex-sync-mark')?.remove();
    holder.append(mark);
    mark.scrollIntoView({ block: 'center' });
    clearTimeout(this.highlightTimer);
    this.highlightTimer = window.setTimeout(() => mark.remove(), 2000);
  }

  dispose() {
    this.disposed = true;
    this.reset();
  }

  reset() {
    ++this.revision;
    clearTimeout(this.highlightTimer);
    this.stopRendering();
    const report = (error: unknown) => console.warn('PDF cleanup failed:', errMsg(error));
    void this.task?.destroy().catch(report);
    void this.doc?.destroy().catch(report);
    this.task = null;
    this.doc = null;
    this.pages.replaceChildren();
    this.zoomLabel.textContent = '';
    this.countLabel.textContent = '';
    this.updatePage();
  }
}
