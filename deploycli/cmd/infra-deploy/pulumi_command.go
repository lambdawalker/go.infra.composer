package main

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Pulumi's internal --event-log flag is exposed only with its debug-command switch.
// Apply this to each Pulumi child, including read-only report verification.
func toolCommand(ctx context.Context, args ...string) *exec.Cmd {
	target, _ := ctx.Value(pulumiTargetKey{}).(pulumiTarget)
	if args[0] == "pulumi" {
		args = pulumiConfigArgs(args, target.config)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	credentials := credentialsFrom(ctx)
	switch args[0] {
	case "pulumi":
		if target.backend != "" {
			setCommandEnv(cmd, "PULUMI_BACKEND_URL", target.backend)
		}
		setCommandEnv(cmd, "PULUMI_DEBUG_COMMANDS", "true")
		if credentials.Cloudflare != "" {
			setCommandEnv(cmd, "CLOUDFLARE_API_TOKEN", credentials.Cloudflare)
		}
	case "gh":
		if credentials.GitHub != "" {
			setCommandEnv(cmd, "GH_TOKEN", credentials.GitHub)
		}
	}
	return cmd
}

func setCommandEnv(cmd *exec.Cmd, key, value string) {
	current := cmd.Env
	if current == nil {
		current = os.Environ()
	}
	env := make([]string, 0, len(current)+1)
	for _, item := range current {
		name, _, _ := strings.Cut(item, "=")
		if !strings.EqualFold(name, key) {
			env = append(env, item)
		}
	}
	cmd.Env = append(env, key+"="+value)
}

type pulumiTargetKey struct{}

type pulumiTarget struct {
	backend, config string
}

func withPulumiTarget(ctx context.Context, backend, config string) context.Context {
	return context.WithValue(ctx, pulumiTargetKey{}, pulumiTarget{backend, config})
}

func pulumiConfigArgs(args []string, config string) []string {
	if config == "" || len(args) < 2 {
		return args
	}
	switch args[1] {
	case "config", "preview", "up", "destroy", "refresh":
		// Pulumi's options precede the separator used by config set.
		end := len(args)
		for i, arg := range args[2:] {
			if arg == "--config-file" {
				return args
			}
			if arg == "--" {
				end = i + 2
				break
			}
		}
		return slices.Concat(args[:end], []string{"--config-file", config}, args[end:])
	default:
		return args
	}
}
