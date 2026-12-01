//go:build !windows && !darwin

package wizardweb

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenDeploymentFolderUsesLocalFileManager(t *testing.T) {
	bin := t.TempDir()
	target := filepath.Join(t.TempDir(), "local reports")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(bin, "opened")
	t.Setenv("PATH", bin)
	t.Setenv("DISPLAY", ":1")
	t.Setenv("FOLDER_TEST_LOG", log)
	if err := os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\nprintf '%s' \"$1\" > \"$FOLDER_TEST_LOG\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	s := newSession("test", func() {})
	s.ConfigureEnvironments("dev", nil, false, nil)
	s.SetDeploymentDirectories([]DeploymentDirectory{{ID: "reports", Path: target}})
	result := request(s.handler(testHost, "secret"), http.MethodPost, "/api/deployment-directories/open",
		testHost, "http://"+testHost, "secret", `{"id":"reports","environment":"dev"}`)
	opened, err := os.ReadFile(log)
	if result.Code != http.StatusNoContent || err != nil || string(opened) != target {
		t.Fatalf("status=%d, opened=%q, err=%v", result.Code, opened, err)
	}
}

func TestDesktopAvailable(t *testing.T) {
	for _, tc := range []struct {
		name, display, wayland, ssh string
		opener, want                bool
	}{
		{name: "headless", opener: true},
		{name: "X11", display: ":1", opener: true, want: true},
		{name: "Wayland", wayland: "wayland-0", opener: true, want: true},
		{name: "SSH with forwarded X11", display: "localhost:10.0", ssh: "remote", opener: true},
		{name: "no opener", display: ":0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			t.Setenv("DISPLAY", tc.display)
			t.Setenv("WAYLAND_DISPLAY", tc.wayland)
			t.Setenv("SSH_CONNECTION", tc.ssh)
			t.Setenv("SSH_CLIENT", "")
			t.Setenv("SSH_TTY", "")
			if tc.opener {
				if err := os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if got := DesktopAvailable(t.Context()); got != tc.want {
				t.Fatalf("DesktopAvailable() = %v, want %v", got, tc.want)
			}
		})
	}
}
