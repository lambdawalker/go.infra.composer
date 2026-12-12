package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

func retryVaultUnlock(ctx context.Context, pass string, open func(string) error) (string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		err := open(pass)
		if err == nil {
			return pass, nil
		}
		var failure *vaultUnlockError
		ui := wizard(ctx)
		if ui.browser == nil || !errors.As(err, &failure) {
			return "", err
		}
		pass, err = ui.browser.RetryVaultPassphrase(ctx, failure.Error()+". Enter the original local vault password, not the Pulumi stack passphrase. If this file was moved or restored at a different path, restore its original location. You can stop the wizard without changing it.")
		if err != nil {
			return "", err
		}
	}
}

// Check an existing authoritative vault before creating deployment-wide secrets.
// This is strictly read-only: a wrong password must not create a second vault
// encrypted with a different password from the deployment's existing vault.
func verifyExistingDeploymentVault(central, pass string) error {
	current := filepath.Join(central, "credentials.bin")
	if _, err := os.Stat(current); err == nil {
		_, err = readCredentials(current, pass)
		return err
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	paths := []string{filepath.Join(central, "shared", "credentials.bin"), filepath.Join(central, "shared", "vault.bin")}
	entries, err := os.ReadDir(filepath.Join(central, "environments"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			paths = append(paths, filepath.Join(central, "environments", entry.Name(), "vault.bin"), filepath.Join(central, "environments", entry.Name(), "credentials.bin"))
		}
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if filepath.Base(path) == "credentials.bin" {
			_, err := readCredentials(path, pass)
			return err
		}
		if len(data) < vaultHeaderSize || string(data[:4]) != "OCV1" {
			return fmt.Errorf("invalid local vault at %s; existing file preserved", path)
		}
		g, err := vaultCipher(pass, data[4:vaultHeaderSize])
		if err != nil {
			return err
		}
		end := vaultHeaderSize + g.NonceSize()
		if len(data) < end+g.Overhead() {
			return fmt.Errorf("corrupt local vault at %s; existing file preserved", path)
		}
		plain, err := g.Open(nil, data[vaultHeaderSize:end], data[end:], []byte(path))
		clear(plain)
		if err != nil {
			return &vaultUnlockError{path: path, kind: "local"}
		}
		return nil
	}
	return nil
}

// Inspect filenames only, before asking for credentials. A saved vault anywhere
// in this checkout or its supported legacy location means unlock, not reset.
// Errors are not evidence that a vault is absent.
func newBrowserVault(root, legacy string) (bool, error) {
	found := false
	dirs := []string{legacy}
	if root != "" {
		dirs = append(dirs, filepath.Join(root, ".deploy"))
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return false, err
		}
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("cannot determine vault setup through symlink %s", path)
			}
			if !entry.IsDir() && (entry.Name() == "vault.bin" || entry.Name() == "vault.json" || entry.Name() == "credentials.bin") {
				found = true
			}
			return nil
		})
		if err != nil {
			return false, fmt.Errorf("inspect existing vault records: %w", err)
		}
	}
	return !found, nil
}
