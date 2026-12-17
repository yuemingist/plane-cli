package config

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// CheckDailyFiles checks the same trusted directory as ReadDailyProfiles. It
// neither creates an audit file nor opens its contents for an offline check.
func CheckDailyFiles() error {
	dir, name, err := DailyDirectory()
	if err != nil {
		return err
	}
	s, err := Open(dir, false)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	fd := int(s.dir.Fd())
	var st unix.Stat_t
	unsafe := errors.New("请检查配置目录 0700、配置与审计文件 0600 及其归属和写权限")
	if unix.Fstat(fd, &st) != nil || st.Mode&07777 != 0700 || unix.Access(dir, unix.W_OK) != nil {
		return unsafe
	}
	for _, file := range []string{name, "audit.jsonl"} {
		err = unix.Fstatat(fd, file, &st, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) && file == "audit.jsonl" && file != name {
			continue
		}
		if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
			return unsafe
		}
	}
	return nil
}
