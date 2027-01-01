import { SetUnsavedCount, StartupFiles, ListDir, FileExists, SaveEditorBackup, LoadEditorBackup, OwnsEditorBackup } from '../wailsjs/go/main/App';
import { type DocumentBackup, type EditorView, fileKey } from './editor';
import { hooks } from './state';
import type { Pane } from './pane';
import type { Layout } from './layout';
import { toast, errMsg } from './ui';
import { t } from './i18n';

const BACKUP_DELAY_MS = 1500;

function isDocumentBackup(value: unknown): value is DocumentBackup {
  if (typeof value !== 'object' || value === null) return false;
  const entry = value as Record<string, unknown>;
  return typeof entry.path === 'string' && typeof entry.untitled === 'boolean' &&
    ['text', 'stamp', 'encoding', 'language', 'eol'].every(key => entry[key] === undefined || typeof entry[key] === 'string');
}

export class DocumentBackupManager {
  restoring = true;
  private ownsBackup = false;
  private backupTimer = 0;
  private backupWrite = Promise.resolve();
  private backupJson: string | undefined;
  private backupVersions = new Map<EditorView, string>();
  private pendingBackups: DocumentBackup[] = [];
  private lastUnsaved = 0;

  constructor(private local: Pane, private layout: Layout) {}

  removePending(key: string) {
    this.pendingBackups = this.pendingBackups.filter(backup => fileKey('local', backup.path) !== key);
  }

  schedule(immediate = false) {
    if (this.restoring || !this.ownsBackup) return;
    clearTimeout(this.backupTimer);
    if (immediate) this.snapshot();
    else this.backupTimer = window.setTimeout(() => this.snapshot(), BACKUP_DELAY_MS);
  }

  private snapshot() {
    const versions = new Map<EditorView, string>();
    const entries = [...this.pendingBackups];
    for (const pane of hooks.allPanes()) {
      const editor = pane.editor?.peekEditor?.();
      const backup = this.capture(pane);
      if (!backup) continue;
      if (editor && typeof backup.text === 'string') versions.set(editor, editor.backupVersion());
      entries.push(backup);
    }
    const json = entries.length ? JSON.stringify(entries) : '';
    this.backupWrite = this.backupWrite.then(async () => {
      if (this.backupJson !== json) {
        await SaveEditorBackup(json);
        this.backupJson = json;
      }
      this.backupVersions = versions;
      this.reportUnsaved();
    }).catch(error => {
      this.backupJson = undefined;
      this.backupVersions.clear();
      this.reportUnsaved();
      toast(errMsg(error), 'error');
    });
  }

  private capture(pane: Pane): DocumentBackup | null {
    const editor = pane.editor?.peekEditor?.();
    if (editor) return editor.backup();
    if (pane.editor?.sessionId === 'local') return { path: pane.editor.path, untitled: false };
    return null;
  }

  async restore() {
    try {
      this.ownsBackup = await OwnsEditorBackup();
      if (this.ownsBackup) await this.restoreBackup();
      this.restoring = false;
    } catch (error) {
      toast(errMsg(error), 'error');
    }
    try {
      for (const path of await StartupFiles() ?? []) {
        const folder = await ListDir('local', path).catch(() => null);
        if (folder) await this.layout.openExplorer(path);
        else await this.layout.openEditor(this.local, path);
      }
      this.schedule(true);
    } catch (error) {
      toast(errMsg(error), 'error');
    }
  }

  private async restoreBackup() {
    const raw = await LoadEditorBackup();
    let parsed: unknown;
    try {
      parsed = raw ? JSON.parse(raw) : [];
    } catch {
      parsed = undefined;
    }
    if (!Array.isArray(parsed) || !parsed.every(isDocumentBackup)) {
      toast(t('Cadangan editor tidak valid.'), 'error');
      await this.layout.newDocument(raw, t('Cadangan editor'));
      return;
    }
    this.backupJson = raw;
    for (const backup of parsed) {
      try {
        await this.restoreDocument(backup);
      } catch (e) {
        this.pendingBackups.push(backup);
        toast(errMsg(e), 'error');
      }
    }
  }

  private async restoreDocument(backup: DocumentBackup) {
    const exists = backup.untitled || await FileExists('local', backup.path).catch(error => {
      console.warn('Could not check backup file existence:', errMsg(error));
      return true;
    });
    if (backup.untitled || (!exists && typeof backup.text === 'string')) {
      const name = backup.untitled ? backup.path : backup.path.split('/').pop();
      const pane = await this.layout.newDocument(backup.text ?? '', name, backup.language);
      pane.editor?.peekEditor?.().restoreBackup(backup);
      return;
    }
    if (!exists) return;
    const key = fileKey('local', backup.path);
    const alreadyOpen = hooks.allPanes().find(p => p.editor && fileKey(p.editor.sessionId, p.editor.path) === key);
    if (alreadyOpen && typeof backup.text === 'string') {
      const editor = alreadyOpen.editor?.peekEditor?.();
      if (editor && !editor.busy && !editor.dirty) editor.restoreBackup(backup);
      else this.pendingBackups.push(backup);
      return;
    }
    if (!await this.layout.openEditor(this.local, backup.path, backup)) this.pendingBackups.push(backup);
  }

  reportUnsaved() {
    const count = hooks.allPanes().filter(p => {
      if (!p.editor?.dirty) return false;
      const ed = p.editor.peekEditor?.();
      return !ed || ed.sessionId !== 'local' || this.backupVersions.get(ed) !== ed.backupVersion();
    }).length;
    if (count === this.lastUnsaved) return;
    this.lastUnsaved = count;
    void SetUnsavedCount(count).catch(error => toast(errMsg(error), 'error'));
  }
}
