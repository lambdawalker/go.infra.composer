package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCredentialStorageAndFormMask(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.bin")
	pass := "fixture vault passphrase"
	tokens := providerCredentials{Cloudflare: "cloudflare-fixture-token", GitHub: "github-fixture-token"}
	if got, err := readCredentials(path, pass); err != nil || got != (providerCredentials{}) {
		t.Fatalf("missing vault: %v", err)
	}
	if err := saveCredentials(path, pass, tokens); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(tokens.Cloudflare)) || bytes.Contains(raw, []byte(tokens.GitHub)) {
		t.Fatal("credential vault contains plaintext")
	}
	if _, err := readCredentials(path, "wrong passphrase"); err == nil {
		t.Fatal("wrong vault passphrase was accepted")
	}
	got, err := readCredentials(path, pass)
	if err != nil || got != tokens {
		t.Fatalf("credential round trip failed: %v", err)
	}
	for _, field := range got.fields() {
		if !field.Saved || field.Value != "" || field.Kind != "password" {
			t.Fatalf("credential field exposed a value or did not offer a saved marker: %s", field.Name)
		}
	}
	values := map[string]string{cloudflareField: "", githubField: "new-token", "region": "us-east-2"}
	got.takeFormValues(values)
	if got.Cloudflare != tokens.Cloudflare || got.GitHub != "new-token" || len(values) != 1 {
		t.Fatal("blank credential did not preserve the old value or credentials remained in ordinary form values")
	}
}

func TestDeploymentCredentialsPreferCurrentVaultWithoutReadingLegacy(t *testing.T) {
	for _, scenario := range []string{"different legacy password", "corrupt legacy", "wrong current password", "legacy only"} {
		t.Run(scenario, func(t *testing.T) {
			central := t.TempDir()
			legacy := filepath.Join(central, "shared")
			if err := privateDirectory(legacy); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(central, "credentials.bin")
			oldPath := filepath.Join(legacy, "credentials.bin")
			current := providerCredentials{Cloudflare: "current-token"}
			old := providerCredentials{Cloudflare: "old-token", GitHub: "retired-token"}
			pass, legacyPass := "current-password", "different-old-password"
			if scenario == "wrong current password" || scenario == "legacy only" {
				legacyPass = pass
			}
			if scenario != "legacy only" {
				if err := saveCredentials(path, pass, current); err != nil {
					t.Fatal(err)
				}
			}
			if err := saveCredentials(oldPath, legacyPass, old); err != nil {
				t.Fatal(err)
			}
			if scenario == "corrupt legacy" {
				if err := os.WriteFile(oldPath, []byte("corrupt"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "wrong current password" {
				// A usable legacy copy must not hide failure to unlock the current vault.
				if err := saveCredentials(path, "other-current-password", current); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(path)
			legacyBefore, _ := os.ReadFile(oldPath)
			got, err := readDeploymentCredentials(central, legacy, pass)
			if scenario == "wrong current password" {
				var failure *vaultUnlockError
				if !errors.As(err, &failure) || failure.path != path || !strings.Contains(err.Error(), path) {
					t.Fatalf("current vault failure was hidden: %v", err)
				}
			} else {
				want := current
				if scenario == "legacy only" {
					want = old
				}
				if err != nil || got != want {
					t.Fatalf("credentials=%+v err=%v", got, err)
				}
			}
			after, _ := os.ReadFile(path)
			legacyAfter, _ := os.ReadFile(oldPath)
			if !bytes.Equal(before, after) || !bytes.Equal(legacyBefore, legacyAfter) {
				t.Fatal("opening vaults changed existing files")
			}
		})
	}
}

func TestCopiedCredentialVaultFailsWithoutOverwritingEitherFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.bin")
	moved := filepath.Join(t.TempDir(), "credentials.bin")
	if err := saveCredentials(path, "original-password", providerCredentials{Cloudflare: "private-token"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(moved, raw, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = readCredentials(moved, "original-password")
	var failure *vaultUnlockError
	if !errors.As(err, &failure) || failure.path != moved || strings.Contains(err.Error(), "original-password") || strings.Contains(err.Error(), "private-token") {
		t.Fatalf("missing safe path diagnostic: %v", err)
	}
	for _, file := range []string{path, moved} {
		after, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(raw, after) {
			t.Fatal("vault modified on failure", err)
		}
	}
	if _, err := readCredentials(path, "original-password"); err != nil {
		t.Fatal("original vault no longer opens", err)
	}
}

func TestProviderCredentialMarkersTrackOnlyVaultValues(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "environment-only-token")
	form := deploymentForm{vaultCredentials: providerCredentials{GitHub: "saved-token"}}
	form.credentials = form.vaultCredentials
	if !form.credentials.configured(cloudflareField) {
		t.Fatal("environment token was not available for deployment")
	}
	form.credentials.takeFormValues(map[string]string{cloudflareField: "unsaved-replacement"})
	for _, field := range form.acceptedFields(nil) {
		if field.Name == cloudflareField && field.Saved {
			t.Fatal("environment or draft value was presented as saved")
		}
		if field.Name == githubField && (!field.Saved || field.Value != "") {
			t.Fatal("vault value did not get a marker or was exposed")
		}
	}
}

func TestProviderCredentialsAreScopedToTheirCommands(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	ctx := context.WithValue(context.Background(), credentialsKey{}, providerCredentials{Cloudflare: "cloudflare-fixture", GitHub: "github-fixture"})
	for _, tc := range []struct{ tool, want, excluded string }{
		{"pulumi", "CLOUDFLARE_API_TOKEN=cloudflare-fixture", "GH_TOKEN=github-fixture"},
		{"gh", "GH_TOKEN=github-fixture", "CLOUDFLARE_API_TOKEN=cloudflare-fixture"},
		{"aws", "", "CLOUDFLARE_API_TOKEN=cloudflare-fixture"},
		{"aws", "", "GH_TOKEN=github-fixture"},
	} {
		env := toolCommand(ctx, tc.tool, "version").Environ()
		if tc.want != "" && !slices.Contains(env, tc.want) {
			t.Fatalf("%s command did not receive its credential", tc.tool)
		}
		if slices.Contains(env, tc.excluded) {
			t.Fatalf("%s command received an unrelated credential", tc.tool)
		}
	}
}
