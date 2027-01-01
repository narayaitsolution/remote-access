package main

import (
	"strings"
	"testing"
	"time"
)

func TestCloseQuestion(t *testing.T) {
	plain := closeQuestion(0, 0, false)
	if plain == "" || strings.Contains(plain, "\n") {
		t.Fatalf("plain question = %q", plain)
	}
	full := closeQuestion(2, 3, true)
	if got := strings.Count(full, "\n\n"); got != 3 {
		t.Fatalf("full question has %d notes: %q", got, full)
	}
	if !strings.Contains(full, "2") || !strings.Contains(full, "3") {
		t.Fatalf("counts are missing: %q", full)
	}
}

func TestCloseGuard(t *testing.T) {
	now := time.Now()
	var guard closeGuard
	if guard.mayClose(now) || guard.mayClose(now.Add(time.Second)) {
		t.Fatal("closed without confirmation")
	}
	if !guard.mayClose(now.Add(uiReplyLimit + time.Second)) {
		t.Fatal("a hanging UI keeps the window open")
	}
	guard.uiAnswered()
	if guard.mayClose(now.Add(time.Hour)) {
		t.Fatal("closed while the question is shown")
	}
	guard.confirm()
	if !guard.mayClose(now.Add(time.Hour)) {
		t.Fatal("stayed open after confirmation")
	}
}
