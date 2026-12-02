//go:build unix

package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	signalSettle = 500 * time.Millisecond
	// lateFailureTimeout covers the shutdown timeouts of the pages and of the
	// loopback behind them.
	lateFailureTimeout = 40 * time.Second
)

// uiProcess is this test binary serving the pages as tsipam.
type uiProcess struct {
	command *exec.Cmd
	stdout  *bufio.Reader
	stderr  *bytes.Buffer
	address *url.URL
}

// startUIProcess returns once the process has printed its address.
func startUIProcess(t *testing.T, dir string) uiProcess {
	t.Helper()
	return startUICommand(t, cliCommand(t, nil, "ui", "--registry-dir", dir))
}

// startUICommand is startUIProcess for a command the caller has prepared.
func startUICommand(t *testing.T, command *exec.Cmd) uiProcess {
	t.Helper()
	process := uiProcess{command: command, stderr: &bytes.Buffer{}}
	if process.command.Stderr == nil {
		process.command.Stderr = process.stderr
	}
	stdout, err := process.command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = process.command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.command.Process.Kill() })
	process.stdout = bufio.NewReader(stdout)
	line, err := process.stdout.ReadString('\n')
	if err != nil || !strings.Contains(line, "http://tsipam-") {
		t.Fatalf("first line = %q, %v; stderr: %s", line, err, process.stderr)
	}
	process.address = addressIn(t, line)
	return process
}

// wait returns how the process ended.
func (p uiProcess) wait(t *testing.T) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, _ = io.Copy(io.Discard, p.stdout)
		done <- p.command.Wait()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(uiTimeout):
		t.Fatalf("ui outlived the signal; stderr: %s", p.stderr)
		return nil
	}
}

// Only a real process shows what a signal does, so these run this test binary as
// tsipam.
func TestUIEndsCleanlyOnASignal(t *testing.T) {
	t.Parallel()
	for name, signal := range map[string]os.Signal{
		"interrupt": os.Interrupt, "terminate": syscall.SIGTERM, "hangup": syscall.SIGHUP,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := uiDirectory(t)
			process := startUIProcess(t, dir)
			if err := process.command.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			if err := process.wait(t); err != nil || process.stderr.Len() != 0 {
				t.Errorf("exit = %v, stderr = %q; want success", err, process.stderr)
			}
			if files := directoryFiles(t, dir); len(files) != 1 {
				t.Errorf("the directory holds %d files, want the registry alone: %v", len(files), files)
			}
		})
	}
}

// closedPipe is the writing end of a pipe whose reader has gone.
func closedPipe(t *testing.T) *os.File {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = read.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = write.Close() })
	return write
}

func assertEmptyDirectory(t *testing.T, dir string) {
	t.Helper()
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 0 {
		t.Errorf("the run left %v, %v", left, err)
	}
}

// A reader that goes away, such as a pager or tee, must not kill the run before
// it has cleaned up.
func TestUISurvivesALogReaderThatLeaves(t *testing.T) {
	t.Parallel()
	temp := t.TempDir()
	command := cliCommand(t, map[string]string{"TMPDIR": temp},
		"ui", "--verbose", "--registry-dir", uiDirectory(t))
	command.Stderr = closedPipe(t)
	process := startUICommand(t, command)
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := process.wait(t); err != nil {
		t.Errorf("exit = %v, want success", err)
	}
	assertEmptyDirectory(t, temp)
}

func TestUIReportsAClosedStdout(t *testing.T) {
	t.Parallel()
	temp := t.TempDir()
	command := cliCommand(t, map[string]string{"TMPDIR": temp}, "ui", "--registry-dir", uiDirectory(t))
	var stderr bytes.Buffer
	command.Stdout, command.Stderr = closedPipe(t), &stderr
	err := command.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != exitUsage {
		t.Fatalf("exit = %v, want %d; stderr: %s", err, exitUsage, stderr.String())
	}
	if failure := decodeFailure(t, stderr.String()); failure.ErrorCode != codeOutputFailed {
		t.Errorf("failure = %+v", failure)
	}
	assertEmptyDirectory(t, temp)
}

// nohup starts a command with the hangup ignored, and it must stay ignored.
func TestUIOutlivesAnIgnoredHangup(t *testing.T) {
	t.Parallel()
	command := cliCommand(t, nil, "ui", "--registry-dir", uiDirectory(t))
	command.Args = append([]string{"sh", "-c", `trap '' HUP; exec "$@"`, "sh", command.Path}, command.Args[1:]...)
	command.Path = "/bin/sh"
	process := startUICommand(t, command)
	if err := command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	// Nothing reports that an ignored signal arrived, so give it time to act.
	time.Sleep(signalSettle)
	browser := &uiRun{t: t, address: process.address, browser: newBrowser(t)}
	if status, _ := browser.open(""); status != http.StatusOK {
		t.Errorf("status = %d after the hangup", status)
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := process.wait(t); err != nil {
		t.Errorf("exit = %v, stderr = %q; want success", err, process.stderr)
	}
}

// A page read that hangs, here on a registry replaced by a pipe nobody writes,
// outlasts the shutdown, so the run fails after it printed its address. The
// result stays on stdout.
func TestUIFailureAfterItsAddressKeepsTheResult(t *testing.T) {
	t.Parallel()
	dir := uiDirectory(t)
	run := startUI(t, nil, "--registry-dir", dir)
	run.open("")
	registryPath := filepath.Join(dir, localTailnet+".ipam.hujson")
	if err := os.Remove(registryPath); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(registryPath, 0o600); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(
		t.Context(), http.MethodGet, "http://"+run.address.Host+"/ui/local/reservations", nil)
	if err != nil {
		t.Fatal(err)
	}
	// This client never gives up, which would end the read before the shutdown
	// does.
	patient := &http.Client{Jar: run.browser.Jar, Transport: run.browser.Transport}
	go func() {
		if response, requestErr := patient.Do(request); requestErr == nil {
			_ = response.Body.Close()
		}
	}()
	// Opening the pipe to write succeeds once the page read is waiting on it.
	var writer *os.File
	for deadline := time.Now().Add(uiTimeout); writer == nil; time.Sleep(retryInterval) {
		writer, err = os.OpenFile(registryPath, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil && time.Now().After(deadline) {
			t.Fatalf("no page read the registry: %v", err)
		}
	}
	// Releasing the writer lets the abandoned read end.
	t.Cleanup(func() { _ = writer.Close() })
	// The error boundary reads the registry again to redact its report, so the
	// file returns while the page's read of the pipe stays stuck.
	if err = os.Remove(registryPath); err != nil {
		t.Fatal(err)
	}
	writeAggregateRegistry(t, dir, localTailnet, uiRegistry)
	run.stop()
	var code int
	select {
	case code = <-run.done:
	case <-time.After(lateFailureTimeout):
		t.Fatalf("ui never ended; stderr: %s", run.stderr)
	}
	failure := decodeFailure(t, run.stderr.String())
	if code != exitUsage || failure.ErrorCode != codeCommandFailed {
		t.Errorf("exit = %d, failure = %+v", code, failure)
	}
	if _, err = decodeDocument([]byte(run.stdout.String())); err != nil {
		t.Errorf("stdout = %q: %v", run.stdout, err)
	}
	run.assertSecretOnlyOnStdout()
}
