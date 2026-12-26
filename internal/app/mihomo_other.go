//go:build !unix

package app

import "os/exec"

func setMihomoProcessGroup(*exec.Cmd) {}
