// English texts owned by the document-writing AI assistant.
const texts = {
  'Sudah diterapkan di dokumen ini; belum disimpan. Ctrl+Z untuk membatalkan.': 'Applied in this document; not saved yet. Ctrl+Z to undo.',
  'PDF belum siap.': 'The PDF is not ready yet.',
  'Tanya tentang isi PDF ini…  (Enter kirim · Shift+Enter baris baru)': 'Ask about this PDF…  (Enter sends · Shift+Enter inserts a newline)',
  'AI dapat membaca teks PDF yang sedang dibuka. Tanyakan isinya, atau minta ringkasan, penjelasan, review, atau terjemahan. PDF hasil scan tanpa teks belum bisa dibaca.': 'The AI can read the text of the open PDF. Ask about it, or request a summary, explanation, review or translation. Scanned PDFs without text cannot be read yet.',
  'Membaca dokumen': 'Reading document',
  'Melihat daftar dokumen': 'Listing documents',
  'Mengedit dokumen': 'Editing document',
  'Menulis dokumen': 'Writing document',
  'baris {0}–{1} dipilih': 'lines {0}–{1} selected',
  'baris {0}–{1}': 'lines {0}–{1}',
  'seluruh dokumen': 'whole document',
  'Minta penulisan atau review dokumen…  (Enter kirim · Shift+Enter baris baru)': 'Ask for writing or document review…  (Enter sends · Shift+Enter inserts a newline)',
  'Tanya tentang penulisan atau buka dokumen…  (Enter kirim · Shift+Enter baris baru)': 'Ask about writing or open a document…  (Enter sends · Shift+Enter inserts a newline)',
  'Jangan sertakan dokumen untuk pesan ini': 'Exclude document from this message',
  'Tindakan dokumen lainnya': 'More document actions',
  'Review': 'Review',
  'Perbaiki ejaan': 'Proofread',
  'Perbagus': 'Improve',
  'Lanjutkan': 'Continue',
  'Persingkat': 'Shorten',
  'Ringkas': 'Summarize',
  'Terjemahkan…': 'Translate…',
  'Terjemahkan': 'Translate',
  'Jelaskan': 'Explain',
  'Bahasa tujuan': 'Target language',
  'Buka dokumen teks terlebih dahulu': 'Open a text document first',
  'Dokumen aktif berubah; coba lagi': 'Active document changed; try again',
  'Ganti seleksi': 'Replace selection',
  'Sisipkan di kursor': 'Insert at cursor',
  'Dokumen aktif berubah; hasil tidak diterapkan': 'Active document changed; result was not applied',
  'Diterapkan di editor; belum disimpan': 'Applied in editor; not saved',
  'Dokumen baru': 'New document',
  'Dokumen baru dibuat; belum disimpan': 'New document created; not saved',
  'Gagal menyalin ke clipboard': 'Could not copy to clipboard',
  'Sembunyikan diff': 'Hide diff',
  'Lihat perubahan': 'View changes',
  'Diff terlalu besar; periksa teks hasil di atas.': 'Diff too large; inspect the result above.',
  'Dokumen asli tidak aktif; hasil tidak diterapkan': 'Original document is not active; result was not applied',
  'Dokumen berubah sejak jawaban dibuat; Terapkan dibatalkan': 'Document changed since the request; apply cancelled',
  'Penggantian rentang belum tersedia': 'Replacing by range is not available yet',
  'Terapkan': 'Apply',
  'Blok {0}': 'Block {0}',
  'Tambahkan di akhir': 'Append at end',
  'Salin': 'Copy',
  'Seluruh pesan': 'Whole message',
  'dokumen aktif saat pesan dikirim': 'document active when message was sent',
  'Dokumen yang terbuka untuk chat ini': 'Open documents for this chat',
  'Sebelum': 'Before',
  'Sesudah': 'After',
  '{0} perubahan': '{0} edits',
  'dokumen baru': 'new document',
  [`
        <b>Asisten menulis & review</b><br>
        Dokumen aktif disertakan sebagai konteks. Pilih bagian teks untuk memfokuskan permintaan, atau gunakan seluruh dokumen.<br><br>
        • <i>Review</i>: temukan masalah dan usulkan perbaikan.<br>
        • <i>Perbaiki ejaan</i>: koreksi tanpa mengubah gaya penulis.<br>
        • <i>Perbagus</i> / <i>Lanjutkan</i>: tulis ulang atau lanjutkan teks.<br><br>
        Hasil tidak mengubah atau menyimpan dokumen otomatis. Gunakan <b>Terapkan</b> atau tombol sisipkan setelah memeriksa diff.`]: `<b>Writing and review assistant</b><br>Use the active document or select text to focus your request.<br><br>• <i>Review</i>: find issues and suggest fixes.<br>• <i>Proofread</i>: correct errors while preserving the author's style.<br>• <i>Improve</i> / <i>Continue</i>: rewrite or continue the text.<br><br>Results are not applied or saved automatically. Use <b>Apply</b> or the insert buttons after reviewing the diff.`,
  [`
        <b>Asisten dokumen lokal</b><br>
        Buka atau buat dokumen untuk meminta bantuan menulis, memperbaiki ejaan, review, ringkasan, atau terjemahan.<br><br>
        Contoh: <i>"buat surat permintaan cuti yang sopan"</i> atau <i>"review dokumen aktif"</i>.<br><br>
        Tidak ada server di chat ini; hanya alat dokumen yang tersedia. Perubahan selalu dapat di-undo dan tidak disimpan otomatis.`]: `<b>Local document assistant</b><br>Open or create a document for writing, proofreading, review, summaries, or translations.<br><br>Examples: <i>"write a polite leave request"</i> or <i>"review the active document"</i>.<br><br>Only document tools are available in this chat. Changes are undoable and are never saved automatically.`,
} satisfies Record<string, string>;

export type AIText = keyof typeof texts;
export const EN_AI: Record<string, string> = texts;
