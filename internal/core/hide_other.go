//go:build !windows

package core

import "os/exec"

func hide(cmd *exec.Cmd)                    {}
func contain(cmd *exec.Cmd) (func(), error) { return func() {}, nil }
