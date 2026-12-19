package fastio

import (
	"errors"
	"io/fs"
	"syscall"
)

func ReadFile(name string) ([]byte, error) {
	fd, err := open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = syscall.Close(fd) }()
	size := 0
	var info syscall.Stat_t
	if syscall.Fstat(fd, &info) == nil && info.Size > 0 && info.Size < 1<<40 {
		size = int(info.Size)
	}
	data := make([]byte, 0, size+512)
	for {
		if len(data) == cap(data) {
			data = append(data, 0)[:len(data)]
		}
		n, err := read(name, fd, data[len(data):cap(data)])
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return data, nil
		}
		data = data[:len(data)+n]
	}
}

func open(name string) (int, error) {
	for {
		fd, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err == nil {
			return fd, nil
		}
		if !errors.Is(err, syscall.EINTR) {
			return -1, &fs.PathError{Op: "open", Path: name, Err: err}
		}
	}
}

func read(name string, fd int, buf []byte) (int, error) {
	for {
		n, err := syscall.Read(fd, buf)
		if err == nil {
			return n, nil
		}
		if !errors.Is(err, syscall.EINTR) {
			return 0, &fs.PathError{Op: "read", Path: name, Err: err}
		}
	}
}
