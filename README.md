# Remote Terminal

[![Latest release](https://img.shields.io/github/v/release/narayaitsolution/remote-access)](https://github.com/narayaitsolution/remote-access/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A portable SSH terminal and LAN remote desktop with split screens, an SFTP file sidebar, a VS Code-like editor and a built-in AI assistant.

**[⬇ Download `RemoteTerminal.exe`](https://github.com/narayaitsolution/remote-access/releases/latest)**: one file, no installer (Windows 10/11). Experimental builds for Linux (`RemoteTerminal-linux-x64`) and macOS (`RemoteTerminal-macos.zip`) are on the same page; see [Installation](#installation).

## Features

- **Split screen & tabs**: split any pane vertically or horizontally, as often as you like, and move between panes with `Alt+Arrow`.
- **Remote desktop on your LAN**: control another computer running Remote Terminal, with a shared clipboard and its files in the sidebar. See [below](#remote-desktop).
- **SFTP sidebar, on by default**: browse, upload, download and edit server files. It follows the terminal's current folder, even inside tmux. Drag & drop from Explorer works.
- **tmux support**: connect straight into a named tmux session. After a network drop the app reconnects to the same session. The mouse wheel scrolls tmux history.
- **Copy that just works**: select to copy, right-click to paste, in a plain shell, in tmux and in programs like opencode or htop.
- **Code editor**: Monaco (the editor of VS Code) with highlighting for 70+ languages, autocomplete and `Ctrl+S` to save to the server. Also includes PDF, Markdown and image viewers. It also handles local and server files, new documents, save-as, save-all, encodings, line endings, line operations, bookmarks and search; unsaved local documents return after restart. **This computer** adds a local file explorer. Office and other external files open in their own program; files from a server are downloaded for that, and the app asks before uploading changes.
- **Secure logins**: password or SSH key, encrypted with Windows DPAPI, with `known_hosts` checking. The SSH MAC can optionally be fixed per server.
- **Portable**: settings and servers live in `config.toml` next to the `.exe`. The UI is in English or Indonesian.

## Remote desktop

Computers on the same network (or VPN) that run Remote Terminal can control each other. There is no account and no server in between.

1. **On the computer to control**: click the monitor icon at the top, enter an access password and press *Apply*.
2. **On your computer**: *New server* → *Remote Desktop*. Computers on the network are found automatically; otherwise enter the IP address.
3. On the first connection, compare the fingerprint with the one shown on the other computer.

- **Speed first**: only the parts of the screen that changed are sent. The quality starts at medium, rises step by step while the connection keeps up, ends pixel-exact when the picture stands still, and drops at once when the connection slows down. Text and plain areas are sent without loss from the start.
- **Your resolution**: the other computer (Windows, or Linux with X11) switches to the resolution of your monitor while you are connected, and back about 10 seconds after you leave. When it has no such mode, it keeps its own.
- **Full screen, pixel for pixel**: a connection starts in full screen without scaling. Press `F11` or move the mouse to the top edge to leave, for example to open the file sidebar; the last choice is remembered. Otherwise the picture is scaled to the pane. You can pick a monitor.
- **Shared clipboard** for text: `Ctrl+C` on one side, `Ctrl+V` on the other. Between a Mac and other systems, Ctrl and Cmd change places.
- **Files**: the sidebar shows the other computer's files, with the same upload, download and editing as for SSH servers.
- **Security**: encrypted (SSH), only local-network and VPN addresses are accepted, wrong passwords are limited, and the password is stored as a bcrypt hash. The controlled computer sees who is connected and can disconnect them.

| Computer to control | Notes |
|---|---|
| Windows 10/11 | For the sign-in screen, lock screen, administrator (UAC) prompts and programs running as administrator, turn on *Also allow on the sign-in screen* (see below). |
| Linux (experimental) | Xorg/X11 sessions only, not Wayland. |
| macOS (experimental) | Allow *Screen Recording* and *Accessibility* in System Settings. See [Installation](#installation) for the first start. |

**Sign-in screen (Windows, off by default)**: with *Also allow on the sign-in screen* in the same window, the computer can also be controlled while it is locked, after a restart and while the app is closed.

- Windows asks for administrator permission once, to install a service in `C:\Program Files\Remote Terminal Service`. It runs with full rights (SYSTEM), so choose a strong access password. Turning the option off removes it; do that before deleting the app.
- The firewall is opened for *private* and *domain* networks only.
- Files are opened as the signed-in user, so they are available once someone has signed in.
- After updating the app, press *Apply* once to update the service.
- Sign-in screens that require `Ctrl+Alt+Del` first are not supported.

The default port is 47620 (TCP, plus UDP for the search). Sound, printers and copying files through the clipboard are not included.

## Installation

Linux and macOS builds are included from version 15.0 on.

### Windows 10/11

Put `RemoteTerminal.exe` in a folder of its own and run it. Settings are saved next to it. If Windows Firewall asks when you allow remote desktop, allow private networks.

### Linux x64 (experimental)

For Ubuntu 22.04 / 24.04, Linux Mint 21 / 22 and other distributions with GTK 3, WebKitGTK 4.1 and glibc 2.34 or newer. In the folder with the downloaded file:

```bash
sudo apt install libwebkit2gtk-4.1-0
mkdir -p ~/RemoteTerminal && mv RemoteTerminal-linux-x64 ~/RemoteTerminal/
cd ~/RemoteTerminal
chmod +x RemoteTerminal-linux-x64
./RemoteTerminal-linux-x64
```

To control this computer from another one:

- Use an **Xorg/X11** session: `echo $XDG_SESSION_TYPE` must print `x11`. Linux Mint Xfce uses it by default; on Ubuntu 24.04 choose *Ubuntu on Xorg* with the gear on the login screen.
- If the firewall is on (`sudo ufw status`), open the port for your own network, for example:
  ```bash
  sudo ufw allow from 192.168.1.0/24 to any port 47620
  ```
- You must be logged in to the desktop with the app running. To have it back after a restart, turn on *Autostart* in the settings (gear icon). The Linux sign-in screen cannot be controlled, so if nobody signs in at the computer, also turn on automatic login (Linux Mint: *Login Window* → *Users*). Anyone who can switch the computer on can then use it.
- `hostname -I` shows the IP address, in case the search does not find the computer.

### macOS (experimental)

1. Unzip `RemoteTerminal-macos.zip` and move the app to *Applications*.
2. The app is not notarized, so macOS blocks the first start. Open it once, then go to *System Settings → Privacy & Security* and choose *Open Anyway*.
3. To control this Mac from another computer, allow the app under *Privacy & Security* → *Screen Recording* and *Accessibility*, then reopen it.

On Linux and macOS, passwords cannot be saved yet and are asked for on every connection.

## AI assistant

Open the **AI Sidebar** with `Ctrl+Shift+A`. By default it is a normal chat. When a request needs the server, it can read the screen, run commands, and read and write files, **each time with your permission**.

| Provider | What you need |
|---|---|
| **Claude Code** (Anthropic) | The `claude` CLI, signed in. No API key needed. |
| **Codex** (OpenAI) | The `codex` CLI, signed in. No API key needed. |
| **Google Antigravity** (Gemini, plus the other models your account offers) | The [Antigravity](https://antigravity.google) CLI (`agy`), signed in with your Google account. No API key needed. |
| **Any OpenAI-compatible API** | OpenAI, OpenRouter, Groq, DeepSeek, Ollama, LM Studio, … (keys are stored encrypted) |

- **Agent mode**: the AI does a task on screen from start to finish. It finds the file, edits it, tests the result, fixes errors and reports what changed. Risky actions (deleting data, restarting services, firewall changes…) always ask you first.
- **AI Companion**: Copilot-style code suggestions in the editor, requested only with `Alt+\` to save tokens.
- **Document assistant**: review, proofread, improve, shorten, continue, summarize, translate or explain open documents. Compare results before applying; changes can be undone and are never saved automatically. For local documents, the app gives the AI only documents open in the editor.
- **LaTeX editor**: write on the left, see the PDF on the right, for files on this computer or on a server. Compile with Tectonic, latexmk or pdfLaTeX; errors are listed and open their line, and a double click in the PDF jumps to its source. Completes commands, `\ref` and `\cite`; includes an outline and templates. If this computer has no LaTeX, the app can install Tectonic (about 20 MB; packages download on the first build). Server files are compiled on the server with the LaTeX installed there.
- **Research assistant for LaTeX**: reads the whole paper, highlights the wording it would change with a replacement that you accept or decline one by one, enhances or paraphrases only the text you select, reviews the argument, explains and fixes build errors, and checks citations and labels. It works in the language of the document, warns when a change would drop a citation, label or formula, and finds papers in OpenAlex and Crossref after you allow the search.
- **AI reads open PDFs**: ask about the PDF on the screen, or have it summarized, explained, reviewed or translated. Scanned PDFs without text are not supported.
- The tools act on the server, not on your PC. Claude Code gets no local tools, Codex runs read-only, and Antigravity's local tools are refused.

## Keyboard shortcuts

| Shortcut | Action |
|---|---|
| `Ctrl+Shift+T` | New tab |
| `Ctrl+Shift+W` / `Ctrl+Shift+E` | Split vertically / horizontally |
| `Ctrl+Shift+Q` | Close split / tab (asks before closing a tab) |
| `Ctrl+Shift+B` | SFTP sidebar (left) |
| `Ctrl+Shift+A` | AI Sidebar (right) |
| `Alt+Arrow` | Move between panes |
| `Ctrl+Tab`, `Ctrl+1…9` | Switch tabs |
| `Ctrl+Shift+C` / `Ctrl+Shift+V` | Copy / paste |
| `Ctrl+Wheel`, `F11` | Zoom / full screen |
| `Ctrl+Alt+B` | Compile the open LaTeX document |
| `Ctrl+Alt+J` | Jump from the LaTeX text to its place in the PDF |
| Editor menu and Keymap | New/open/save/save all, line operations, bookmarks, find in files, encoding and line endings; view or change editor shortcuts in Keymap. |

Shortcuts can be viewed and changed in the app: gear icon → **Keymap**. They are saved in `config.toml` under `[settings.keys]`. Navigation keys (arrows, Enter, Esc), `Ctrl+Wheel` and the editor's built-in keys are fixed.

## Updates

The app checks GitHub for a new version at start-up. To update, close the app and replace `RemoteTerminal.exe`. **Keep `config.toml` and `known_hosts`**: they hold your servers and settings.

## Development

Requirements: Windows 10/11, [Go](https://go.dev/dl/) 1.26+, [Node.js](https://nodejs.org/) 20+.

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1   # once
.\build.ps1        # → build\bin\RemoteTerminal.exe
go test ./...      # tests (in-process fake SSH/SFTP server)
```

Releases: bump `version.go` and `wails.json`, add a row below and a section to [`CHANGELOG.id.md`](CHANGELOG.id.md), then push a `v<version>` tag. GitHub Actions publishes the `.exe` and the Linux and macOS builds. A new feature raises the major number; fixes raise the minor.

## Version history

The full Indonesian changelog is in [`CHANGELOG.id.md`](CHANGELOG.id.md) and in the app (ⓘ).

<details>
<summary><b>Show all versions</b></summary>

| Version | Type | Changes |
|---|---|---|
| **16.0** | Feature | **LaTeX editor** for local and server files with PDF preview, and a research and writing assistant that follows the language of the document. |
| **15.6** | Feature | **Text editor** for local and server files, local file explorer, external file opening with upload prompts, and document AI with reviewable, undoable changes. |
| **15.5** | Feature | **Autostart** option in the settings (Windows and Linux): opens the app minimized after signing in, so the computer can be controlled again after a restart. |
| **15.4** | Fix | Remote desktop: true **full screen** without scaling, started on connect (`F11` to leave); text and plain areas are sent without loss at once; a copy is no longer lost while another program uses the clipboard. |
| **15.3** | Fix | Remote desktop: the message that the screen cannot be shown no longer stays after a reconnect, for example after signing in. Clipboard: text copied while the other computer is locked is no longer lost, and it is sent again after a reconnect. |
| **15.2** | Fix | Remote desktop uses **the resolution of your monitor** on the other computer while connected (its own when not supported), and picture quality starts at **medium** instead of low, with text readable at the lowest quality. |
| **15.1** | Fix | Remote desktop can include the **Windows sign-in screen**, lock screen and administrator prompts, also after a restart (optional service, off by default). Fixes updates on Linux and macOS, where 15.0 offered the Windows file: download 15.1 there by hand. |
| **15.0** | Feature | **Remote desktop** between computers on the local network that run Remote Terminal: automatic quality that puts response time first, shared text clipboard, the other computer's files in the sidebar, network search, monitor choice. Allow access with the monitor icon at the top. Experimental builds for Linux and macOS. |
| **14.1** | Fix | **Agent mode** shows every action on the main screen (former hidden commands are typed in a terminal, `cat` / `ls -la` for reading files and folders); reasoning, questions and confirmations stay in the AI Sidebar. |
| **14.0** | Feature | **Keymap** (gear icon, formerly a wrench → *Keymap*): lists the shortcuts and lets you change, clear or restore each one; saved in `config.toml`. |
| **13.1** | Fix | *Reset settings* button in the supporting-programs window (wrench icon): re-creates `config.toml` with the default settings and reopens the app. Servers, passwords, `known_hosts` and AI providers are kept. |
| **13.0** | Feature | Optional **SSH MAC** choice per server, listed from `ssh -Q mac` (limited to the algorithms the app implements). The default is automatic negotiation; a chosen MAC is used with AES-CTR ciphers. |
| **12.1** | Fix | AI Sidebar: *New chat* is now an icon, and the terminal info, chat token count and remaining limit at the top of the panel are removed. Closing a tab or a split pane now asks first (default *Yes*, press Enter). SFTP sidebar: *Name* and *Modified* column headers; click to sort the folder by that column, click again to flip ascending/descending. |
| **12.0** | Feature | **Google Antigravity** in the AI Sidebar: Gemini and the other models of your Google account through the local `agy` CLI, without an API key. New shortcuts: split `Ctrl+Shift+W` / `Ctrl+Shift+E`, close `Ctrl+Shift+Q` (asks before closing a tab); existing default shortcuts move automatically. Fixed stray mouse codes (`35;96;40M…`) appearing when moving the mouse in opencode or the shell. The donor list is always read from GitHub. Shorter README. |
| **11.1** | Minor | UI in Indonesian and English (follows Windows by default, selectable in ⓘ, new `language` setting); English version history and update notes. Information window tabs: Features · Version history · **♥ Donate** (donation link and donor list from `donors.json`). New icon: the prompt `>` ends in a Wi-Fi signal. |
| **11.0** | Feature | Select-to-copy in a plain shell. Clicks pass through to mouse-aware programs. Per-file transfer progress. Information window (ⓘ). Start-up update check with *Update* / *Skip*. Executable is always `RemoteTerminal.exe`. *Auto-allow* checkboxes replaced by agent mode. |
| **10.0** | Feature | AI Sidebar **agent mode**. **AI Companion** inline suggestions (`Alt+\`). |
| **9.0** | Feature | VS Code-like editing: autocomplete, snippets, language picker, format, command palette, word wrap, sticky scroll. |
| **8.4** | Minor | Releases built by GitHub Actions; CI on every push. |
| **8.3** | Minor | New app icon. |
| **8.2** | Minor | Windows Explorer file icons in the sidebar. |
| **8.1** | Minor | Fixed a grey box covering the first tab title. |
| **8.0** | Feature | PDF/Markdown/image viewers. Office editing with auto-upload. First-run winget setup. |
| **7.0** | Feature | OpenAI-compatible AI providers. |
| **6.0** | Feature | Built-in Monaco editor with conflict detection. |
| **5.1** | Minor | AI no longer types into the screen unless asked; background command tool. |
| **5.0** | Feature | AI chat by default with read/change permissions; AI can drive on-screen programs. |
| **4.0** | Feature | AI assistant via Claude Code / Codex. |
| **3.1** | Minor | SSH key documentation. |
| **3.0** | Feature | SSH key login. |
| **2.1** | Minor | Wrapped lines rejoined on copy. |
| **2.0** | Feature | Notifications for copy and file actions. |
| **1.2** | Minor | CRLF multi-line copy; MIT license. |
| **1.1** | Minor | Detailed README. |
| **1.0** | Feature | First release. |
</details>

## Support

Remote Terminal is free and open source (MIT). The app accepts voluntary donations (ⓘ → ♥ Donate). Stars, bug reports and pull requests are welcome too.

## License

[MIT](LICENSE) © 2026 narayaitsolution.
