//go:build unix

package index

import (
	"io/fs"
	"syscall"
)

func platformStat(e *Entry, fi fs.FileInfo) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	cs, cn := ctime(st)
	e.CTimeSec, e.CTimeNsec = uint32(cs), uint32(cn)
	e.Dev, e.Ino = uint32(st.Dev), uint32(st.Ino)
	e.UID, e.GID = st.Uid, st.Gid
}

func platformStatMatches(e *Entry, fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	cs, cn := ctime(st)
	return e.CTimeSec == uint32(cs) && e.CTimeNsec == uint32(cn) &&
		e.Ino == uint32(st.Ino) && e.UID == st.Uid && e.GID == st.Gid
}
