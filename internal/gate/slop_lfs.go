package gate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const lfsPointerCutoff = 1024

var lfsExtension = lazyre.MustCompile(`^ext-([0-9])-\w`)

type lfsPointer struct {
	oid  string
	size int64
}

func parseLFSPointer(data []byte) lfsPointer {
	if len(data) >= lfsPointerCutoff {
		return lfsPointer{}
	}
	data = bytes.TrimSpace(data)
	if !bytes.HasPrefix(data, []byte("version ")) && !bytes.HasPrefix(data, []byte("ext-")) {
		return lfsPointer{}
	}
	var ptr lfsPointer
	var extensions [10]string
	fields := [...]string{"version", "oid", "size"}
	field := 0
	for rest := string(data); rest != ""; {
		line, tail, _ := strings.Cut(rest, "\n")
		rest = tail
		if line = strings.TrimSuffix(line, "\r"); line == "" {
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		if key != fields[field] {
			match := lfsExtension.FindStringSubmatch(key)
			if match == nil || lfsSHA256(value) == "" {
				return lfsPointer{}
			}
			idx := match[1][0] - '0'
			if extensions[idx] != "" && extensions[idx] != key {
				return lfsPointer{}
			}
			extensions[idx] = key
			continue
		}
		switch key {
		case "version":
			switch value {
			case "https://git-lfs.github.com/spec/v1", "https://hawser.github.com/spec/v1", "http://git-media.io/v/2":
			default:
				return lfsPointer{}
			}
		case "oid":
			ptr.oid = lfsSHA256(value)
			if ptr.oid == "" {
				return lfsPointer{}
			}
		case "size":
			size, err := strconv.ParseInt(value, 10, 64)
			if err != nil || size < 0 || strings.TrimSpace(rest) != "" {
				return lfsPointer{}
			}
			ptr.size = size
			return ptr
		}
		field++
	}
	return lfsPointer{}
}

func lfsSHA256(value string) string {
	oid, ok := strings.CutPrefix(value, "sha256:")
	if !ok || len(oid) != 64 || strings.Trim(oid, "0123456789abcdef") != "" {
		return ""
	}
	return oid
}

func (p lfsPointer) matches(data []byte) bool {
	if int64(len(data)) != p.size {
		return false
	}
	sum := sha256.Sum256(data)
	var encoded [sha256.Size * 2]byte
	hex.Encode(encoded[:], sum[:])
	return string(encoded[:]) == p.oid
}

func (in *slopGateInputs) localLFS(ctx context.Context, ptr lfsPointer) ([]byte, bool) {
	in.lfsOnce.Do(func() {
		res, err := in.base.git.run(ctx, "lfs", "env")
		if err != nil || res.Code != 0 {
			return
		}
		for _, line := range strings.Split(string(res.Stdout), "\n") {
			if dir, ok := strings.CutPrefix(line, "LocalMediaDir="); ok && dir != "" {
				in.lfsDirs = append(in.lfsDirs, dir)
			} else if refs, ok := strings.CutPrefix(line, "LocalReferenceDirs="); ok && refs != "" {
				in.lfsDirs = append(in.lfsDirs, strings.Split(refs, ", ")...)
			}
		}
	})
	for _, dir := range in.lfsDirs {
		path := filepath.Join(dir, ptr.oid[:2], ptr.oid[2:4], ptr.oid)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != ptr.size {
			continue
		}
		if data, err := os.ReadFile(path); err == nil && ptr.matches(data) {
			return data, true
		}
	}
	return nil, false
}
