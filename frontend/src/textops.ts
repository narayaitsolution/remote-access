function expand(s: string, size: number): string {
  let column = 0;
  return s.replace(/[^\t\r\n]+|\t|\r\n?|\n/g, part => {
    if (part === '\t') {
      const spaces = size - column % size;
      column += spaces;
      return ' '.repeat(spaces);
    }
    column = part.startsWith('\r') || part === '\n' ? 0 : column + part.length;
    return part;
  });
}

export const textOps = {
  join: (s: string) => s.replace(/[ \t]*\n[ \t]*/g, ' '),
  sort: (s: string) => s.split('\n').sort((a, b) => a.localeCompare(b)).join('\n'),
  reverseSort: (s: string) => s.split('\n').sort((a, b) => b.localeCompare(a)).join('\n'),
  unique: (s: string) => [...new Set(s.split('\n'))].join('\n'),
  compact: (s: string) => s.split('\n').filter(line => line.trim()).join('\n'),
  trim: (s: string) => s.replace(/[ \t]+$/gm, ''),
  expand,
  compress: (s: string, size: number) => s.replace(/^[ \t]+/gm, indent => {
    const width = expand(indent, size).length;
    return '\t'.repeat(Math.floor(width / size)) + ' '.repeat(width % size);
  }),
};
