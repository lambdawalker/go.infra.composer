package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func portHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir, err := wizardPortDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "index.yaml")
}

func launchPort(t *testing.T, repo string, opts portOptions) int {
	t.Helper()
	socket, err := wizardListener(t.Context(), repo, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	addr := socket.Addr().(*net.TCPAddr)
	if addr.IP.String() != "127.0.0.1" {
		t.Fatal(addr)
	}
	return addr.Port
}

func TestWizardPortsPersistWhileOffline(t *testing.T) {
	path := portHome(t)
	first := launchPort(t, "Owner/One", portOptions{})
	second := launchPort(t, "owner/two", portOptions{})
	if first == second || launchPort(t, "owner/one", portOptions{}) != first {
		t.Fatal(first, second)
	}
	for _, opts := range []portOptions{{temporary: first}, {reserve: first}} {
		if s, err := wizardListener(t.Context(), "owner/two", opts); err == nil {
			s.Close()
			t.Fatal("offline reservation stolen")
		}
	}
	busy, err := bindWizard(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	other := launchPort(t, "owner/one", portOptions{})
	if other == first || other == second {
		t.Fatal(other)
	}
	if _, err := wizardListener(t.Context(), "owner/one", portOptions{release: true}); err == nil {
		t.Fatal("released busy port")
	}
	busy.Close()
	if launchPort(t, "owner/one", portOptions{temporary: other}) != other || launchPort(t, "owner/one", portOptions{}) != first {
		t.Fatal("temporary port persisted")
	}
	if launchPort(t, "owner/one", portOptions{reserve: other}) != other || launchPort(t, "owner/one", portOptions{}) != other {
		t.Fatal("reassignment lost")
	}
	if _, err := wizardListener(t.Context(), "owner/one", portOptions{release: true}); err != nil {
		t.Fatal(err)
	}
	index, err := readPortRegistry(path)
	if err != nil || len(index.Repositories) != 1 || index.Repositories["owner/two"] != second {
		t.Fatal(index, err)
	}
}

func TestWizardPortRangeAndInvalidRegistry(t *testing.T) {
	path := portHome(t)
	socket, err := bindWizard(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	port := socket.Addr().(*net.TCPAddr).Port
	index := portRegistry{1, port, port, map[string]int{}}
	if err := index.save(path); err != nil {
		t.Fatal(err)
	}
	if s, err := wizardListener(t.Context(), "owner/one", portOptions{}); err == nil {
		s.Close()
		t.Fatal("ignored exhausted range")
	}
	socket.Close()
	if launchPort(t, "owner/one", portOptions{}) != port {
		t.Fatal("ignored range")
	}
	for _, data := range []string{"[", "version: 2", "version: 1\nfirstPort: 18400\nlastPort: 18999\nrepositories: {a/b: 18400, c/d: 18400}"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if s, err := wizardListener(t.Context(), "owner/one", portOptions{}); err == nil {
			s.Close()
			t.Fatal("accepted invalid registry")
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != data {
			t.Fatal("changed invalid registry")
		}
	}
}

func TestConcurrentWizardReservations(t *testing.T) {
	path := portHome(t)
	const n = 8
	done := make(chan error, n)
	for i := range n {
		go func() {
			s, err := wizardListener(t.Context(), fmt.Sprintf("owner/app%d", i), portOptions{})
			if err == nil {
				err = s.Close()
			}
			done <- err
		}()
	}
	for range n {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	index, err := readPortRegistry(path)
	if err != nil || len(index.Repositories) != n {
		t.Fatal(index, err)
	}
}

func TestWizardReopenScopedToCheckout(t *testing.T) {
	portHome(t)
	path, release, err := claimWizard("a", "owner/name")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	other, closeOther, err := claimWizard("b", "owner/name")
	if err != nil || other == "" {
		t.Fatal("other checkout reused session", err)
	}
	defer closeOther()
	if second, _, err := claimWizard("a", "owner/name"); err != nil || second != "" {
		t.Fatal("did not reuse session", err)
	}
	if b, err := os.ReadFile(path); err != nil || len(b) != 0 {
		t.Fatal("expected empty reopen request", err)
	}
}

func TestWizardPortFlags(t *testing.T) {
	portHome(t)
	t.Setenv("CI", "")
	cli := fixture(t, "email")
	for _, args := range [][]string{{"--port", "18400"}, {"--server", "--port", "0"}, {"--server", "--reserve-port", "65536"}, {"--server", "--wizard-port", "18400", "--reserve-port", "18401"}, {"--release-port", "--server"}} {
		if err := cli.runWizard(t.Context(), args, false); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	launchPort(t, cli.spec.Repository, portOptions{})
	if err := cli.runWizard(t.Context(), []string{"--release-port"}, false); err != nil {
		t.Fatal(err)
	}
}
