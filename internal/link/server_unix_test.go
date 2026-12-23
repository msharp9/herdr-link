//go:build !windows

package link

import (
	"bufio"
	"errors"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHangUpEndsEverythingTheCommandStarted(t *testing.T) {
	t.Parallel()
	client := sshClient(t)
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	stdout, _ := session.StdoutPipe()
	if err := session.Start("sleep 4242 & echo $!; wait"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(child, syscall.SIGKILL)
	t.Errorf("process %d the command started kept running after the caller hung up", child)
}

func TestRequestsDuringACommandAreRefused(t *testing.T) {
	t.Parallel()
	session, err := sshClient(t).NewSession()
	if err != nil {
		t.Fatal(err)
	}
	stdout, _ := session.StdoutPipe()
	if err := session.Start("echo started; sleep 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := session.Setenv("LANG", "C"); err == nil {
		t.Error("a request during the command was accepted")
	}
	if err := session.Wait(); err != nil {
		t.Errorf("the command was disturbed: %v", err)
	}
}
