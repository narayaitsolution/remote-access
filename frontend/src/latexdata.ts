import type { main } from '../wailsjs/go/models';

export type TexIssue = Pick<main.TexIssue, 'file' | 'line' | 'message'> & { severity: 'error' | 'warning' | 'info' };
export type TexBuildResult = Pick<main.TexBuildResult, 'ok' | 'pdf' | 'log' | 'sync' | 'cancelled'> & { issues: TexIssue[] };
export type TexProject = Pick<main.TexProject, 'main' | 'files' | 'labels' | 'cites' | 'outline' | 'truncated'>;
export type TexStatus = Pick<main.TexStatus, 'engine' | 'engines' | 'version' | 'installable'>;

export function record(value: unknown): Record<string, unknown> {
  if (typeof value !== 'object' || !value || Array.isArray(value)) throw new Error('Invalid TeX response');
  return value as Record<string, unknown>;
}

function list(value: unknown, limit: number): unknown[] {
  if (value == null) return [];
  if (!Array.isArray(value) || value.length > limit) throw new Error('Invalid TeX list');
  return value;
}

function text(value: unknown, limit = 8192): string {
  if (typeof value !== 'string' || value.length > limit) throw new Error('Invalid TeX text');
  return value;
}

export function texPath(value: unknown, empty = false): string {
  const path = text(value, 4096);
  if (empty && path === '') return path;
  if (!path.startsWith('/') || /[\\\x00-\x1f\x7f]/.test(path) || path.slice(1).split('/').some(part => !part || part === '.' || part === '..')) {
    throw new Error('Invalid TeX path');
  }
  return path;
}

export function texLine(value: unknown, min = 1): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < min) throw new Error('Invalid TeX line or page');
  return value;
}

export function texPoint(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || Math.abs(value) > 100000) throw new Error('Invalid SyncTeX coordinate');
  return value;
}

export function texStatus(value: unknown): TexStatus {
  const status = record(value);
  return {
    engine: text(status.engine, 64),
    engines: list(status.engines, 32).map(engine => text(engine, 64)),
    version: text(status.version),
    installable: status.installable === true,
  };
}

export function texProject(value: unknown): TexProject {
  const project = record(value);
  return {
    main: texPath(project.main),
    files: list(project.files, 5000).map(file => texPath(file)),
    labels: list(project.labels, 10000).map(value => {
      const label = record(value);
      return { name: text(label.name), file: texPath(label.file), line: texLine(label.line) };
    }),
    cites: list(project.cites, 10000).map(value => {
      const cite = record(value);
      return {
        key: text(cite.key), title: text(cite.title), author: text(cite.author),
        year: text(cite.year, 64), file: texPath(cite.file), line: texLine(cite.line),
      };
    }),
    outline: list(project.outline, 10000).map(value => {
      const item = record(value);
      return {
        title: text(item.title), kind: text(item.kind, 64), file: texPath(item.file),
        line: texLine(item.line), level: texLine(item.level, 0),
      };
    }),
    truncated: project.truncated === true,
  };
}

export function texResult(value: unknown): TexBuildResult {
  const result = record(value);
  return {
    ok: result.ok === true, pdf: texPath(result.pdf, true), log: text(result.log, 2000000),
    sync: result.sync === true, cancelled: result.cancelled === true,
    issues: list(result.issues, 10000).map(value => {
      const issue = record(value);
      const severity = issue.severity;
      if (severity !== 'error' && severity !== 'warning' && severity !== 'info') throw new Error('Invalid TeX issue');
      return { file: texPath(issue.file, true), line: texLine(issue.line, 0), severity, message: text(issue.message) };
    }),
  };
}
