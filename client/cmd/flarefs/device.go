package main

import (
	"context"
	"fmt"

	"github.com/andrewheberle/flarefs/client/internal/device"
)

// machineDevice returns the ID of this user's Device on this machine, which
// a sign-in is tied to, making it the first time. It's the same whatever
// cache folder a mount uses (ADR 0024).
func machineDevice(ctx context.Context, env environment) (string, error) {
	dir, err := env.stateDir()
	if err != nil {
		return "", fmt.Errorf("finding the folder for the device ID: %w", err)
	}
	// Temporary: earlier versions kept the ID in the cache folder. The
	// default one's is carried over, so its caches still open and its
	// sign-ins still work (#597).
	old, err := resolveCacheDir("", env)
	if err != nil {
		old = ""
	}
	// device.ID's errors say what it was doing.
	return device.ID(ctx, dir, old)
}
