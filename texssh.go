package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The watcher sees EOF even when the SSH connection vanishes.
const texRemoteSupervisor = `exec 3<&0
if command -v setsid >/dev/null 2>&1; then
    setsid sh -c "$1" </dev/null 3<&- &
elif command -v perl >/dev/null 2>&1; then
    perl -MPOSIX=setsid -e 'defined(setsid()) or die "$!"; exec "sh", "-c", $ARGV[0] or die "$!"' "$1" </dev/null 3<&- &
else
    printf '%s\n' "$2" >&2
    exit 125
fi
child=$!
(
    IFS= read -r request <&3
    kill -TERM "-$child" 2>/dev/null || kill -TERM "$child" 2>/dev/null
    sleep 1
    kill -KILL "-$child" 2>/dev/null || kill -KILL "$child" 2>/dev/null
) &
watcher=$!
wait "$child"
status=$?
if kill -0 "-$child" 2>/dev/null; then
    kill -TERM "-$child" 2>/dev/null
    sleep 1
    kill -KILL "-$child" 2>/dev/null
fi
kill "$watcher" 2>/dev/null
wait "$watcher" 2>/dev/null
exit "$status"`

func texSSHSession(ctx context.Context, s *Session) (*ssh.Session, error) {
	s.mu.Lock()
	client, state := s.client, s.state
	s.mu.Unlock()
	if client == nil || state != stateConnected {
		return nil, errors.New(L("tidak terhubung", "not connected"))
	}
	type opened struct {
		session *ssh.Session
		err     error
	}
	ready := make(chan opened)
	go func() {
		session, err := client.NewSession()
		select {
		case ready <- opened{session, err}:
		case <-ctx.Done():
			if session != nil {
				session.Close()
			}
		}
	}()
	select {
	case value := <-ready:
		return value.session, value.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func texSFTP(ctx context.Context, s *Session) (*sftp.Client, func(), error) {
	session, err := texSSHSession(ctx, s)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { session.Close() })
	closeSession := func() {
		stop()
		session.Close()
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		closeSession()
		return nil, nil, err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		closeSession()
		return nil, nil, err
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		closeSession()
		return nil, nil, err
	}
	client, err := sftp.NewClientPipe(stdout, stdin)
	if err != nil {
		closeSession()
		return nil, nil, err
	}
	closeClient := sync.OnceFunc(func() {
		closeSession()
		client.Close()
	})
	return client, closeClient, nil
}

func texSSH(ctx context.Context, s *Session, command string, output *texOutput, grouped bool) error {
	session, err := texSSHSession(ctx, s)
	if err != nil {
		return err
	}
	defer session.Close()
	session.Stdout, session.Stderr = output, output
	stdin, err := session.StdinPipe()
	if err != nil {
		return err
	}
	if grouped {
		reason := L("server memerlukan setsid atau Perl untuk membatalkan TeX", "server needs setsid or Perl for TeX cancellation")
		command = "sh -c " + shellQuote(texRemoteSupervisor) + " sh " + shellQuote(command) + " " + shellQuote(reason)
	}
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		stdin.Close()
	}
	if grouped {
		timer := time.NewTimer(4 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		}
	}
	return ctx.Err()
}
