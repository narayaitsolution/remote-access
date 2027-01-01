import { hooks } from './state';
import { t } from './i18n';
import { h, openModal, errMsg, toast } from './ui';

const article = (language: string) => [
  '\\documentclass[12pt,a4paper]{article}',
  '\\usepackage[T1]{fontenc}',
  '\\usepackage[' + language + ']{babel}',
  '\\usepackage{amsmath,graphicx}',
  '\\title{}', '\\author{}', '\\date{\\today}',
  '\\begin{document}', '\\maketitle', '\\section{}', '', '\\end{document}', '',
].join('\n');

export const latexTemplates = {
  articleId: article('indonesian'),
  articleEn: article('english'),
  ieee: [
    '\\documentclass[conference]{IEEEtran}', '\\usepackage{amsmath,graphicx}', '\\begin{document}',
    '\\title{}', '\\author{}', '\\maketitle', '\\begin{abstract}', '', '\\end{abstract}',
    '\\section{Introduction}', '', '\\end{document}', '',
  ].join('\n'),
  thesis: '\\chapter{}\n\\label{chap:}\n\n\\section{}\n\n',
  beamer: [
    '\\documentclass{beamer}', '\\title{}', '\\author{}', '\\begin{document}', '\\frame{\\titlepage}',
    '\\begin{frame}{Title}', '\\begin{itemize}', '  \\item ', '\\end{itemize}', '\\end{frame}', '\\end{document}', '',
  ].join('\n'),
  letter: [
    '\\documentclass{letter}', '\\signature{}', '\\address{}', '\\begin{document}',
    '\\begin{letter}{}', '\\opening{Dear }', '', '\\closing{Sincerely,}', '\\end{letter}', '\\end{document}', '',
  ].join('\n'),
};

export async function newLatexDocument() {
  const options: [keyof typeof latexTemplates, string][] = [
    ['articleId', t('Artikel (Bahasa Indonesia)')], ['articleEn', t('Artikel (Bahasa Inggris)')],
    ['ieee', t('Konferensi IEEE')], ['thesis', t('Bab tesis')], ['beamer', 'Beamer'], ['letter', t('Surat')],
  ];
  const select = h('select', { 'aria-label': t('Templat LaTeX') },
    ...options.map(([value, label]) => h('option', { value }, label)));
  const result = await openModal(t('Dokumen LaTeX baru…'), h('div', { class: 'form' }, select), [
    { label: t('Batal'), value: 'cancel' }, { label: t('Buat'), value: 'ok', primary: true },
  ]);
  if (result !== 'ok') return;
  const entry = options.find(([key]) => key === select.value);
  if (!entry) return;
  try { await hooks.newDocument(latexTemplates[entry[0]], 'document.tex', 'latex'); }
  catch (error) { toast(errMsg(error), 'error'); }
}
