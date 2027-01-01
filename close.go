package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// uiReplyLimit is how long the UI may take to react to a close request.
const uiReplyLimit = 3 * time.Second

// closeGuard keeps the window open until the user confirms in the UI.
type closeGuard struct {
	mu        sync.Mutex
	confirmed bool
	askedAt   time.Time // zero when the UI has answered
}

// mayClose is also true when the UI hangs, so that the window can always be closed.
func (g *closeGuard) mayClose(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.confirmed {
		return true
	}
	if g.askedAt.IsZero() {
		g.askedAt = now
		return false
	}
	return now.Sub(g.askedAt) > uiReplyLimit
}

func (g *closeGuard) uiAnswered() {
	g.mu.Lock()
	g.askedAt = time.Time{}
	g.mu.Unlock()
}

func (g *closeGuard) confirm() {
	g.mu.Lock()
	g.confirmed = true
	g.mu.Unlock()
}

// beforeClose lets the UI ask the user; true keeps the app open.
func (a *App) beforeClose(context.Context) bool {
	if a.closing.mayClose(time.Now()) {
		return false
	}
	a.emit("app:closeRequested", nil)
	return true
}

// CloseQuestion returns what the UI asks before the app closes.
func (a *App) CloseQuestion() string {
	a.closing.uiAnswered()
	if runtime.WindowIsMinimised(a.ctx) {
		runtime.WindowUnminimise(a.ctx)
	}
	a.cfgMu.Lock()
	unsaved := a.unsaved
	a.cfgMu.Unlock()
	return closeQuestion(unsaved, a.countLocalEditsAtExit(), a.hasServerSession())
}

// CloseApp closes the app without asking again.
func (a *App) CloseApp() {
	a.closing.confirm()
	runtime.Quit(a.ctx)
}

func closeQuestion(unsaved, external int, connected bool) string {
	parts := []string{L("Tutup Remote Terminal?", "Close Remote Terminal?")}
	if unsaved > 0 {
		parts = append(parts, fmt.Sprintf(L("Ada %d file yang belum disimpan; perubahannya akan dibuang.", "%d file(s) have unsaved changes, which will be discarded."), unsaved))
	}
	if external > 0 {
		parts = append(parts, fmt.Sprintf(L("Ada %d file edit eksternal yang masih terbuka atau belum di-upload. Salinan lokal akan tersedia saat aplikasi dibuka lagi.", "%d external edits are still open or awaiting upload. The local copies will be available when the app opens again."), external))
	}
	if connected {
		parts = append(parts, L("Koneksi ke server akan diputus.", "Server connections will be closed."))
	}
	return strings.Join(parts, "\n\n")
}

func (a *App) hasServerSession() bool {
	a.sessMu.Lock()
	defer a.sessMu.Unlock()
	for id := range a.sessions {
		if id != "local" {
			return true
		}
	}
	return false
}
