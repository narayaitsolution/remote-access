package main

import (
	"slices"
	"testing"
)

func TestUsableMACs(t *testing.T) {
	got := usableMACs("hmac-sha1\r\nhmac-md5\r\nhmac-sha2-256\r\numac-64@openssh.com\r\n")
	if want := []string{"hmac-sha1", "hmac-sha2-256"}; !slices.Equal(got, want) {
		t.Fatalf("usableMACs = %v, want %v", got, want)
	}
	if got := usableMACs(""); !slices.Equal(got, libraryMACs()) {
		t.Fatalf("without ssh: %v", got)
	}
}

// Every offered MAC must really connect, and a server without it must refuse.
func TestProfileMAC(t *testing.T) {
	fs := newFakeServer(t)
	a, p := testApp(t, fs)
	for _, mac := range libraryMACs() {
		fs.mu.Lock()
		fs.cfg.MACs = []string{mac}
		fs.mu.Unlock()
		p.MAC = mac
		s := newSession(a, p, "secret", 80, 24)
		if err := s.connect(startScript("", "")); err != nil {
			t.Fatalf("%s: %v", mac, err)
		}
		s.close()
	}
	fs.mu.Lock()
	fs.cfg.MACs = []string{"hmac-sha2-256"}
	fs.mu.Unlock()
	p.MAC = "hmac-sha2-512"
	if err := newSession(a, p, "secret", 80, 24).connect(startScript("", "")); err == nil {
		t.Fatal("connected although the server does not offer the chosen MAC")
	}
}

func TestSaveProfileMAC(t *testing.T) {
	a, _ := testApp(t, newFakeServer(t))
	in := ProfileInput{Host: "h", User: "u", MAC: "hmac-sha2-512"}
	v, err := a.SaveProfile(in)
	if err != nil || v.MAC != "hmac-sha2-512" {
		t.Fatalf("save: %+v %v", v, err)
	}
	cfg, err := loadConfig(a.cfgPath)
	if err != nil || cfg.Profiles[len(cfg.Profiles)-1].MAC != "hmac-sha2-512" {
		t.Fatalf("reload: %v", err)
	}
	in.MAC = "hmac-md5"
	if _, err := a.SaveProfile(in); err == nil {
		t.Fatal("unsupported MAC accepted")
	}
}
