package main

import (
	"errors"
	"fmt"
	"os"
)

func operationLock(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(e, os.ErrExist) {
		return nil, fmt.Errorf("deployment lock exists at %s; verify the previous Composer and Pulumi processes have stopped before removing it: %w", path, os.ErrExist)
	}
	if e != nil {
		return nil, fmt.Errorf("cannot acquire deployment lock: %w", e)
	}
	if _, e = fmt.Fprintf(f, "pid=%d\n", os.Getpid()); e != nil {
		f.Close()
		os.Remove(path)
		return nil, e
	}
	if e = f.Close(); e != nil {
		os.Remove(path)
		return nil, e
	}
	return func() { _ = os.Remove(path) }, nil
}
