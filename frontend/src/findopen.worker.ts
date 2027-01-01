import type { main } from '../wailsjs/go/models';

const SEARCH_TIME_MS = 2000;
const MAX_PATTERN_LENGTH = 4096;
const MAX_LINE_LENGTH = 32_768;
const MAX_MATCHES = 2000;
const PREVIEW_CONTEXT = 100;
const PREVIEW_LENGTH = 300;

export interface OpenDocument {
  path: string;
  name: string;
  text: string;
}

export interface OpenSearchRequest {
  query: main.FindQuery;
  documents: OpenDocument[];
}

export interface OpenSearchResult {
  matches: { documentIndex: number; match: main.FindMatch }[];
  truncated: boolean;
  skippedLineLimit?: number;
  timedOut: boolean;
}

export type OpenSearchReply = { result: OpenSearchResult } | { error: string } | { patternTooLong: true };

interface DocumentSearch {
  pattern: RegExp;
  deadline: number;
  lineLimit: number;
}

function escapeRegex(text: string) {
  return text.replace(/[.*+?^$\{\}()|[\]\\]/g, '\\$&');
}

function compileGlob(glob: string) {
  return glob.split(';').map(pattern => pattern.trim()).filter(Boolean).map(pattern => {
    const escaped = escapeRegex(pattern).replace(/\\\*/g, '.*').replace(/\\\?/g, '.');
    return new RegExp('^' + escaped + '$', 'i');
  });
}

function compilePattern(query: main.FindQuery) {
  let pattern = query.regex ? query.pattern : escapeRegex(query.pattern);
  if (query.wholeWord) pattern = '(?<![\\p{L}\\p{N}_])(?:' + pattern + ')(?![\\p{L}\\p{N}_])';
  return new RegExp(pattern, query.matchCase ? 'gu' : 'giu');
}

function findMatches(request: OpenSearchRequest): OpenSearchResult {
  const { query, documents } = request;
  const deadline = performance.now() + SEARCH_TIME_MS;
  const search = {
    pattern: compilePattern(query),
    deadline,
    lineLimit: query.regex ? MAX_LINE_LENGTH : Infinity,
  };
  const filters = compileGlob(query.glob);
  const result: OpenSearchResult = { matches: [], truncated: false, timedOut: false };
  for (const [documentIndex, document] of documents.entries()) {
    if (performance.now() >= deadline) {
      result.timedOut = true;
      break;
    }
    if (filters.length && !filters.some(filter => filter.test(document.name))) continue;
    if (!searchDocument(document, documentIndex, search, result)) break;
  }
  return result;
}

function searchDocument(document: OpenDocument, documentIndex: number, search: DocumentSearch, result: OpenSearchResult) {
  let start = 0;
  let line = 1;
  while (start <= document.text.length) {
    if (performance.now() >= search.deadline) {
      result.timedOut = true;
      return false;
    }
    const newline = document.text.indexOf('\n', start);
    let end = newline < 0 ? document.text.length : newline;
    if (newline >= 0 && document.text[end - 1] === '\r') end--;
    if (end - start > search.lineLimit) {
      result.skippedLineLimit = search.lineLimit;
    } else {
      const text = document.text.slice(start, end);
      const location = { path: document.path, line, documentIndex };
      if (!addLineMatches(text, location, search.pattern, result)) return false;
    }
    if (newline < 0) break;
    start = newline + 1;
    line++;
  }
  return true;
}

function addLineMatches(
  text: string, location: { path: string; line: number; documentIndex: number },
  pattern: RegExp, result: OpenSearchResult,
) {
  for (const match of text.matchAll(pattern)) {
    if (result.matches.length >= MAX_MATCHES) {
      result.truncated = true;
      return false;
    }
    const column = match.index ?? 0;
    const previewStart = Math.max(0, column - PREVIEW_CONTEXT);
    result.matches.push({
      documentIndex: location.documentIndex,
      match: {
        path: location.path,
        line: location.line,
        col: column + 1,
        length: match[0].length,
        text: text.slice(previewStart, previewStart + PREVIEW_LENGTH),
      },
    });
  }
  return true;
}

self.addEventListener('message', (event: MessageEvent<OpenSearchRequest>) => {
  const { query } = event.data;
  if (query.pattern.length > MAX_PATTERN_LENGTH || query.glob.length > MAX_PATTERN_LENGTH) {
    self.postMessage({ patternTooLong: true } satisfies OpenSearchReply);
    return;
  }
  try {
    self.postMessage({ result: findMatches(event.data) } satisfies OpenSearchReply);
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    self.postMessage({ error: message } satisfies OpenSearchReply);
  }
});
