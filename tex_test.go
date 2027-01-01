package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTexCommandSafe(t *testing.T) {
	programs := map[string]string{"latexmk": "latexmk", "tectonic": "tectonic", "pdflatex": "pdflatex"}
	for _, engine := range []string{"auto", "latexmk-pdf", "latexmk-xe", "latexmk-lua", "tectonic", "pdflatex"} {
		args, selected, err := texCommand(programs, engine, "-paper.tex")
		if err != nil {
			t.Fatal(err)
		}
		if args[len(args)-1] != "./-paper.tex" {
			t.Errorf("unsafe document argument: %v", args)
		}
		flags := strings.Join(args, " ")
		if selected == "tectonic" {
			if !strings.Contains(flags, "--untrusted") {
				t.Error(flags)
			}
		} else if !strings.Contains(flags, "-no-shell-escape") || selected == "latexmk" && !strings.Contains(flags, "-norc") {
			t.Error(flags)
		}
	}
	if _, _, err := texCommand(nil, "auto", "paper.tex"); err == nil || !strings.HasPrefix(err.Error(), "notex:") {
		t.Fatalf("missing engine: %v", err)
	}
}

func TestTexCancellation(t *testing.T) {
	app := NewApp()
	ctx, finish, err := app.tex.register("build:build", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if _, _, err := app.tex.register("build:build", time.Minute); err == nil {
		t.Fatal("duplicate accepted")
	}
	app.CancelTexBuild("build")
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal(ctx.Err())
	}
}

func TestTexOutputTail(t *testing.T) {
	var output texOutput
	output.Write([]byte(strings.Repeat("a", texOutputLimit)))
	output.Write([]byte("end"))
	if len(output.String()) != texOutputLimit || !strings.HasSuffix(output.String(), "end") {
		t.Fatal("invalid output tail")
	}
}

func TestTexProcessTree(t *testing.T) {
	folder := t.TempDir()
	ready := filepath.Join(folder, "ready")
	survived := filepath.Join(folder, "survived")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := []string{executable, "-test.run=^TestTexProcessHelper$", "--", "parent", ready, survived}
	var output texOutput
	done := make(chan error, 1)
	go func() {
		done <- texRun(ctx, &Session{ID: "local"}, localPath(folder), args, &output)
	}()
	timer := time.NewTicker(10 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case err := <-done:
			t.Fatalf("process left before cancellation: %v %s", err, output.String())
		case <-ctx.Done():
			<-done
			t.Fatal("process did not start in time")
		case <-timer.C:
			if _, err := os.Stat(ready); err == nil {
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel: %v", err)
				}
				time.Sleep(1500 * time.Millisecond)
				if _, err := os.Stat(survived); !os.IsNotExist(err) {
					t.Fatalf("child survived: %v", err)
				}
				return
			}
		}
	}
}

func TestTexProcessHelper(t *testing.T) {
	args := os.Args
	if len(args) < 5 || args[len(args)-4] != "--" {
		return
	}
	mode, ready, survived := args[len(args)-3], args[len(args)-2], args[len(args)-1]
	if mode == "child" {
		if err := os.WriteFile(ready, []byte("ready"), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		if err := os.WriteFile(survived, []byte("survived"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestTexProcessHelper$", "--", "child", ready, survived)
	hideWindow(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
