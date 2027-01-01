package main

// Who may have written what a command of an operator believes (record 0051): the settings file, the recovery key files and the
// directory of the erasure list are the machine's administrator's, and no other account's.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// trustedOwner is the uid that must own them: root. A test replaces it.
var trustedOwner uint32

// readUIDMap gives the map of user ids of the namespace the process runs in; a test replaces it.
var readUIDMap = func() ([]byte, error) { return os.ReadFile("/proc/self/uid_map") }

// checkSurroundings refuses to start where root's files, or the authorities of a TLS connection, would not be what they seem: in a
// user namespace a person's own files can count as root's, and two variables give Go another list of authorities than the system's.
// A proxy (HTTPS_PROXY) is taken: it carries TLS and cannot answer in a service's place.
func checkSurroundings() error {
	m, err := readUIDMap()
	if err != nil {
		return errors.New("/proc/self/uid_map cannot be read, so it is not known whether root's files are root's: the command does not start")
	}
	if !slices.Equal(strings.Fields(string(m)), []string{"0", "0", "4294967295"}) {
		return errors.New("the command is in a user namespace (/proc/self/uid_map is not the identity map), where a person's own " +
			"files can count as root's: run it outside one")
	}
	for _, v := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if os.Getenv(v) != "" {
			return fmt.Errorf("%s is set: an operator's command takes the system's list of authorities alone; unset it for this "+
				"command (env -u %s audit-seal ...)", v, v)
		}
	}
	return nil
}

// checkTrusted refuses a file or a directory, by its open descriptor, that another account than the administrator's may write.
func checkTrusted(f *os.File, what string, dir bool) error {
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%s cannot be examined: %w", what, errors.Unwrap(err))
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	switch {
	case dir && !st.IsDir():
		return fmt.Errorf("%s is not a directory", what)
	case !dir && !st.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file", what)
	case !ok || sys.Uid != trustedOwner:
		return fmt.Errorf("%s is not owned by root: the machine's administrator installs it", what)
	case st.Mode().Perm()&0o022 != 0:
		return fmt.Errorf("%s may be written by its group or by others", what)
	}
	return nil
}

// openAt opens a name below an open directory without following a link.
func openAt(dir *os.File, name, path string) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return nil, errors.New("is a link")
		}
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// openDirectory opens a directory that is the administrator's; a link in its place is refused.
func openDirectory(path, what string) (*os.File, error) {
	d, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0) //nolint:gosec // the settings name it
	if err != nil {
		return nil, fmt.Errorf("%s cannot be opened as a directory: %w", what, errors.Unwrap(err))
	}
	if err := checkTrusted(d, what, true); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

// openTrusted opens a file that is the administrator's, in a directory that is. member says which setting names it, and no error
// holds anything of its content. What the caller reads is what was checked: the descriptor.
func openTrusted(member, path string) (*os.File, error) {
	dir, err := openDirectory(filepath.Dir(path), member+": the directory of "+path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	f, err := openAt(dir, filepath.Base(path), path)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", member, path, err)
	}
	if err := checkTrusted(f, member+": "+path, false); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// readTrusted reads a file that is the administrator's, at most limit bytes of it.
func readTrusted(member, path string, limit int64) ([]byte, error) {
	f, err := openTrusted(member, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %s cannot be read", member, path)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: %s is longer than %d bytes", member, path, limit)
	}
	return data, nil
}

// erasureFile is the document of the erased tenants in a config directory.
const erasureFile = "audit-erasure.json"

// checkConfigDir refuses a config directory, or the erasure list in it, that another account than the administrator's may write,
// and the same for the directory that holds the config directory. A list that is not there is the loader's to refuse.
func checkConfigDir(path string) error {
	const member = "config_dir"
	clean, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("%s: %w", member, err)
	}
	holder, err := openDirectory(filepath.Dir(clean), member+": the directory of "+path)
	if err != nil {
		return err
	}
	_ = holder.Close()
	dir, err := openDirectory(clean, member+": "+path)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	f, err := openAt(dir, erasureFile, filepath.Join(clean, erasureFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %s: %w", member, erasureFile, err)
	}
	defer func() { _ = f.Close() }()
	return checkTrusted(f, member+": "+erasureFile, false)
}
