// Wording suggestions of the AI in the editor; the user accepts or declines them one by one.
import './suggestions.css';
import type * as Monaco from 'monaco-editor';
import { t } from './i18n';
import { checkLatex, latexBody } from './latexai';
import { h } from './ui';

export interface ProposedEdit { old_text: string; new_text: string; reason: string }
export interface SuggestionCounts { waiting: number; accepted: number; declined: number }

type Offsets = { start: number; end: number };
type Marks = Monaco.editor.IEditorDecorationsCollection;

interface Suggestion {
  oldText: string;
  newText: string;
  reason: string;
  marks: Marks;
}

const commentCount = (text: string) => text.match(/(?<!\\)%/g)?.length ?? 0;
const pairKey = (oldText: string, newText: string) => JSON.stringify([oldText, newText]);

export class Suggestions {
  private waiting: Suggestion[] = [];
  private current: Suggestion | null = null;
  private scope: Marks | null = null;
  private declinedPairs = new Set<string>();
  private accepted = 0;
  private declined = 0;
  private zoneId = '';
  private zoneSize: ResizeObserver | null = null;
  private listeners: Monaco.IDisposable[];

  constructor(private editor: Monaco.editor.IStandaloneCodeEditor, private model: Monaco.editor.ITextModel, private monaco: typeof Monaco) {
    this.listeners = [
      model.onDidChangeContent(() => this.dropChanged()),
      editor.onMouseDown(event => {
        const position = event.target.position;
        const clicked = position && this.waiting.find(item => this.rangeOf(item)?.containsPosition(position));
        if (clicked && clicked !== this.current) this.show(clicked);
      }),
    ];
  }

  counts(): SuggestionCounts {
    return { waiting: this.waiting.length, accepted: this.accepted, declined: this.declined };
  }

  /** Limits the next proposals to this part of the text; null means the whole document. */
  setScope(offsets: Offsets | null) {
    this.scope?.clear();
    this.scope = offsets && this.mark(offsets, '');
  }

  /** Forgets waiting suggestions inside a part the user wants rewritten again. */
  clearInside(offsets: Offsets) {
    const range = this.toRange(offsets);
    for (const item of [...this.waiting]) {
      const itemRange = this.rangeOf(item);
      if (itemRange && this.monaco.Range.areIntersecting(itemRange, range)) this.remove(item);
    }
    this.showNext(offsets.start);
  }

  /** Shows the valid edits and returns why the others were refused. */
  propose(edits: ProposedEdit[]): string[] {
    const refused: string[] = [];
    edits.forEach((edit, index) => {
      const problem = this.add(edit);
      if (problem) refused.push(`edit ${index + 1}: ${problem}`);
    });
    this.sortWaiting();
    if (!this.current) this.showNext(0);
    else this.show(this.current);
    return refused;
  }

  revealCurrent() {
    const range = this.current && this.rangeOf(this.current);
    if (range) this.editor.revealRangeInCenter(range);
  }

  dispose() {
    this.listeners.forEach(listener => listener.dispose());
    this.removeZone();
  }

  private add(edit: ProposedEdit): string {
    const oldText = this.normalize(edit.old_text);
    const newText = this.normalize(edit.new_text);
    if (!oldText.trim()) return 'old_text is empty.';
    if (oldText === newText) return 'old_text and new_text are the same.';
    if (this.declinedPairs.has(pairKey(oldText, newText))) return 'the user declined this suggestion before.';

    const found = this.find(oldText);
    if (typeof found === 'string') return found;
    const range = this.toRange(found);
    const overlaps = this.waiting.some(item => {
      const other = this.rangeOf(item);
      return other && this.monaco.Range.areIntersecting(other, range);
    });
    if (overlaps) return 'it overlaps a suggestion that still waits for the user.';

    if (commentCount(newText) > commentCount(oldText)) return 'it adds an unescaped %, which starts a comment. Put remarks in the chat.';
    const changes = checkLatex(oldText, newText);
    if (changes.length) {
      const kinds = changes.map(change => change.kind).join(', ');
      return `it changes protected LaTeX content (${kinds}). Keep citations, labels, references, maths, environments and braces exactly as they are.`;
    }
    this.waiting.push({ oldText, newText, reason: edit.reason, marks: this.mark(found, 'suggest-old') });
    return '';
  }

  private find(oldText: string): Offsets | string {
    const text = this.model.getValue();
    const body = latexBody(text);
    const scope = this.scopeOffsets();
    if (this.scope && !scope) return 'the text the user selected is gone.';
    const from = Math.max(body.start, scope?.start ?? 0);
    const to = Math.min(body.end, scope?.end ?? text.length);
    const place = scope ? 'the text the user selected; change only that part' : 'the body of the document';

    const start = text.indexOf(oldText, from);
    if (start < 0 || start + oldText.length > to) return `old_text was not found in ${place}. Copy it exactly.`;
    const again = text.indexOf(oldText, start + 1);
    if (again >= 0 && again + oldText.length <= to) return 'old_text occurs more than once. Include more of the surrounding text.';
    return { start, end: start + oldText.length };
  }

  private scopeOffsets(): Offsets | null {
    const range = this.scope?.getRange(0);
    if (!range || range.isEmpty()) return null;
    return { start: this.model.getOffsetAt(range.getStartPosition()), end: this.model.getOffsetAt(range.getEndPosition()) };
  }

  private normalize(text: string): string {
    return text.replace(/\r\n|\r|\n/g, this.model.getEOL());
  }

  private toRange(offsets: Offsets): Monaco.Range {
    return this.monaco.Range.fromPositions(this.model.getPositionAt(offsets.start), this.model.getPositionAt(offsets.end));
  }

  private mark(offsets: Offsets, inlineClassName: string): Marks {
    return this.editor.createDecorationsCollection([this.decoration(this.toRange(offsets), inlineClassName)]);
  }

  private decoration(range: Monaco.Range, inlineClassName: string): Monaco.editor.IModelDeltaDecoration {
    const stickiness = this.monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges;
    return { range, options: { inlineClassName, stickiness } };
  }

  private rangeOf(item: Suggestion): Monaco.Range | null {
    return item.marks.getRange(0);
  }

  private startOf(item: Suggestion): number {
    const range = this.rangeOf(item);
    return range ? this.model.getOffsetAt(range.getStartPosition()) : 0;
  }

  private sortWaiting() {
    this.waiting.sort((left, right) => this.startOf(left) - this.startOf(right));
  }

  private accept(item: Suggestion) {
    const range = this.rangeOf(item);
    if (!range || this.editor.getOption(this.monaco.editor.EditorOption.readOnly)) return;
    const start = this.startOf(item);
    this.remove(item);
    this.editor.pushUndoStop();
    this.editor.executeEdits('ai-suggestion', [{ range, text: item.newText }]);
    this.editor.pushUndoStop();
    this.accepted++;
    this.showNext(start);
  }

  private decline(item: Suggestion) {
    const start = this.startOf(item);
    this.declinedPairs.add(pairKey(item.oldText, item.newText));
    this.remove(item);
    this.declined++;
    this.showNext(start);
  }

  private remove(item: Suggestion) {
    item.marks.clear();
    this.waiting = this.waiting.filter(other => other !== item);
    if (this.current !== item) return;
    this.current = null;
    this.removeZone();
  }

  /** The user changed the text of a suggestion, or the file was reloaded. */
  private dropChanged() {
    const changed = this.waiting.filter(item => {
      const range = this.rangeOf(item);
      return !range || this.model.getValueInRange(range) !== item.oldText;
    });
    changed.forEach(item => this.remove(item));
  }

  private showNext(offset: number) {
    if (this.current) return;
    const next = this.waiting.find(item => this.startOf(item) >= offset) ?? this.waiting[0];
    if (!next) return;
    this.show(next);
    this.revealCurrent();
  }

  private move(step: number) {
    if (!this.current) return;
    const index = this.waiting.indexOf(this.current) + step;
    this.show(this.waiting[(index + this.waiting.length) % this.waiting.length]);
    this.revealCurrent();
  }

  private show(item: Suggestion) {
    this.paint(this.current, 'suggest-old');
    this.removeZone();
    this.current = item;
    this.paint(item, 'suggest-old-current');
    this.addZone(item);
  }

  private paint(item: Suggestion | null, className: string) {
    const range = item && this.rangeOf(item);
    if (range) item.marks.set([this.decoration(range, className)]);
  }

  private addZone(item: Suggestion) {
    const range = this.rangeOf(item);
    if (!range) return;
    const box = this.makeBox(item);
    const zone: Monaco.editor.IViewZone = {
      afterLineNumber: range.endLineNumber,
      afterColumn: range.endColumn,
      heightInPx: 120,
      domNode: h('div', { class: 'suggest-zone' }, box),
    };
    this.editor.changeViewZones(zones => { this.zoneId = zones.addZone(zone); });
    this.zoneSize = new ResizeObserver(() => {
      const height = box.offsetHeight + 10;
      if (!box.offsetHeight || height === zone.heightInPx) return;
      zone.heightInPx = height;
      this.editor.changeViewZones(zones => zones.layoutZone(this.zoneId));
    });
    this.zoneSize.observe(box);
  }

  private removeZone() {
    this.zoneSize?.disconnect();
    this.zoneSize = null;
    if (this.zoneId) this.editor.changeViewZones(zones => zones.removeZone(this.zoneId));
    this.zoneId = '';
  }

  private makeBox(item: Suggestion): HTMLElement {
    const button = (label: string, style: string, action: () => void) =>
      h('button', { type: 'button', class: 'btn small ' + style, onclick: action }, label);
    const position = this.waiting.indexOf(item) + 1;
    const several = this.waiting.length > 1;
    const box = h('div', { class: 'suggest-box', role: 'group', 'aria-label': t('Usulan AI') },
      h('div', { class: 'suggest-new' }, item.newText || t('(hapus bagian ini)')),
      item.reason ? h('div', { class: 'suggest-reason' }, item.reason) : null,
      h('div', { class: 'suggest-row' },
        h('span', { class: 'suggest-count' }, t('Usulan {0} dari {1}', position, this.waiting.length)),
        several ? button(t('Sebelumnya'), 'ghost', () => this.move(-1)) : null,
        several ? button(t('Berikutnya'), 'ghost', () => this.move(1)) : null,
        button(t('Tolak usulan'), '', () => this.decline(item)),
        button(t('Terima'), 'primary', () => this.accept(item))));
    for (const type of ['mousedown', 'keydown', 'wheel']) box.addEventListener(type, event => event.stopPropagation());
    return box;
  }
}
