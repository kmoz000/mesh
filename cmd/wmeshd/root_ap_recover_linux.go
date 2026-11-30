//go:build linux

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"wantasticmesh/internal/mloap"
)

// rootAPRecover is an explicit, one-shot supervisor for a dedicated private
// mesh AP. It never runs from the default root/leaf daemon startup path.
func rootAPRecover(args []string, mode string) error {
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	specPath := fs.String("spec", "", "root-owned private AP creation receipt")
	guardPath := fs.String("guard", "", "new root-owned private rollback directory")
	duration := fs.Duration("duration", 90*time.Second, "maximum observation time")
	check := fs.Bool("check", false, "read-only owner, peer and fallback check")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || os.Geteuid() != 0 || !filepath.IsAbs(*specPath) || !filepath.IsAbs(*guardPath) {
		return errors.New("mlo-recover requires root, -spec and -guard absolute paths")
	}
	if mode == "mlo-recover-watch" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return mloap.RunEnableWatch(ctx, *specPath, *guardPath)
	}
	if *duration < 15*time.Second || *duration > 180*time.Second {
		return errors.New("duration must be 15s..180s")
	}
	s, err := mloap.ReadRecoverySpec(*specPath)
	if err != nil {
		return err
	}
	r := &mloap.LinuxRecovery{Spec: s, SpecPath: *specPath, GuardDir: *guardPath}
	if err := r.VerifyOwner(); err != nil {
		return fmt.Errorf("AP ownership: %w", err)
	}
	if err := r.VerifyFallback(); err != nil {
		return fmt.Errorf("independent fallback: %w", err)
	}
	if *check {
		if _, err := r.ReadState(); err != nil {
			return err
		}
		fmt.Println("owned_ap_fallback_verified")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	err = mloap.RecoverMember(ctx, r, 250*time.Millisecond)
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("no eligible member fault before deadline")
	}
	if err == nil {
		fmt.Println("owned_mld_members_reset_verified")
	}
	return err
}
