//go:build !windows

package wizardweb

import (
	"context"
	"os/exec"
)

func openNativeDirectory(ctx context.Context, path string) error {
	args := browserCommand(path)
	return exec.CommandContext(ctx, args[0], args[1:]...).Run()
}
