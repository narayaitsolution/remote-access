// English texts for the local file explorer, merged into EN by i18n.ts.
const texts = {
  'Komputer ini': 'This PC',
  'File dan folder di komputer ini': 'Files and folders on this computer',
  'Buka folder…': 'Open folder…',
  'Kembali': 'Back',
  'Maju': 'Forward',
  'Path folder': 'Folder path',
  'Filter folder ini': 'Filter this folder',
  'File dan folder': 'Files and folders',
  'Jenis': 'Type',
  'Ukuran': 'Size',
  'Drive': 'Drive',
  'Folder file': 'File folder',
  '{0} File': '{0} File',
  'File': 'File',
  'Folder ini kosong.': 'This folder is empty.',
  'Daftar file tidak valid.': 'Invalid file listing.',
  'Path folder tidak valid.': 'Invalid folder path.',
  'Nama file atau folder tidak valid.': 'Invalid file or folder name.',
  'Jenis file lokal tidak valid.': 'Invalid local file type.',
  'Buka dengan aplikasi bawaan': 'Open with the default app',
  'Jalankan / buka dengan aplikasi bawaan': 'Run / open with the default app',
  'Jalankan atau buka file ini?': 'Run or open this file?',
  '{0} dipilih': '{0} selected',
  'Hapus permanen': 'Delete permanently',
  'Hapus {0} beserta seluruh isinya secara permanen? Item tidak masuk ke Recycle Bin dan tidak bisa dikembalikan.': 'Permanently delete {0} and everything in it? Items do not go to the Recycle Bin and cannot be recovered.',
  'Hapus {0} secara permanen? Item tidak masuk ke Recycle Bin dan tidak bisa dikembalikan.': 'Permanently delete {0}? Items do not go to the Recycle Bin and cannot be recovered.',
  'Tampilkan file tersembunyi': 'Show hidden files',
};

export type ExplorerText = keyof typeof texts;
export const EN_EXPLORER: Record<string, string> = texts;
