//go:build ap_recovery_fault_inject

package mloap

import "os"

// Only the disposable guest test build contains this process-death hook.
func recoveryAfterDisableHook() { os.Exit(99) }
