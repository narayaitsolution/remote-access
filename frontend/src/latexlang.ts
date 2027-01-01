import type * as Monaco from 'monaco-editor';
import type { TexProject } from './latexdata';

const projects = new WeakMap<Monaco.editor.ITextModel, () => TexProject | null>();
export const useTexProject = (model: Monaco.editor.ITextModel, project: () => TexProject | null) =>
  projects.set(model, project);

export const commandSnippets: Record<string, string> = {
  section: 'section{${1:Title}}', subsection: 'subsection{${1:Title}}', chapter: 'chapter{${1:Title}}',
  textbf: 'textbf{${1:text}}', textit: 'textit{${1:text}}', emph: 'emph{${1:text}}',
  frac: 'frac{${1:numerator}}{${2:denominator}}', sqrt: 'sqrt{${1:value}}',
  documentclass: 'documentclass{${1:article}}', usepackage: 'usepackage{$1}',
  label: 'label{$1}', ref: 'ref{$1}', eqref: 'eqref{$1}', autoref: 'autoref{$1}', cref: 'cref{$1}',
  cite: 'cite{$1}', citep: 'citep{$1}', citet: 'citet{$1}', input: 'input{$1}', include: 'include{$1}',
  includegraphics: 'includegraphics[width=${1:\\\\linewidth}]{${2:file}}', caption: 'caption{$1}',
  begin: 'begin{${1:environment}}\n\t$0\n\\end{$1}',
  item: 'item $0', footnote: 'footnote{$1}', url: 'url{$1}',
};
const environments = ['abstract', 'align', 'align*', 'array', 'center', 'description', 'document', 'enumerate',
  'equation', 'equation*', 'figure', 'frame', 'itemize', 'minipage', 'quote', 'table', 'tabular', 'verbatim'];
const packages = ['amsmath', 'amssymb', 'babel', 'biblatex', 'booktabs', 'caption', 'cleveref', 'csquotes',
  'fontspec', 'geometry', 'graphicx', 'hyperref', 'listings', 'microtype', 'natbib', 'subcaption', 'xcolor'];
const sectionLevels = ['part', 'chapter', 'section', 'subsection', 'subsubsection', 'paragraph', 'subparagraph'];
const uncomment = (line: string) => line.replace(/(^|[^\\])(?:\\\\)*%.*$/, '$1');
export const environmentSnippet = (name: string) => name + '}\n\t$0\n\\end{' + name + '}';

export function texFolds(lines: string[]): { start: number; end: number }[] {
  const ranges: { start: number; end: number }[] = [];
  const sections: { line: number; level: number }[] = [];
  const stack: { name: string; line: number }[] = [];
  const add = (start: number, end: number) => { if (end > start) ranges.push({ start, end }); };
  lines.forEach((source, index) => {
    const line = index + 1;
    const content = uncomment(source);
    const section = /^\s*\\([a-z]+)\*?\s*\{/.exec(content);
    const level = sectionLevels.indexOf(section?.[1] ?? '');
    if (level >= 0) {
      while (sections.length) {
        const previous = sections[sections.length - 1];
        if (previous.level < level) break;
        sections.pop();
        add(previous.line, line - 1);
      }
      sections.push({ line, level });
    }
    for (const [, command, name] of content.matchAll(/(?<!\\)\\(begin|end)\s*\{([^}]+)\}/g)) {
      if (command === 'begin') stack.push({ name, line });
      else if (stack.at(-1)?.name === name) {
        const open = stack.pop();
        if (open) add(open.line, line);
      }
    }
  });
  for (const section of sections) add(section.line, lines.length);
  return ranges.sort((a, b) => a.start - b.start);
}

export function texWordCount(source: string): number {
  const prose = source.split(/\r?\n/).map(uncomment).join('\n')
    .replace(/(?<!\\)\$\$[\s\S]*?(?<!\\)\$\$|(?<!\\)\$[^$\n]*?(?<!\\)\$|\\\([\s\S]*?\\\)|\\\[[\s\S]*?\\\]/g, ' ')
    .replace(/\\begin\{(math|displaymath|equation\*?|align\*?|gather\*?|multline\*?|alignat\*?|flalign\*?)\}[\s\S]*?\\end\{\1\}/g, ' ')
    .replace(/\\(?:begin|end|documentclass|usepackage|label|(?:auto|eq|c|C|page)?ref|[a-zA-Z]*cite[a-zA-Z]*|bibliography|bibliographystyle|includegraphics|input|include)\*?(?:\s*\[[^\]]*\])*\s*\{[^{}]*\}/g, ' ')
    .replace(/\\[a-zA-Z]+\*?|\\[^a-zA-Z\s]/g, ' ');
  return prose.match(/\p{L}[\p{L}\p{M}\p{N}]*(?:['’-][\p{L}\p{M}\p{N}]+)*/gu)?.length ?? 0;
}

const argument = /\\([A-Za-z]+)\*?(?:\s*\[[^\]]*\])*\s*\{([^{}]*)$/;
const references = new Set(['ref', 'eqref', 'autoref', 'cref', 'Cref']);
const citations = /cite/i;
const fileCommands = new Set(['input', 'include', 'subfile', 'includegraphics']);

function projectPath(path: string, source: string) {
  const folder = source.slice(0, source.lastIndexOf('/') + 1);
  if (path.startsWith(folder)) return path.slice(folder.length);
  const from = folder.split('/').filter(Boolean);
  const to = path.split('/').filter(Boolean);
  while (from.length && from[0] === to[0]) { from.shift(); to.shift(); }
  return '../'.repeat(from.length) + to.join('/');
}

function registerCompletion(monaco: typeof Monaco) {
  monaco.languages.registerCompletionItemProvider('latex', {
    triggerCharacters: ['\\', '{', ',', '/'],
    provideCompletionItems(model, position) {
      const before = uncomment(model.getLineContent(position.lineNumber).slice(0, position.column - 1));
      if (before.length !== position.column - 1) return { suggestions: [] };
      const context = argument.exec(before);
      const project = projects.get(model)?.();
      const kind = monaco.languages.CompletionItemKind;
      const suggestions: Monaco.languages.CompletionItem[] = [];
      let fragment = '';
      let endColumn = position.column;
      const add = (label: string, insertText: string, itemKind: Monaco.languages.CompletionItemKind, detail?: string, snippet = false) => {
        suggestions.push({
          label, insertText, kind: itemKind, detail,
          range: new monaco.Range(position.lineNumber, position.column - fragment.length, position.lineNumber, endColumn),
          insertTextRules: snippet ? monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet : undefined,
        });
      };
      if (context) {
        const [, command, value] = context;
        fragment = (value.split(',').at(-1) ?? '').trimStart();
        if (command === 'begin' || command === 'end') {
          if (command === 'begin' && model.getLineContent(position.lineNumber)[position.column - 1] === '}') endColumn++;
          for (const env of environments) {
            add(env, command === 'begin' ? environmentSnippet(env) : env, kind.Snippet, undefined, command === 'begin');
          }
        } else if (command === 'usepackage') {
          for (const name of packages) add(name, name, kind.Module);
        } else if (references.has(command)) {
          for (const label of project?.labels ?? []) add(label.name, label.name, kind.Reference, label.file + ':' + label.line);
        } else if (citations.test(command)) {
          for (const cite of project?.cites ?? []) add(cite.key, cite.key, kind.Reference, [cite.title, cite.author, cite.year].filter(Boolean).join(' · '));
        } else if (fileCommands.has(command)) {
          for (const file of project?.files ?? []) {
            const path = projectPath(file, project?.main ?? model.uri.path);
            add(path, path, kind.File);
          }
        }
      } else {
        const command = /\\([a-zA-Z]*)$/.exec(before);
        if (command) {
          fragment = command[1];
          for (const [name, snippet] of Object.entries(commandSnippets)) add(name, snippet, kind.Snippet, undefined, true);
        }
      }
      return { suggestions };
    },
  });
}

function registerHover(monaco: typeof Monaco) {
  monaco.languages.registerHoverProvider('latex', {
    provideHover(model, position) {
      const project = projects.get(model)?.();
      if (!project) return null;
      const line = uncomment(model.getLineContent(position.lineNumber));
      for (const match of line.matchAll(/\\([A-Za-z]+)\*?(?:\s*\[[^\]]*\])*\s*\{([^{}]+)\}/g)) {
        let offset = match.index + match[0].lastIndexOf('{') + 1;
        for (const part of match[2].split(',')) {
          const start = offset + part.length - part.trimStart().length + 1;
          const key = part.trim();
          offset += part.length + 1;
          if (!key || position.column < start || position.column > start + key.length) continue;
          const cite = citations.test(match[1]) ? project.cites.find(item => item.key === key) : undefined;
          const label = references.has(match[1]) ? project.labels.find(item => item.name === key) : undefined;
          if (!cite && !label) return null;
          const lines = cite ? [cite.title, cite.author, cite.year] : [label?.file + ':' + label?.line];
          return {
            range: new monaco.Range(position.lineNumber, start, position.lineNumber, start + key.length),
            contents: lines.filter(Boolean).map(value => ({ value: value.replace(/[\\\x60*_{}\[\]<>()!#+|~-]/g, '\\$&'), isTrusted: false })),
          };
        }
      }
      return null;
    },
  });
}

export function registerLatex(monaco: typeof Monaco) {
  const languages = monaco.languages;
  if (!languages.getLanguages().some(language => language.id === 'latex')) {
    languages.register({ id: 'latex', aliases: ['LaTeX'], extensions: ['.tex', '.ltx', '.sty', '.cls'] });
    languages.setMonarchTokensProvider('latex', {
      tokenizer: { root: [[/(?<!\\)%.*/, 'comment'], [/\\[A-Za-z]+@?|\\./, 'keyword'], [/[{}[\]$]/, 'delimiter']] },
    });
  }
  if (!languages.getLanguages().some(language => language.id === 'bibtex')) {
    languages.register({ id: 'bibtex', aliases: ['BibTeX'], extensions: ['.bib'] });
    languages.setMonarchTokensProvider('bibtex', {
      tokenizer: { root: [[/%.*$/, 'comment'], [/@[A-Za-z]+/, 'keyword'], [/[A-Za-z]+(?=\s*=)/, 'attribute.name'], [/"[^"]*"/, 'string']] },
    });
  }
  languages.setLanguageConfiguration('latex', {
    comments: { lineComment: '%' },
    brackets: [['{', '}'], ['[', ']'], ['(', ')']],
    autoClosingPairs: [{ open: '{', close: '}' }, { open: '[', close: ']' }, { open: '(', close: ')' }, { open: '$', close: '$', notIn: ['comment'] }],
    surroundingPairs: [{ open: '{', close: '}' }, { open: '[', close: ']' }, { open: '(', close: ')' }, { open: '$', close: '$' }],
  });
  languages.registerFoldingRangeProvider('latex', { provideFoldingRanges: model => texFolds(model.getLinesContent()) });
  registerCompletion(monaco);
  registerHover(monaco);
}
