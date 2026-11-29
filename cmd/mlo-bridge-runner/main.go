package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// This small router-local helper gives every verifier and bridge command its
// own process group. On timeout, and after normal exit, it kills that group
// so a probe's child cannot continue after the guard proceeds.
func run(timeout time.Duration, name string, args ...string) error {
	if timeout <= 0 || timeout > 3*time.Second || name == "" {
		return errors.New("invalid runner request")
	}
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = processGroupAttrs()
	cmd.Stdin = nil
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return err
	case <-time.After(timeout):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return errors.New("command timed out")
	}
}

func main() {
	if len(os.Args) < 3 {
		os.Exit(2)
	}
	ms, err := strconv.Atoi(os.Args[1])
	if err != nil || ms < 1 || ms > 3000 {
		os.Exit(2)
	}
	if err := run(time.Duration(ms)*time.Millisecond, os.Args[2], os.Args[3:]...); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
