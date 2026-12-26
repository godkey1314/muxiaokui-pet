//go:build !windows

package modelmgr

import "os"

func markFileSparse(_ *os.File) {}
