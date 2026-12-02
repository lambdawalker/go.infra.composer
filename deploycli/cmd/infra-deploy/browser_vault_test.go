package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNewBrowserVault(t *testing.T) {
	for _, location := range []string{"fresh", ".deploy/environments/dev/vault.bin", ".deploy/environments/qa/credentials.bin", ".deploy/dev/vault.json", "legacy/dev/vault.bin"} {
		t.Run(location, func(t *testing.T) {
			root := t.TempDir()
			legacy := filepath.Join(root, "legacy")
			if location != "fresh" {
				path := filepath.Join(root, location)
				os.MkdirAll(filepath.Dir(path), 0700)
				os.WriteFile(path, []byte("existing encrypted bytes"), 0600)
			}
			create, err := newBrowserVault(root, legacy)
			if err != nil || create != (location == "fresh") {
				t.Fatalf("create=%v err=%v", create, err)
			}
		})
	}
}

func TestDomainSetupValidatesExistingPulumiVaultBeforeCreatingCredentials(t *testing.T) {
	for _, target := range []string{"shared", "environments/dev"} {
		t.Run(target, func(t *testing.T) {
			home, root := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			cli := fixture(t, "email")
			cli.spec.DeploymentRegistry, cli.spec.DeploymentDomain = true, true
			name, _, central, err := cli.projectPaths(t.Context(), root, "test-lion", false)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(central, filepath.FromSlash(target), "vault.bin")
			if err := privateDirectory(filepath.Dir(path)); err != nil {
				t.Fatal(err)
			}
			header := make([]byte, vaultHeaderSize)
			copy(header, "OCV1")
			if _, err := rand.Read(header[4:]); err != nil {
				t.Fatal(err)
			}
			g, err := vaultCipher("original-local-password", header[4:])
			if err != nil {
				t.Fatal(err)
			}
			nonce := make([]byte, g.NonceSize())
			if _, err := rand.Read(nonce); err != nil {
				t.Fatal(err)
			}
			raw := g.Seal(append(header, nonce...), nonce, []byte("pulumi-passphrase"), []byte(path))
			if err := atomicWrite(path, raw); err != nil {
				t.Fatal(err)
			}
			_, err = cli.deploymentDomainSession(t.Context(), root, name, "mistyped-local-password", true, false)
			var failure *vaultUnlockError
			if !errors.As(err, &failure) || failure.path != path {
				t.Fatalf("domain setup accepted an unverified password: %v", err)
			}
			for _, file := range []string{"credentials.bin", "domain.json"} {
				if _, err := os.Stat(filepath.Join(central, file)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("setup wrote data before validating the password", file, err)
				}
			}
			if err := verifyExistingDeploymentVault(central, "original-local-password"); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(raw, after) {
				t.Fatal("password validation modified existing vault", err)
			}
		})
	}
}
