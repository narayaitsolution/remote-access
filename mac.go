package main

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// libraryMACs are the MAC algorithms the built-in SSH client implements.
func libraryMACs() []string {
	return append(ssh.SupportedAlgorithms().MACs, ssh.InsecureAlgorithms().MACs...)
}

// usableMACs keeps the names in the output of "ssh -Q mac" that the built-in
// SSH client implements, in the order given. Without such output (no OpenSSH
// on this computer) it returns everything the client implements.
func usableMACs(query string) []string {
	lib := libraryMACs()
	var out []string
	for _, m := range strings.Fields(query) {
		if slices.Contains(lib, m) && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return lib
	}
	return out
}

// ListMACs returns the MAC algorithms that can be chosen for a server.
func (a *App) ListMACs() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-Q", "mac")
	hideWindow(cmd)
	out, _ := cmd.Output()
	return usableMACs(string(out))
}

// applyMAC restricts the connection to the profile's MAC, if it has one. The
// AES-GCM and ChaCha20 ciphers carry their own integrity check and ignore the
// MAC, so only CTR ciphers are offered then.
func applyMAC(cfg *ssh.ClientConfig, mac string) {
	if mac == "" {
		return
	}
	cfg.MACs = []string{mac}
	cfg.Ciphers = []string{ssh.CipherAES128CTR, ssh.CipherAES192CTR, ssh.CipherAES256CTR}
}
