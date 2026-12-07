package ui

import "golang.org/x/sys/unix"

// GetTermios reads the current termios settings for fd.
func GetTermios(fd int) (*unix.Termios, error) {
	return unix.IoctlGetTermios(fd, ioctlReadTermios)
}

// EnterCBreakMode disables canonical buffering and echo while keeping ISIG
// enabled so Ctrl+C continues to generate SIGINT via the terminal driver.
func EnterCBreakMode(fd int) (*unix.Termios, error) {
	old, err := GetTermios(fd)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Lflag &^= unix.ICANON | unix.ECHO
	raw.Lflag |= unix.ISIG
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &raw); err != nil {
		return nil, err
	}
	return old, nil
}

// RestoreTermios restores previously saved termios settings on fd.
func RestoreTermios(fd int, old *unix.Termios) error {
	if old == nil {
		return nil
	}
	return unix.IoctlSetTermios(fd, ioctlWriteTermios, old)
}

