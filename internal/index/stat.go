package index

import (
	"io/fs"

	"minigit/internal/object"
)

// ModeFromFileInfo returns the index mode for a file: 120000 for symlinks,
// 100755 if any execute bit is set, else 100644.
func ModeFromFileInfo(fi fs.FileInfo) object.Mode {
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return object.ModeSymlink
	case fi.Mode()&0o111 != 0:
		return object.ModeExec
	}
	return object.ModeFile
}

// SetStat fills e's cached stat data from fi.
func (e *Entry) SetStat(fi fs.FileInfo) {
	mt := fi.ModTime()
	e.MTimeSec, e.MTimeNsec = uint32(mt.Unix()), uint32(mt.Nanosecond())
	e.CTimeSec, e.CTimeNsec = e.MTimeSec, e.MTimeNsec
	e.Size = uint32(fi.Size())
	e.Mode = ModeFromFileInfo(fi)
	platformStat(e, fi)
}

// StatMatches reports whether fi agrees with the stat data cached in e,
// meaning the file is unchanged unless it was modified within the same
// timestamp granularity (see IsRacy).
func (e *Entry) StatMatches(fi fs.FileInfo) bool {
	mt := fi.ModTime()
	if e.MTimeSec != uint32(mt.Unix()) || e.MTimeNsec != uint32(mt.Nanosecond()) {
		return false
	}
	if e.Size != uint32(fi.Size()) || e.Mode != ModeFromFileInfo(fi) {
		return false
	}
	return platformStatMatches(e, fi)
}

// IsRacy reports whether e's file was modified at or after the time the
// index was written (indexSec/indexNsec), in which case its stat data
// cannot prove it is unchanged and the content must be compared.
func (e *Entry) IsRacy(indexSec, indexNsec uint32) bool {
	return e.MTimeSec > indexSec || (e.MTimeSec == indexSec && e.MTimeNsec >= indexNsec)
}
