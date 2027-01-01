# Riwayat versi Remote Terminal

Fitur baru menaikkan angka utama (mis. 10.0 → 11.0); perbaikan dan perubahan kecil menaikkan angka di belakang titik (mis. 8.1 → 8.2).
Bagian setiap versi di file ini ditampilkan di jendela Informasi aplikasi dan di jendela update.

## 16.0
- **Editor LaTeX** untuk file di komputer ini maupun di server: teks di kiri, PDF di kanan. Ada pelengkapan perintah, `\ref`, dan `\cite`, kerangka dokumen, serta template artikel, IEEE, bab skripsi, presentasi, dan surat.
- **Kompilasi** dengan Tectonic, latexmk, atau pdfLaTeX (`Ctrl+Alt+B`), bisa juga otomatis saat menyimpan. Kesalahan ditampilkan dalam daftar dan bisa diklik untuk menuju barisnya. Jika kompilasi gagal, PDF sebelumnya tetap ditampilkan.
- **Lompat antara teks dan PDF**: klik dua kali di PDF untuk ke teks sumbernya, atau `Ctrl+Alt+J` untuk sebaliknya.
- **Pasang Tectonic dari aplikasi** jika komputer ini belum punya LaTeX (sekitar 20 MB). Kompilasi pertama mengunduh paket LaTeX dan bisa memakan beberapa menit. File di server dikompilasi di server dengan LaTeX yang terpasang di sana.
- **Perbaiki tulisan dengan AI**: AI membaca seluruh paper, lalu menyorot bagian yang diusulkan berubah beserta penggantinya. Terima atau tolak satu per satu. Blok teks untuk meningkatkan atau memparafrase bagian itu saja. Bahasanya mengikuti dokumen.
- **AI riset**: review ilmiah, tulis abstrak, serta periksa sitasi dan label. Error LaTeX diperbaiki langsung di file yang terbuka.
- **AI membaca PDF** yang sedang dibuka: ringkas, jelaskan, review, dan terjemahkan. PDF hasil scan belum bisa dibaca.
- **Konfirmasi saat menutup aplikasi.**
- **Pengaman hasil AI**: aplikasi memberi peringatan jika sitasi, label, atau rumus hilang atau berubah. Hasil tidak pernah disimpan otomatis.
- **Cari referensi** di OpenAlex dan Crossref setelah Anda mengizinkan, lalu tambahkan ke file `.bib`. Hanya kata kunci pencarian yang dikirim.

## 15.6
- **Editor teks untuk file lokal dan server**: buat dokumen, buka dan simpan file, simpan sebagai file baru di komputer ini atau server, dan simpan semua. Tersedia pilihan encoding, akhir baris, operasi baris, penanda, pencarian dalam file atau semua dokumen terbuka, serta daftar file terbaru.
- **Dokumen belum disimpan dipulihkan** setelah aplikasi ditutup. File juga bisa dibuka dengan menyeretnya ke aplikasi atau memberikannya sebagai argumen saat aplikasi dijalankan.
- **Komputer ini** muncul di atas daftar server, dengan penjelajah folder dan drive lokal.
- **Buka file lokal sesuai jenisnya**: teks di editor, PDF dan gambar di penampil bawaan, serta Office, arsip, media, dan file lain di program masing-masing. Program dan skrip meminta konfirmasi sebelum dibuka.
- **File Office dan file lain yang dibuka dengan program lokal dari server** diunduh ke komputer ini; saat file terbuka, tidak ada yang diunggah ke server. Setelah ditutup, salinan yang tidak berubah dihapus. Untuk salinan yang berubah, aplikasi menanyakan apakah akan diunggah, lalu menghapus salinan lokal setelah pilihan dibuat.
- **Konflik dan kegagalan upload**: jika upload gagal, salinan lokal tetap ada. Jika file server berubah sementara itu, Anda bisa menimpa, menyimpan sebagai salinan, atau membuang perubahan.
- **AI untuk dokumen**: Review, perbaiki ejaan, perbagus, persingkat, lanjutkan, ringkas, terjemahkan, dan jelaskan. Hasil ditampilkan untuk dibandingkan sebelum diterapkan, bisa di-undo, dan tidak pernah disimpan otomatis. Untuk dokumen lokal, aplikasi hanya memberi AI dokumen yang terbuka di editor.

## 15.5
- **Autostart (Windows dan Linux)**: opsi baru di jendela setting (ikon gear). Aplikasi terbuka dalam keadaan minimize setelah pengguna login, sehingga komputer yang sudah diizinkan untuk di-remote bisa di-remote lagi setelah restart. Autostart tidak menyambung ke server mana pun, dan bawaannya mati. Di Linux, aktifkan juga login otomatis jika tidak ada yang login di tempat. Di Windows, opsi *Izinkan juga di layar login* sudah menyala sendiri bersama komputer, jadi tidak memerlukan autostart.

## 15.4
- **Remote Desktop layar penuh 1:1**: saat terhubung, layar komputer tujuan memenuhi monitor Anda tanpa diperkecil, sehingga setajam aslinya. Tekan *F11* atau arahkan mouse ke tepi atas untuk keluar, misalnya untuk membuka sidebar file. Pilihan terakhir diingat untuk koneksi berikutnya.
- **Teks lebih tajam**: bagian layar yang berisi teks, garis, dan warna polos langsung dikirim tanpa kompresi yang mengaburkan, tanpa menunggu kualitas naik. Foto dan video tetap mengikuti kecepatan koneksi.
- **Perbaikan copy-paste**: teks yang disalin tidak lagi hilang jika clipboard sedang dipakai program lain. Setelah update, klik *Terapkan* di komputer tujuan yang memakai service layar login.

## 15.3
- **Perbaikan copy-paste Remote Desktop**: teks yang disalin saat komputer tujuan masih terkunci atau di layar login tidak lagi hilang, tetapi dipasang di clipboard setelah layarnya terbuka. Teks juga dikirim ulang setelah koneksi tersambung kembali. Di komputer tujuan yang memakai service layar login, klik *Terapkan* setelah update.
- **Perbaikan Remote Desktop**: pesan "Layar komputer ini sedang tidak bisa ditampilkan" kini hilang setelah layar komputer tujuan tampil kembali. Sebelumnya pesan itu bisa tertinggal setelah koneksi tersambung ulang, misalnya sesudah login.

## 15.2
- **Resolusi mengikuti layar Anda**: saat me-remote, resolusi komputer tujuan disamakan dengan resolusi monitor yang Anda pakai. Jika tidak didukung, resolusi komputer tujuan sendiri yang dipakai. Resolusi semula kembali sekitar 10 detik setelah Anda memutus koneksi. Berlaku untuk tujuan Windows dan Linux (X11); komputer tujuan harus sudah memakai 15.2.
- **Kualitas gambar mulai dari sedang**: seimbang antara kecepatan dan kejernihan, naik selama koneksi baik dan turun saat koneksi melambat. Kualitas terendah kini tetap memakai resolusi penuh, sehingga teks tetap terbaca.

## 15.1
- **Remote di layar login (Windows)**: opsi baru *Izinkan juga di layar login* di jendela Remote Desktop (ikon monitor) pada komputer tujuan. Layar login, layar kunci, dan permintaan izin administrator (UAC) bisa dilihat dan dikendalikan, juga setelah komputer di-restart dan saat aplikasinya ditutup. Bawaannya mati; saat diaktifkan, Windows meminta izin administrator untuk memasang service.
- **File tetap milik pengguna**: sidebar membuka file sebagai pengguna yang sedang login di komputer tujuan. Sebelum ada yang login, file belum bisa dibuka.
- **Perbaikan update di Linux dan macOS**: versi 15.0 menawarkan file Windows. Pengguna Linux dan macOS perlu mengunduh 15.1 langsung dari halaman Releases; setelah itu update berjalan normal.

## 15.0
- **Remote Desktop di jaringan lokal**: komputer yang menjalankan Remote Terminal bisa saling me-remote. Di komputer tujuan, klik ikon monitor di bagian atas, isi password akses, lalu *Terapkan*. Di komputer Anda: *Server baru* → *Remote Desktop*; komputer di jaringan yang sama dicari otomatis, atau isi alamat IP-nya.
- **Gambar mengikuti koneksi**: respons cepat didahulukan. Kualitas mulai rendah, naik bertahap selama koneksi lancar sampai gambar tajam tanpa kompresi, dan langsung turun saat koneksi melambat. Ukuran gambar menyesuaikan panel dan perubahan resolusi di komputer tujuan; monitor bisa dipilih.
- **Clipboard bersama**: teks yang disalin dengan Ctrl+C di satu komputer bisa langsung ditempel dengan Ctrl+V di komputer lain. Antara Mac dan Windows/Linux, Ctrl dan Cmd ditukar otomatis.
- **File**: sidebar menampilkan file komputer tujuan untuk upload, download, rename, hapus, dan edit, lewat koneksi terpisah supaya gambar tidak tersendat.
- **Keamanan**: koneksi terenkripsi, fingerprint diperiksa, hanya alamat jaringan lokal/VPN yang diterima, dan percobaan password dibatasi. Ada pemberitahuan saat seseorang terhubung, dan koneksinya bisa diputus.
- **Linux dan macOS (eksperimental)**: rilis kini juga berisi aplikasi untuk Linux x64 dan macOS. Di Linux, layar yang bisa di-remote hanya sesi Xorg/X11.

## 14.1
- **Mode Agen lebih terlihat**: semua aksi AI kini tampil di layar utama. Perintah yang sebelumnya berjalan tersembunyi diketik di terminal (membaca file dengan `cat`, melihat folder dengan `ls -la`); jika terminal sedang dipakai program lain, AI memakai terminal di tab baru. Penjelasan, rencana, pertanyaan, dan konfirmasi hanya ada di AI Sidebar (kotak konfirmasi tidak lagi menutupi terminal).

## 14.0
- **Keymap**: di jendela *Program pendukung* (ikon gear) ada tombol *Keymap* yang menampilkan semua shortcut. Klik sebuah shortcut lalu tekan tombol yang baru; bisa juga dikosongkan atau dikembalikan ke bawaan. Perubahan langsung dipakai dan disimpan di `config.toml` (bagian `[settings.keys]`). Jika tombolnya sudah dipakai shortcut lain, shortcut lama itu dikosongkan dan diberi tahu.
- **Ikon setting**: ikon kunci pas di bagian atas diganti ikon gear.

## 13.1
- **Reset setting**: di jendela *Program pendukung* (ikon kunci pas) ada tombol *Reset…* untuk mengembalikan setting aplikasi ke bawaan dengan membuat ulang `config.toml`. Daftar server, password, host key, dan provider AI tidak diubah. Aplikasi dibuka ulang setelahnya.

## 13.0
- **Pilihan MAC SSH**: saat menambah atau mengedit server, Anda bisa memilih Message Authentication Code (MAC) yang dipakai. Opsional; bawaannya *Tidak ditentukan (otomatis)*. Daftarnya diambil dari `ssh -Q mac` di komputer Anda, dibatasi pada yang didukung aplikasi. Jika dipilih, koneksi memakai cipher AES-CTR supaya MAC tersebut benar-benar digunakan.

## 12.1
- **AI Sidebar lebih ringkas**: tombol *Chat baru* kini berupa ikon saja, dan informasi terminal, jumlah token chat, serta sisa limit di bagian atas panel AI dihapus.
- **Konfirmasi sebelum menutup**: menutup tab (tombol ×, klik tengah, atau shortcut) dan menutup panel split kini selalu bertanya dulu. Pilihan bawaannya *Ya*, jadi cukup tekan Enter.
- **Urutkan file di sidebar SFTP**: header kolom *Nama* dan *Waktu* di atas daftar file. Klik untuk mengurutkan isi folder menurut kolom itu; klik lagi untuk membalik urutan (naik/turun). Folder tetap di atas. Setiap file kini juga menampilkan waktu upload/perubahan terakhirnya.

## 12.0
- **Google Antigravity di AI Sidebar**: chat dan Mode Agen kini bisa memakai Gemini (dan model lain yang tersedia di akun Google Anda) lewat Antigravity CLI (`agy`) yang terpasang di komputer, tanpa API key. Alat bawaan Antigravity yang bekerja di komputer lokal ditolak; AI hanya bekerja di server lewat alat Remote Terminal, dengan izin Anda.
- **Shortcut baru**: split vertikal `Ctrl+Shift+W`, split horizontal `Ctrl+Shift+E`, tutup split/tab `Ctrl+Shift+Q` (ada konfirmasi sebelum menutup tab). Shortcut bawaan lama di `config.toml` dipindahkan otomatis; shortcut yang Anda ubah sendiri tidak disentuh.
- **Perbaikan kode mouse yang muncul di layar**: saat mouse digerakkan di opencode atau shell, kadang muncul teks seperti `35;96;40M…`. Input kini dikirim berurutan dan tidak lagi saling menimpa.
- Daftar donatur selalu diambil dari GitHub saat tab Donasi dibuka dan tidak disimpan di aplikasi.
- README dibuat lebih singkat.

## 11.1
- **Pilihan bahasa**: aplikasi kini tersedia dalam Bahasa Indonesia dan English. Bawaannya mengikuti bahasa Windows; bisa diganti di jendela Informasi (ⓘ → *Bahasa*). Bahasa baru dipakai setelah aplikasi dibuka ulang, dan aplikasi menawarkan untuk membuka ulang saat itu juga.
- **Donasi**: tab baru *♥ Donasi* di jendela Informasi berisi tautan donasi (Lynk.id) dan daftar donatur sebagai ucapan terima kasih. Daftar donatur diambil dari GitHub, jadi bisa bertambah tanpa menunggu versi baru.
- Jendela Informasi kini memakai tab: *Fitur*, *Riwayat versi*, dan *Donasi*.
- **Ikon baru**: prompt terminal `>` dengan sinyal Wi-Fi sebagai kursor — langsung terlihat sebagai aplikasi remote access.

## 11.0
- **Blok & copy di semua terminal**: drag untuk memblok teks dan teks langsung tersalin, kini juga di terminal biasa (tanpa tmux), bukan hanya di tmux.
- **Klik mouse ke program di layar**: klik pada tab, tombol, dan menu program seperti opencode, htop, mc atau panel tmux kini sampai ke program tersebut. Drag atau klik ganda tetap memblok dan menyalin teks.
- **Progress upload/download per file**: setiap file punya bar progress sendiri, dengan keterangan file ke berapa dari berapa.
- **Jendela Informasi** (tombol ⓘ di bagian atas): versi aplikasi, daftar fitur, dan riwayat versi, dengan tombol *Cek update*.
- **Cek update otomatis** saat aplikasi dibuka (di latar belakang). Jika ada versi baru, ditampilkan fitur barunya dengan pilihan *Update* atau *Skip*. *Update* mengunduh `RemoteTerminal.exe` baru ke folder Download dan menjelaskan cara menggantinya tanpa menghapus data server.
- **Nama file tanpa versi**: aplikasi kini selalu bernama `RemoteTerminal.exe`, jadi update cukup dengan mengganti file; versinya terlihat di jendela Informasi.
- AI Sidebar: checkbox *Izinkan baca otomatis* dan *Izinkan ubah otomatis* dihapus karena sudah ada Mode Agen.

## 10.0
- **Mode Agen di AI Sidebar**: AI mengerjakan tugas sampai selesai langsung di layar — mencari file, membukanya di tab editor, mengedit (perubahan disorot), menguji, memperbaiki error (maksimal 5 kali), lalu melapor. Tugas besar bisa diserahkan ke opencode/Claude Code/Codex yang tampil di layar; jika layar sedang dipakai, AI membuka terminal baru di tab baru. Tindakan disetujui otomatis kecuali yang berisiko.
- **AI Companion**: saran kode abu-abu di editor seperti Copilot, diminta dengan `Alt+\` (hemat token), `Tab` untuk menerima. Bekerja dengan API OpenAI-compatible, Claude Code atau Codex.
- Tombol *AI* berganti nama menjadi *AI Sidebar*.

## 9.0
- Editor kode seperti VS Code untuk Python, PHP, Java, Go, C/C++, C#, Ruby, Rust, Kotlin, shell, SQL dan lainnya: autocomplete kata kunci, snippet dengan `Tab`, pilih bahasa di status bar (`Ctrl+K M`), *Format* (`Shift+Alt+F`), palet perintah (`F1`), word wrap (`Alt+Z`), sticky scroll dan folding.
- Minimap dihapus; pengaturan baru `editor_word_wrap` dan `editor_tab_size`.

## 8.4
- File `.exe` diterbitkan di GitHub Releases dan dibangun otomatis oleh GitHub Actions; tes berjalan di setiap push.

## 8.3
- Ikon aplikasi baru.

## 8.2
- Ikon file di sidebar SFTP sama dengan Windows Explorer (sesuai program yang membukanya).

## 8.1
- Perbaikan kotak abu-abu yang menutupi judul tab pertama.

## 8.0
- Penampil PDF, Markdown (preview/edit) dan gambar.
- Edit Word/Excel/PowerPoint di aplikasi Windows dengan upload otomatis setiap disimpan; *Buka dengan aplikasi Windows* untuk semua file.
- Cek program pendukung saat pertama kali dibuka, dengan instalasi satu klik lewat winget (Claude Code, Codex, LibreOffice) dan tombol *Login*.

## 7.0
- Provider AI lewat URL OpenAI-compatible + API key (OpenAI, OpenRouter, Groq, DeepSeek, Ollama, LM Studio…), model tampil di panel AI, API key disimpan terenkripsi.

## 6.0
- Editor file bawaan (Monaco, seperti VS Code): nomor baris, warna sintaks, simpan dengan `Ctrl+S`, peringatan perubahan yang belum disimpan, deteksi konflik.

## 5.1
- AI tidak mengetik ke layar pengguna kecuali diminta; tool baru untuk menjalankan perintah di latar belakang.

## 5.0
- AI berfungsi sebagai chat biasa; setiap akses server butuh izin (baca/ubah); AI bisa mengendalikan program di layar (mis. opencode di tmux); tool pemantau layar.

## 4.0
- Asisten AI memakai Claude Code / Codex yang terpasang: membaca layar, menjalankan perintah, mengirim tombol, membaca/menulis file; persetujuan; pilihan model; pemakaian dan batas.

## 3.1
- Dokumentasi login dengan SSH key.

## 3.0
- Login dengan SSH private key (OpenSSH/PEM, dengan passphrase).

## 2.1
- Teks yang dipotong program sesuai lebar layar disambung kembali saat disalin.

## 2.0
- Notifikasi di pojok kanan atas untuk copy dan setiap aksi file.

## 1.2
- Copy banyak baris memakai baris baru Windows dan membuang spasi pengisi; lisensi MIT.

## 1.1
- README lengkap.

## 1.0
- Rilis pertama: terminal SSH portable, daftar server, tab dan split, sambung ulang otomatis ke tmux, blok untuk copy, sidebar SFTP yang mengikuti folder terminal, upload/download, kelola file, drag & drop.
