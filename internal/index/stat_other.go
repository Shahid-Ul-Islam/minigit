//go:build !unix

package index

import "io/fs"

func platformStat(e *Entry, fi fs.FileInfo) {}

func platformStatMatches(e *Entry, fi fs.FileInfo) bool { return true }
